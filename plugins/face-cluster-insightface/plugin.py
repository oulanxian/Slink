#!/usr/bin/env python3
"""Slink 插件：人脸聚类 InsightFace 可选版（SCRFD det_10g + ArcFace w600k_r50）。

⚠️ 许可警告：InsightFace buffalo_l 模型权重为【非商业研究许可】
（non-commercial research only），不是开源许可。本插件代码本身开源，
但核心与插件均不分发权重：首次启动时由用户自己的机器从 InsightFace
官方发布地址下载，下载即表示用户自行确认并接受该许可、自行承担合规
责任。商用请改用默认版 face-cluster（YuNet+SFace，许可证干净）。

契约与默认版 face-cluster 完全一致，核心可二选一无缝切换：
  - GET  /health          健康检查（下载/安装期间也返回 200，状态在 body 里）
  - POST /detect          {image_id, user_id?, image_base64|image_url}
                          -> {faces:[{person_id, bbox:[x,y,w,h](归一化), score}]}
  - POST /detect_batch    {items:[...]} -> {ok, processed, failed:[...]}
  - POST /persons         {user_id?} -> {persons:[{person_id, name, face_count,
                          cover_image_id, cover_bbox}]}
  - POST /person_images   {person_id, user_id?, limit?} -> {image_ids:[...]}
  - POST /rename /merge /delete 同默认版。

模型（buffalo_l 官方 zip，首次启动下载约 281MB，只解出用到的两个）：
  - 检测 det_10g.onnx（SCRFD-10G，约 17MB）
  - 特征 w600k_r50.onnx（ArcFace ResNet50，约 166MB，512 维）
增量聚类阈值默认 0.45（ArcFace 同人余弦通常 >0.5、异人 <0.3，
SLINK_FACE_CLUSTER_THRESHOLD 可调）。推理手写 SCRFD 解码 + 五点对齐，
只依赖 onnxruntime+numpy+pillow，不装 insightface 包本体。
"""

import base64
import io
import json
import math
import os
import sqlite3
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PLUGIN_ID = "face-cluster-insightface"
DIM = 512
DET_SIZE = 640            # SCRFD 输入边长（letterbox 到 640x640）
ALIGN_SIZE = 112          # ArcFace 对齐裁剪边长
SCORE_THRESHOLD = float(os.environ.get("SLINK_FACE_SCORE_THRESHOLD") or 0.5)
NMS_THRESHOLD = 0.3
CLUSTER_THRESHOLD = float(os.environ.get("SLINK_FACE_CLUSTER_THRESHOLD") or 0.45)
MAX_FACES_PER_IMAGE = 50

# ArcFace/SFace 五点对齐模板（112x112，顺序：左眼、右眼、鼻尖、左嘴角、右嘴角）
ALIGN_TEMPLATE = (
    (38.2946, 51.6963), (73.5318, 51.5014), (56.0252, 71.7366),
    (41.5493, 92.3655), (70.7299, 92.2041),
)

# InsightFace 官方发布包（用户机器直连官方下载，核心/插件不分发权重）。
# buffalo_l.zip 约 281MB，内含 det_10g/w600k_r50/2d106det/1k3d68/genderage，
# 本插件只解出前两个（合计约 183MB），其余不落盘。
BUFFALO_ZIP_URL = ("https://github.com/deepinsight/insightface/releases/"
                   "download/v0.7/buffalo_l.zip")
DET_FILE = "det_10g.onnx"
REC_FILE = "w600k_r50.onnx"

MAX_BODY = 64 << 20        # 与核心转发上限一致
MAX_IMAGE_BYTES = 32 << 20

DATA_DIR = os.environ.get("SLINK_PLUGIN_DATA_DIR") or os.path.join(
    os.path.dirname(os.path.abspath(__file__)), "data")
MODEL_DIR = os.path.join(DATA_DIR, "model")
PYLIBS_DIR = os.path.join(DATA_DIR, "pylibs")
DB_PATH = os.path.join(DATA_DIR, "faces.db")


def log(*args):
    print(f"[{PLUGIN_ID}]", *args, flush=True)


# ---------------------------------------------------------------- 状态

class State:
    """插件生命周期状态，/health 直接读它。"""

    def __init__(self):
        self.lock = threading.Lock()
        self.phase = "starting"   # installing|downloading|loading|ok|error
        self.detail = "启动中"
        self.progress = None      # 0..1 或 None
        self.error = None

    def set(self, phase, detail, progress=None):
        with self.lock:
            self.phase, self.detail, self.progress = phase, detail, progress
        log(phase, detail)

    def fail(self, err):
        with self.lock:
            self.phase, self.error = "error", str(err)
            self.detail = str(err)
        log("ERROR", err)

    def snapshot(self):
        with self.lock:
            return self.phase, self.detail, self.progress, self.error


STATE = State()
MODEL = None  # FaceModel 实例，就绪后赋值
STORE = None  # FaceStore 实例，就绪后赋值


# ---------------------------------------------------------------- 依赖引导

def _try_import_deps():
    import numpy  # noqa: F401
    import onnxruntime  # noqa: F401
    from PIL import Image  # noqa: F401
    return True


def ensure_deps():
    """确保 onnxruntime/numpy/pillow 可导入；缺则装到 data_dir/pylibs。"""
    if os.path.isdir(PYLIBS_DIR) and PYLIBS_DIR not in sys.path:
        sys.path.insert(0, PYLIBS_DIR)
    try:
        _try_import_deps()
        return
    except ImportError:
        pass

    STATE.set("installing", "首次启动：安装 Python 依赖（onnxruntime/numpy/pillow）…")
    req = os.path.join(os.path.dirname(os.path.abspath(__file__)), "requirements.txt")
    os.makedirs(PYLIBS_DIR, exist_ok=True)
    # pip 镜像可由用户环境变量 PIP_INDEX_URL 控制（国内加速），这里不写死。
    cmd = [sys.executable, "-m", "pip", "install", "--target", PYLIBS_DIR,
           "--no-cache-dir", "-r", req]
    log("running:", " ".join(cmd))
    # pip 解包 wheel 用临时目录；小 tmpfs 的机器上 /tmp 可能装不下，指到数据目录。
    tmp_dir = os.path.join(DATA_DIR, "tmp")
    os.makedirs(tmp_dir, exist_ok=True)
    env = dict(os.environ, TMPDIR=tmp_dir)
    proc = subprocess.run(cmd, capture_output=True, text=True, env=env)
    if proc.returncode != 0:
        # 无 pip 模块时先 ensurepip 再重试一次
        log("pip 失败，尝试 ensurepip 后重试:", proc.stderr[-500:])
        subprocess.run([sys.executable, "-m", "ensurepip", "--upgrade"],
                       capture_output=True, text=True)
        proc = subprocess.run(cmd, capture_output=True, text=True, env=env)
    if proc.returncode != 0:
        raise RuntimeError(
            "依赖安装失败（需要能访问 PyPI，或预先 pip install -r requirements.txt）: "
            + (proc.stderr or proc.stdout)[-800:])
    if PYLIBS_DIR not in sys.path:
        sys.path.insert(0, PYLIBS_DIR)
    _try_import_deps()


# ---------------------------------------------------------------- 模型下载

def _download(url, dest, label):
    """带断点续传与进度上报的下载。dest 已存在且非空则跳过。"""
    if os.path.isfile(dest) and os.path.getsize(dest) > 0:
        return
    os.makedirs(os.path.dirname(dest), exist_ok=True)
    part = dest + ".part"
    have = os.path.getsize(part) if os.path.isfile(part) else 0
    headers = {"User-Agent": "slink-face-cluster-insightface/0.1"}
    if have:
        headers["Range"] = f"bytes={have}-"
    req = urllib.request.Request(url, headers=headers)
    STATE.set("downloading", f"下载{label}：{url}")
    with urllib.request.urlopen(req, timeout=60) as resp:
        if have and resp.status != 206:  # 服务器不支持续传，从头来
            have = 0
        total = resp.headers.get("Content-Length")
        total = (int(total) + have) if total else None
        mode = "ab" if have else "wb"
        done = have
        last_report = 0.0
        with open(part, mode) as f:
            while True:
                chunk = resp.read(1 << 20)
                if not chunk:
                    break
                f.write(chunk)
                done += len(chunk)
                now = time.time()
                if total and now - last_report > 1.0:
                    last_report = now
                    STATE.set("downloading",
                              f"下载{label} {done/1e6:.0f}/{total/1e6:.0f} MB",
                              progress=done / total)
    if total and done != total:
        raise RuntimeError(f"{label}下载不完整：{done}/{total} 字节，重试将续传")
    os.replace(part, dest)
    log(f"{label}下载完成：{dest}（{os.path.getsize(dest)/1e6:.1f} MB）")


def ensure_model_files():
    """返回 (det_path, rec_path)。

    权重不随插件分发：首次启动从 InsightFace 官方发布下载 buffalo_l.zip
    （非商业研究许可，用户自行确认），只解出 det_10g + w600k_r50。
    支持离线预置：SLINK_FACE_MODEL_DIR 指向已放好两个 onnx 的目录；
    SLINK_INSIGHTFACE_ZIP_URL 可换镜像/自备包地址。
    """
    preset_dir = os.environ.get("SLINK_FACE_MODEL_DIR")
    base_dir = preset_dir if preset_dir and os.path.isdir(preset_dir) else MODEL_DIR
    det_path = os.path.join(base_dir, DET_FILE)
    rec_path = os.path.join(base_dir, REC_FILE)
    if os.path.isfile(det_path) and os.path.isfile(rec_path):
        return det_path, rec_path
    os.makedirs(base_dir, exist_ok=True)
    zip_path = os.path.join(base_dir, "buffalo_l.zip")
    zip_url = os.environ.get("SLINK_INSIGHTFACE_ZIP_URL") or BUFFALO_ZIP_URL
    _download(zip_url, zip_path,
              "InsightFace buffalo_l 模型包（约 281MB，非商业研究许可）")
    import zipfile
    STATE.set("loading", "解压模型（只取 det_10g + w600k_r50）…")
    with zipfile.ZipFile(zip_path) as z:
        names = {os.path.basename(n): n for n in z.namelist()}
        for target in (DET_FILE, REC_FILE):
            if target not in names:
                raise RuntimeError(f"模型包内缺少 {target}，包内容：{sorted(names)}")
            tmp = os.path.join(base_dir, target + ".tmp")
            with z.open(names[target]) as src, open(tmp, "wb") as dst:
                while True:
                    chunk = src.read(1 << 20)
                    if not chunk:
                        break
                    dst.write(chunk)
            os.replace(tmp, os.path.join(base_dir, target))
    #  zip 里还有用不到的三个模型，解完即删，不白占 100MB
    try:
        os.remove(zip_path)
    except OSError:
        pass
    return det_path, rec_path


# ---------------------------------------------------------------- 模型推理

class FaceModel:
    def __init__(self, det_path, rec_path):
        import numpy as np
        import onnxruntime as ort
        self.np = np
        threads = int(os.environ.get("SLINK_FACE_THREADS") or 0) or \
            min(4, os.cpu_count() or 1)

        def session(path):
            opts = ort.SessionOptions()
            opts.intra_op_num_threads = threads
            opts.inter_op_num_threads = 1
            return ort.InferenceSession(
                path, sess_options=opts, providers=["CPUExecutionProvider"])

        self.det = session(det_path)
        self.rec = session(rec_path)
        self.det_input = self.det.get_inputs()[0].name
        self.rec_input = self.rec.get_inputs()[0].name
        self.lock = threading.Lock()
        log("det outputs:", [o.name for o in self.det.get_outputs()],
            "rec outputs:", [o.name for o in self.rec.get_outputs()])
        # 预热一次，顺便验证两个图能跑
        from PIL import Image
        t0 = time.time()
        self.detect(Image.new("RGB", (320, 320), (128, 128, 128)))
        log(f"warmup done in {time.time()-t0:.2f}s")

    # ---- SCRFD det_10g 检测 ----

    def detect(self, img):
        """PIL RGB 图 -> [{bbox:[x,y,w,h]像素, landmarks:[(x,y)x5]像素, score}]

        SCRFD 解码（与 InsightFace 官方 SCRFD 类一致）：输入 640x640，
        (pixel-127.5)/128、RGB 通道序；三尺度 stride 8/16/32、每格 2 anchor，
        输出按顺序为 score/bbox/kps 三组（det_10g 的输出名是纯数字，
        按形状与顺序识别，不依赖名字）。bbox/kps 是相对 anchor 中心的
        距离回归（单位 stride）。
        """
        from PIL import Image
        np = self.np
        img = img.convert("RGB")
        w0, h0 = img.size
        scale = DET_SIZE / max(w0, h0)
        nw, nh = max(1, round(w0 * scale)), max(1, round(h0 * scale))
        canvas = Image.new("RGB", (DET_SIZE, DET_SIZE), (0, 0, 0))
        canvas.paste(img.resize((nw, nh), Image.BILINEAR), (0, 0))
        arr = np.asarray(canvas, dtype=np.float32)
        blob = ((arr - 127.5) / 128.0).transpose(2, 0, 1)[None]
        with self.lock:
            outputs = self.det.run(None, {self.det_input: blob})
        # outputs: [score8,score16,score32, bbox8,bbox16,bbox32, kps8,kps16,kps32]
        if len(outputs) < 9:
            raise RuntimeError(f"det_10g 输出数异常：{len(outputs)}，期望 9")
        faces = []
        for i, stride in enumerate((8, 16, 32)):
            scores = outputs[i][:, 0]
            bboxes = outputs[i + 3] * stride
            kpss = outputs[i + 6] * stride
            cols = DET_SIZE // stride
            # anchor 中心：每格 2 个同心 anchor，顺序行优先
            centers = np.stack(np.meshgrid(
                np.arange(cols), np.arange(cols)), axis=-1).reshape(-1, 2)
            centers = (centers * stride).astype(np.float32)
            centers = np.repeat(centers, 2, axis=0)
            for idx in np.nonzero(scores >= SCORE_THRESHOLD)[0]:
                cx, cy = centers[idx]
                x1 = (cx - bboxes[idx, 0]) / scale
                y1 = (cy - bboxes[idx, 1]) / scale
                x2 = (cx + bboxes[idx, 2]) / scale
                y2 = (cy + bboxes[idx, 3]) / scale
                landmarks = [
                    ((cx + kpss[idx, 2 * j]) / scale,
                     (cy + kpss[idx, 2 * j + 1]) / scale)
                    for j in range(5)
                ]
                faces.append({
                    "bbox": [float(x1), float(y1), float(x2 - x1), float(y2 - y1)],
                    "landmarks": landmarks,
                    "score": float(scores[idx]),
                })
        faces = self._nms(faces)
        kept = []
        for f in faces:
            x, y, w, h = f["bbox"]
            x1, y1 = max(0.0, x), max(0.0, y)
            x2, y2 = min(float(w0), x + w), min(float(h0), y + h)
            if x2 - x1 < 8 or y2 - y1 < 8:
                continue
            f["bbox"] = [x1, y1, x2 - x1, y2 - y1]
            kept.append(f)
        kept.sort(key=lambda f: -f["score"])
        return kept[:MAX_FACES_PER_IMAGE]

    @staticmethod
    def _nms(faces):
        kept = []
        for f in sorted(faces, key=lambda x: -x["score"]):
            x, y, w, h = f["bbox"]
            suppressed = False
            for k in kept:
                kx, ky, kw, kh = k["bbox"]
                ix = max(0.0, min(x + w, kx + kw) - max(x, kx))
                iy = max(0.0, min(y + h, ky + kh) - max(y, ky))
                inter = ix * iy
                union = w * h + kw * kh - inter
                if union > 0 and inter / union > NMS_THRESHOLD:
                    suppressed = True
                    break
            if not suppressed:
                kept.append(f)
        return kept

    # ---- ArcFace 特征 ----

    def _align(self, img, landmarks):
        """五点相似变换对齐到 112x112（Umeyama 求解，PIL 仿射重采样）。"""
        from PIL import Image
        np = self.np
        src = np.array(landmarks, dtype=np.float64)
        dst = np.array(ALIGN_TEMPLATE, dtype=np.float64)
        src_c, dst_c = src.mean(0), dst.mean(0)
        src_d, dst_d = src - src_c, dst - dst_c
        # 相似变换 dst ~= s * R @ src + t（R 为旋转，det=+1 约束防镜像）
        cov = dst_d.T @ src_d / len(src)
        u, sing, vt = np.linalg.svd(cov)
        d = np.sign(np.linalg.det(u @ vt)) or 1.0
        rot = u @ np.diag([1.0, d]) @ vt
        var_src = (src_d ** 2).sum() / len(src)
        scale = (sing[0] + d * sing[1]) / var_src if var_src > 0 else 1.0
        mat = scale * rot                       # 2x2，src -> dst
        trans = dst_c - mat @ src_c
        # PIL Image.transform 需要逆映射系数：dst 像素 -> src 像素
        inv = np.linalg.inv(mat)
        inv_trans = -inv @ trans
        coeffs = (inv[0, 0], inv[0, 1], inv_trans[0],
                  inv[1, 0], inv[1, 1], inv_trans[1])
        return img.convert("RGB").transform(
            (ALIGN_SIZE, ALIGN_SIZE), Image.AFFINE, coeffs,
            resample=Image.BILINEAR)

    def embed_face(self, img, landmarks):
        """对齐裁剪 -> ArcFace 512 维归一化特征。"""
        np = self.np
        aligned = self._align(img, landmarks)
        arr = np.asarray(aligned, dtype=np.float32)
        # ArcFace w600k 输入：RGB、(pixel-127.5)/127.5 归一化到 [-1,1]
        # （与 InsightFace 官方 ArcFaceONNX 一致；注意与 SFace 的
        # 原始像素输入不同，混用会让向量全部挤在一起）。
        blob = ((arr - 127.5) / 127.5).transpose(2, 0, 1)[None]
        with self.lock:
            out = self.rec.run(None, {self.rec_input: blob})[0]
        vec = out.reshape(-1).astype(np.float32)
        norm = np.linalg.norm(vec)
        if norm > 0:
            vec = vec / norm
        return vec

    def analyze(self, img):
        """检测 + 逐脸特征。返回 [{bbox像素, landmarks, score, embedding}]"""
        faces = self.detect(img)
        for f in faces:
            f["embedding"] = self.embed_face(img, f["landmarks"])
        return faces


# ---------------------------------------------------------------- 人脸库

class FaceStore:
    """faces/persons 两表 + 增量聚类。个人量级，中心向量全表比对。"""

    def __init__(self, path):
        os.makedirs(os.path.dirname(path), exist_ok=True)
        self.lock = threading.Lock()
        self.db = sqlite3.connect(path, check_same_thread=False)
        self.db.execute(
            "CREATE TABLE IF NOT EXISTS persons ("
            " person_id INTEGER PRIMARY KEY AUTOINCREMENT,"
            " user_id INTEGER NOT NULL DEFAULT 0,"
            " name TEXT NOT NULL DEFAULT '',"
            " centroid BLOB NOT NULL,"
            " face_count INTEGER NOT NULL DEFAULT 0,"
            " cover_image_id INTEGER,"
            " cover_bbox TEXT,"
            " created_at INTEGER NOT NULL,"
            " updated_at INTEGER NOT NULL)")
        self.db.execute(
            "CREATE TABLE IF NOT EXISTS faces ("
            " face_id INTEGER PRIMARY KEY AUTOINCREMENT,"
            " image_id INTEGER NOT NULL,"
            " user_id INTEGER NOT NULL DEFAULT 0,"
            " person_id INTEGER NOT NULL,"
            " bbox TEXT NOT NULL,"
            " score REAL NOT NULL,"
            " embedding BLOB NOT NULL,"
            " created_at INTEGER NOT NULL)")
        self.db.execute(
            "CREATE INDEX IF NOT EXISTS idx_faces_image ON faces(image_id)")
        self.db.execute(
            "CREATE INDEX IF NOT EXISTS idx_faces_person ON faces(person_id)")
        self.db.execute(
            "CREATE INDEX IF NOT EXISTS idx_persons_user ON persons(user_id)")
        self.db.commit()

    # ---- 内部工具（调用方须持锁） ----

    def _recompute_person(self, person_id):
        """按 faces 重算中心/计数/封面；无脸时删未命名 person，命名保留。"""
        import numpy as np
        rows = self.db.execute(
            "SELECT image_id, bbox, score, embedding FROM faces"
            " WHERE person_id=?", (person_id,)).fetchall()
        now = int(time.time())
        if not rows:
            self.db.execute(
                "DELETE FROM persons WHERE person_id=? AND name=''", (person_id,))
            self.db.execute(
                "UPDATE persons SET face_count=0, cover_image_id=NULL,"
                " cover_bbox=NULL, updated_at=? WHERE person_id=?",
                (now, person_id))
            return
        vecs = np.stack([np.frombuffer(r[3], dtype=np.float32) for r in rows])
        centroid = vecs.mean(0)
        norm = np.linalg.norm(centroid)
        if norm > 0:
            centroid = centroid / norm
        # 封面选面积*置信度最大的一张脸
        cover = max(rows, key=lambda r: _bbox_area(r[1]) * r[2])
        self.db.execute(
            "UPDATE persons SET centroid=?, face_count=?, cover_image_id=?,"
            " cover_bbox=?, updated_at=? WHERE person_id=?",
            (centroid.astype(np.float32).tobytes(), len(rows), cover[0],
             cover[1], now, person_id))

    def _assign_person(self, user_id, embedding):
        """与同用户 person 中心比对，够近归入，否则新建。返回 person_id。"""
        import numpy as np
        rows = self.db.execute(
            "SELECT person_id, centroid FROM persons WHERE user_id=?",
            (user_id,)).fetchall()
        best_id, best_score = None, -1.0
        for pid, blob in rows:
            centroid = np.frombuffer(blob, dtype=np.float32)
            score = float(centroid @ embedding)
            if score > best_score:
                best_id, best_score = pid, score
        if best_id is not None and best_score >= CLUSTER_THRESHOLD:
            return best_id
        now = int(time.time())
        cur = self.db.execute(
            "INSERT INTO persons(user_id, name, centroid, face_count,"
            " created_at, updated_at) VALUES(?, '', ?, 0, ?, ?)",
            (user_id, embedding.astype(np.float32).tobytes(), now, now))
        return cur.lastrowid

    # ---- 对外操作 ----

    def replace_image_faces(self, image_id, user_id, faces):
        """faces: [{bbox归一化, score, embedding}]。重检同一图先删旧脸再聚类，
        返回 [{person_id, bbox, score}]。"""
        with self.lock:
            affected = {r[0] for r in self.db.execute(
                "SELECT DISTINCT person_id FROM faces WHERE image_id=?",
                (image_id,)).fetchall()}
            self.db.execute("DELETE FROM faces WHERE image_id=?", (image_id,))
            now = int(time.time())
            results = []
            for f in faces:
                person_id = self._assign_person(user_id, f["embedding"])
                self.db.execute(
                    "INSERT INTO faces(image_id, user_id, person_id, bbox,"
                    " score, embedding, created_at) VALUES(?,?,?,?,?,?,?)",
                    (image_id, user_id, person_id, json.dumps(f["bbox"]),
                     f["score"],
                     f["embedding"].astype("float32").tobytes(), now))
                affected.add(person_id)
                results.append({"person_id": int(person_id),
                                "bbox": f["bbox"],
                                "score": round(float(f["score"]), 6)})
            for pid in affected:
                self._recompute_person(pid)
            self.db.commit()
            return results

    def persons(self, user_id):
        with self.lock:
            if user_id is None:
                rows = self.db.execute(
                    "SELECT person_id, name, face_count, cover_image_id,"
                    " cover_bbox FROM persons WHERE face_count>0"
                    " ORDER BY face_count DESC, person_id").fetchall()
            else:
                rows = self.db.execute(
                    "SELECT person_id, name, face_count, cover_image_id,"
                    " cover_bbox FROM persons WHERE face_count>0 AND user_id=?"
                    " ORDER BY face_count DESC, person_id",
                    (user_id,)).fetchall()
        return [{
            "person_id": r[0], "name": r[1], "face_count": r[2],
            "cover_image_id": r[3],
            "cover_bbox": json.loads(r[4]) if r[4] else None,
        } for r in rows]

    def person_images(self, person_id, user_id, limit):
        with self.lock:
            if user_id is None:
                rows = self.db.execute(
                    "SELECT image_id, MAX(score) AS s FROM faces"
                    " WHERE person_id=? GROUP BY image_id"
                    " ORDER BY s DESC LIMIT ?", (person_id, limit)).fetchall()
            else:
                rows = self.db.execute(
                    "SELECT image_id, MAX(score) AS s FROM faces"
                    " WHERE person_id=? AND user_id=? GROUP BY image_id"
                    " ORDER BY s DESC LIMIT ?",
                    (person_id, user_id, limit)).fetchall()
        return [int(r[0]) for r in rows]

    def rename(self, person_id, name):
        with self.lock:
            cur = self.db.execute(
                "UPDATE persons SET name=?, updated_at=? WHERE person_id=?",
                (name, int(time.time()), person_id))
            self.db.commit()
            return cur.rowcount > 0

    def merge(self, from_id, to_id):
        with self.lock:
            src = self.db.execute(
                "SELECT name FROM persons WHERE person_id=?",
                (from_id,)).fetchone()
            dst = self.db.execute(
                "SELECT name FROM persons WHERE person_id=?",
                (to_id,)).fetchone()
            if not src or not dst:
                return False
            self.db.execute(
                "UPDATE faces SET person_id=? WHERE person_id=?",
                (to_id, from_id))
            if not dst[0] and src[0]:  # 目标没名字则继承来源名字
                self.db.execute(
                    "UPDATE persons SET name=? WHERE person_id=?",
                    (src[0], to_id))
            self.db.execute(
                "DELETE FROM persons WHERE person_id=?", (from_id,))
            self._recompute_person(to_id)
            self.db.commit()
            return True

    def delete_images(self, image_ids):
        with self.lock:
            affected = set()
            deleted = 0
            for image_id in image_ids:
                affected.update(r[0] for r in self.db.execute(
                    "SELECT DISTINCT person_id FROM faces WHERE image_id=?",
                    (int(image_id),)).fetchall())
                cur = self.db.execute(
                    "DELETE FROM faces WHERE image_id=?", (int(image_id),))
                deleted += cur.rowcount if cur.rowcount > 0 else 0
            for pid in affected:
                self._recompute_person(pid)
            self.db.commit()
            return deleted

    def counts(self):
        with self.lock:
            faces = self.db.execute("SELECT COUNT(*) FROM faces").fetchone()[0]
            persons = self.db.execute(
                "SELECT COUNT(*) FROM persons WHERE face_count>0").fetchone()[0]
            return faces, persons


def _bbox_area(bbox_json):
    try:
        b = json.loads(bbox_json)
        return float(b[2]) * float(b[3])
    except Exception:
        return 0.0


# ---------------------------------------------------------------- 能力实现

class BadRequest(Exception):
    pass


class NotReady(Exception):
    pass


def _require_ready():
    if MODEL is None or STORE is None:
        phase, detail, _, _ = STATE.snapshot()
        raise NotReady(f"model_not_ready: {phase} {detail}")


def _load_image(item):
    from PIL import Image
    data = None
    b64 = item.get("image_base64")
    url = item.get("image_url")
    if b64:
        if isinstance(b64, str) and b64.startswith("data:"):
            b64 = b64.split(",", 1)[-1]
        try:
            data = base64.b64decode(b64, validate=False)
        except Exception as e:
            raise BadRequest(f"image_base64 解码失败: {e}")
    elif url:
        # 核心可能传本机 static 直链，故不拦内网地址；插件只经核心鉴权转发可达。
        req = urllib.request.Request(
            url, headers={"User-Agent": "slink-face-cluster-insightface/0.1"})
        try:
            with urllib.request.urlopen(req, timeout=15) as resp:
                data = resp.read(MAX_IMAGE_BYTES + 1)
        except Exception as e:
            raise BadRequest(f"image_url 拉取失败: {e}")
    else:
        raise BadRequest("需要 image_base64 或 image_url")
    if len(data) > MAX_IMAGE_BYTES:
        raise BadRequest("图片过大（>32MB）")
    try:
        from PIL import ImageOps
        img = Image.open(io.BytesIO(data))
        img.load()
        # 手机横拍照片靠 EXIF Orientation 标记方向，不转正人脸是倒的；
        # bbox 归一化坐标也以转正后的图为准（与浏览器显示一致）。
        return ImageOps.exif_transpose(img)
    except Exception as e:
        raise BadRequest(f"图片解码失败: {e}")


def _image_id(item):
    v = item.get("image_id")
    if v is None:
        raise BadRequest("缺少 image_id")
    return int(v)


def _user_filter(body):
    """user_id>0 按用户隔离；没传或 0（管理员）则全部。"""
    v = body.get("user_id")
    if v is None:
        return None
    uid = int(v)
    return uid if uid > 0 else None


def _detect_one(item):
    image_id = _image_id(item)
    user_id = int(item.get("user_id") or 0)
    img = _load_image(item)
    w0, h0 = img.size
    analyzed = MODEL.analyze(img)
    faces = [{
        # bbox 归一化 [x,y,w,h]（0..1），前端叠框与分辨率无关
        "bbox": [round(float(f["bbox"][0]) / w0, 6),
                 round(float(f["bbox"][1]) / h0, 6),
                 round(float(f["bbox"][2]) / w0, 6),
                 round(float(f["bbox"][3]) / h0, 6)],
        "score": f["score"],
        "embedding": f["embedding"],
    } for f in analyzed]
    return STORE.replace_image_faces(image_id, user_id, faces)


def cap_detect(body):
    _require_ready()
    return {"faces": _detect_one(body)}


def cap_detect_batch(body):
    _require_ready()
    items = body.get("items")
    if not isinstance(items, list):
        raise BadRequest("items 必须是数组")
    failed, processed = [], 0
    for item in items:
        try:
            _detect_one(item)
            processed += 1
        except Exception as e:
            log("detect_batch item failed:", e)
            failed.append(item.get("image_id"))
    return {"ok": True, "processed": processed, "failed": failed}


def cap_persons(body):
    _require_ready()
    return {"persons": STORE.persons(_user_filter(body))}


def cap_person_images(body):
    _require_ready()
    if body.get("person_id") is None:
        raise BadRequest("缺少 person_id")
    try:
        limit = max(1, min(1000, int(body.get("limit") or 200)))
    except (TypeError, ValueError):
        limit = 200
    return {"image_ids": STORE.person_images(
        int(body["person_id"]), _user_filter(body), limit)}


def cap_rename(body):
    _require_ready()
    if body.get("person_id") is None:
        raise BadRequest("缺少 person_id")
    name = str(body.get("name") or "").strip()[:64]
    if not STORE.rename(int(body["person_id"]), name):
        raise BadRequest(f"person_id {body['person_id']} 不存在")
    return {"ok": True}


def cap_merge(body):
    _require_ready()
    if body.get("from_person_id") is None or body.get("to_person_id") is None:
        raise BadRequest("缺少 from_person_id/to_person_id")
    from_id, to_id = int(body["from_person_id"]), int(body["to_person_id"])
    if from_id == to_id:
        raise BadRequest("不能合并到自身")
    if not STORE.merge(from_id, to_id):
        raise BadRequest("person 不存在")
    return {"ok": True}


def cap_delete(body):
    _require_ready()
    ids = body.get("image_ids")
    if not isinstance(ids, list):
        raise BadRequest("image_ids 必须是数组")
    return {"ok": True, "deleted": STORE.delete_images(ids)}


CAPABILITIES = {
    "/detect": cap_detect,
    "/detect_batch": cap_detect_batch,
    "/persons": cap_persons,
    "/person_images": cap_person_images,
    "/rename": cap_rename,
    "/merge": cap_merge,
    "/delete": cap_delete,
}


# ---------------------------------------------------------------- HTTP 服务

class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):  # 健康检查轮询太吵，只记能力调用
        if "/health" not in (self.path or ""):
            log(self.command, self.path)

    def _send(self, code, payload):
        body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path.rstrip("/") == "/health" or self.path == "/health":
            phase, detail, progress, error = STATE.snapshot()
            faces = persons = 0
            if STORE is not None:
                try:
                    faces, persons = STORE.counts()
                except Exception:
                    pass
            # 始终 200：下载/安装期间核心启动健康检查要能通过，状态看 body。
            self._send(200, {
                "status": "ok" if phase == "ok" else phase,
                "model_ready": MODEL is not None,
                "indexed": faces,
                "persons": persons,
                "detail": detail,
                "progress": progress,
                "error": error,
                "plugin": PLUGIN_ID,
                "dim": DIM,
            })
        else:
            self._send(404, {"error": "not found"})

    def do_POST(self):
        handler = CAPABILITIES.get(self.path.rstrip("/") or "/")
        if handler is None:
            self._send(404, {"error": f"unknown capability {self.path}"})
            return
        length = int(self.headers.get("Content-Length") or 0)
        if length > MAX_BODY:
            self._send(413, {"error": "request too large"})
            return
        raw = self.rfile.read(length) if length else b"{}"
        try:
            body = json.loads(raw or b"{}")
        except Exception:
            self._send(400, {"error": "invalid json"})
            return
        try:
            self._send(200, handler(body))
        except NotReady as e:
            phase, detail, progress, _ = STATE.snapshot()
            self._send(503, {"error": str(e), "status": phase,
                             "detail": detail, "progress": progress})
        except BadRequest as e:
            self._send(400, {"error": str(e)})
        except Exception as e:  # noqa: BLE001 - 插件边界，错误回给核心即可
            log("capability error:", self.path, repr(e))
            self._send(500, {"error": str(e)})


def bootstrap():
    global MODEL, STORE
    try:
        os.makedirs(DATA_DIR, exist_ok=True)
        ensure_deps()
        STORE = FaceStore(DB_PATH)
        det_path, rec_path = ensure_model_files()
        STATE.set("loading", "加载模型…")
        MODEL = FaceModel(det_path, rec_path)
        faces, persons = STORE.counts()
        STATE.set("ok", f"就绪，已索引 {faces} 张脸 / {persons} 人")
    except Exception as e:  # noqa: BLE001
        STATE.fail(e)


def main():
    port = int(os.environ.get("SLINK_PLUGIN_PORT") or 18092)
    server = ThreadingHTTPServer(("127.0.0.1", port), Handler)
    threading.Thread(target=bootstrap, daemon=True).start()
    log(f"listening on 127.0.0.1:{port}, data_dir={DATA_DIR}")
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass


if __name__ == "__main__":
    main()
