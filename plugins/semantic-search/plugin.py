#!/usr/bin/env python3
"""Slink 插件：向量语义搜索（Chinese-CLIP ViT-B/16，ONNX int8 量化）。

契约（见核心 plugin/manifest.go）：
  - 核心注入 SLINK_PLUGIN_PORT，插件只监听 127.0.0.1:<port>。
  - GET  /health          健康检查（模型下载/安装期间也返回 200，状态在 body 里）
  - POST /embed           {image_id, user_id?, image_base64|image_url} -> {ok, dim}
  - POST /embed_batch     {items:[{image_id, user_id?, image_base64|image_url}]}
                          -> {ok, embedded, failed:[image_id...]}
  - POST /search          {query, user_id?, limit?} -> {results:[{image_id, score}]}
  - POST /similar         {image_id, user_id?, limit?} -> {results:[{image_id, score}]}
  - POST /delete          {image_ids:[...]} -> {ok, deleted}

模型：OFA-Sys/chinese-clip-vit-base-patch16 的 Xenova int8 量化 ONNX
（onnx/model_quantized.onnx，约 191MB，MIT 许可），首次启动自动下载到
SLINK_PLUGIN_DATA_DIR/model/，不随插件包分发。中文原生训练（约 2 亿图文对），
512 维向量。文本侧 BERT WordPiece tokenizer 在本文件内纯 Python 实现，
只需下载 vocab.txt（约 110KB），不依赖 transformers/torch。

依赖：onnxruntime + numpy + pillow。首次启动若当前 Python 缺依赖，
自动 pip install --target 到 data_dir/pylibs（不污染系统环境）；
下载/安装进度通过 /health 的 status/detail 可见，期间能力接口返回 503。
"""

import base64
import io
import json
import os
import sqlite3
import subprocess
import sys
import threading
import time
import unicodedata
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PLUGIN_ID = "semantic-search"
DIM = 512
IMAGE_SIZE = 224
TEXT_MAX_LEN = 52  # Chinese-CLIP 文本塔训练长度
MEAN = (0.48145466, 0.4578275, 0.40821073)
STD = (0.26862954, 0.26130258, 0.27577711)

HF_REPO = "Xenova/chinese-clip-vit-base-patch16"
MODEL_FILE = "model_quantized.onnx"
VOCAB_FILE = "vocab.txt"

MAX_BODY = 64 << 20        # 与核心转发上限一致
MAX_IMAGE_BYTES = 32 << 20

DATA_DIR = os.environ.get("SLINK_PLUGIN_DATA_DIR") or os.path.join(
    os.path.dirname(os.path.abspath(__file__)), "data")
MODEL_DIR = os.path.join(DATA_DIR, "model")
PYLIBS_DIR = os.path.join(DATA_DIR, "pylibs")
DB_PATH = os.path.join(DATA_DIR, "vectors.db")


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
MODEL = None  # Model 实例，就绪后赋值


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
    headers = {"User-Agent": "slink-semantic-search/0.1"}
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
    """返回 (model_path, vocab_path)。支持离线预置与镜像。"""
    # 离线预置：SLINK_SEMANTIC_MODEL_PATH 指向已下载的 onnx 文件
    preset = os.environ.get("SLINK_SEMANTIC_MODEL_PATH")
    model_path = preset if preset and os.path.isfile(preset) \
        else os.path.join(MODEL_DIR, MODEL_FILE)
    vocab_path = os.path.join(MODEL_DIR, VOCAB_FILE)

    endpoint = (os.environ.get("HF_ENDPOINT") or "https://huggingface.co").rstrip("/")
    model_url = os.environ.get("SLINK_SEMANTIC_MODEL_URL") or \
        f"{endpoint}/{HF_REPO}/resolve/main/onnx/{MODEL_FILE}"
    vocab_url = os.environ.get("SLINK_SEMANTIC_VOCAB_URL") or \
        f"{endpoint}/{HF_REPO}/resolve/main/{VOCAB_FILE}"
    if not (preset and os.path.isfile(preset)):
        _download(model_url, model_path, "模型（约 191MB）")
    _download(vocab_url, vocab_path, "词表")
    return model_path, vocab_path


# ---------------------------------------------------------------- BERT tokenizer
# Chinese-CLIP 文本塔是 RoBERTa-wwm（BERT 结构）：do_lower_case=True、
# tokenize_chinese_chars=True。下面是 BERT BasicTokenizer + WordPiece 的等价实现。

def _is_cjk(ch):
    cp = ord(ch)
    return (0x4E00 <= cp <= 0x9FFF or 0x3400 <= cp <= 0x4DBF or
            0x20000 <= cp <= 0x2A6DF or 0x2A700 <= cp <= 0x2B73F or
            0x2B740 <= cp <= 0x2B81F or 0x2B820 <= cp <= 0x2CEAF or
            0xF900 <= cp <= 0xFAFF or 0x2F800 <= cp <= 0x2FA1F)


def _is_punct(ch):
    cp = ord(ch)
    if 33 <= cp <= 47 or 58 <= cp <= 64 or 91 <= cp <= 96 or 123 <= cp <= 126:
        return True
    return unicodedata.category(ch).startswith("P")


def _basic_tokenize(text):
    text = unicodedata.normalize("NFC", text).lower()
    spaced = []
    for ch in text:
        if _is_cjk(ch):
            spaced.extend((" ", ch, " "))
        elif ch.isspace():
            spaced.append(" ")
        elif _is_punct(ch):
            spaced.extend((" ", ch, " "))
        elif unicodedata.category(ch) == "Mn":  # 去重音符号（strip_accents 等价）
            continue
        else:
            spaced.append(ch)
    return "".join(spaced).split()


class BertTokenizer:
    def __init__(self, vocab_path):
        self.vocab = {}
        with open(vocab_path, encoding="utf-8") as f:
            for i, line in enumerate(f):
                self.vocab[line.rstrip("\n")] = i
        self.unk = self.vocab.get("[UNK]", 100)
        self.cls = self.vocab.get("[CLS]", 101)
        self.sep = self.vocab.get("[SEP]", 102)

    def _wordpiece(self, token):
        if len(token) > 100:
            return [self.unk]
        ids, start = [], 0
        while start < len(token):
            end = len(token)
            cur = None
            while start < end:
                sub = token[start:end]
                if start > 0:
                    sub = "##" + sub
                if sub in self.vocab:
                    cur = self.vocab[sub]
                    break
                end -= 1
            if cur is None:
                return [self.unk]
            ids.append(cur)
            start = end
        return ids

    def encode(self, text, max_len=TEXT_MAX_LEN):
        ids = [self.cls]
        for tok in _basic_tokenize(text):
            ids.extend(self._wordpiece(tok))
            if len(ids) >= max_len - 1:
                break
        ids = ids[:max_len - 1] + [self.sep]
        return ids


# ---------------------------------------------------------------- 模型推理

class Model:
    def __init__(self, model_path, vocab_path):
        import numpy as np
        import onnxruntime as ort
        self.np = np
        self.tokenizer = BertTokenizer(vocab_path)
        opts = ort.SessionOptions()
        threads = int(os.environ.get("SLINK_SEMANTIC_THREADS") or 0) or \
            min(4, os.cpu_count() or 1)
        opts.intra_op_num_threads = threads
        opts.inter_op_num_threads = 1
        self.session = ort.InferenceSession(
            model_path, sess_options=opts, providers=["CPUExecutionProvider"])
        self.input_names = {i.name for i in self.session.get_inputs()}
        self.output_names = [o.name for o in self.session.get_outputs()]
        self.lock = threading.Lock()
        log("model inputs:", sorted(self.input_names), "outputs:", self.output_names)
        # 预热一次，顺便验证图能跑
        t0 = time.time()
        self.encode_text("预热")
        log(f"warmup done in {time.time()-t0:.2f}s")

    def _preprocess(self, images):
        """PIL 图像列表 -> pixel_values float32 [N,3,224,224]（与 ChineseCLIPProcessor 一致：
        直接 bicubic 缩放到 224×224 不裁剪，rescale 后按 CLIP mean/std 归一化）。"""
        from PIL import Image
        np = self.np
        batch = np.empty((len(images), 3, IMAGE_SIZE, IMAGE_SIZE), dtype=np.float32)
        mean = np.array(MEAN, dtype=np.float32).reshape(3, 1, 1)
        std = np.array(STD, dtype=np.float32).reshape(3, 1, 1)
        for i, img in enumerate(images):
            img = img.convert("RGB").resize((IMAGE_SIZE, IMAGE_SIZE), Image.BICUBIC)
            arr = np.asarray(img, dtype=np.float32) / 255.0
            batch[i] = (arr.transpose(2, 0, 1) - mean) / std
        return batch

    def _run(self, pixel_values, input_ids_list):
        np = self.np
        n_text = len(input_ids_list)
        max_len = max(len(x) for x in input_ids_list)
        input_ids = np.zeros((n_text, max_len), dtype=np.int64)
        attention = np.zeros((n_text, max_len), dtype=np.int64)
        for i, ids in enumerate(input_ids_list):
            input_ids[i, :len(ids)] = ids
            attention[i, :len(ids)] = 1
        feeds = {}
        if "pixel_values" in self.input_names:
            feeds["pixel_values"] = pixel_values
        if "input_ids" in self.input_names:
            feeds["input_ids"] = input_ids
        if "attention_mask" in self.input_names:
            feeds["attention_mask"] = attention
        if "token_type_ids" in self.input_names:
            feeds["token_type_ids"] = np.zeros_like(input_ids)
        with self.lock:
            outputs = self.session.run(None, feeds)
        return dict(zip(self.output_names, outputs))

    @staticmethod
    def _normalize(vecs):
        import numpy as np
        norms = np.linalg.norm(vecs, axis=1, keepdims=True)
        norms[norms == 0] = 1.0
        return (vecs / norms).astype(np.float32)

    def encode_images(self, images):
        """合并图（双塔同图）：喂 dummy 文本，只取 image_embeds。"""
        dummy = [[self.tokenizer.cls, self.tokenizer.sep]] * len(images)
        out = self._run(self._preprocess(images), dummy)
        return self._normalize(out["image_embeds"])

    def encode_text(self, text):
        ids = self.tokenizer.encode(text)
        dummy_img = self.np.zeros((1, 3, IMAGE_SIZE, IMAGE_SIZE), dtype=self.np.float32)
        out = self._run(dummy_img, [ids])
        return self._normalize(out["text_embeds"])[0]


# ---------------------------------------------------------------- 向量库

class VectorStore:
    def __init__(self, path):
        os.makedirs(os.path.dirname(path), exist_ok=True)
        self.lock = threading.Lock()
        self.db = sqlite3.connect(path, check_same_thread=False)
        self.db.execute(
            "CREATE TABLE IF NOT EXISTS vectors ("
            " image_id INTEGER PRIMARY KEY,"
            " user_id INTEGER NOT NULL DEFAULT 0,"
            " dim INTEGER NOT NULL,"
            " vector BLOB NOT NULL,"
            " updated_at INTEGER NOT NULL)")
        self.db.execute(
            "CREATE INDEX IF NOT EXISTS idx_vectors_user ON vectors(user_id)")
        self.db.commit()
        self._cache = {}  # user_id(None=全部) -> (ids, matrix)

    def upsert_many(self, rows):
        """rows: [(image_id, user_id, vector_float32_ndarray)]"""
        now = int(time.time())
        with self.lock:
            self.db.executemany(
                "INSERT INTO vectors(image_id,user_id,dim,vector,updated_at)"
                " VALUES(?,?,?,?,?)"
                " ON CONFLICT(image_id) DO UPDATE SET user_id=excluded.user_id,"
                " dim=excluded.dim, vector=excluded.vector,"
                " updated_at=excluded.updated_at",
                [(int(i), int(u), int(v.shape[0]), v.tobytes(), now)
                 for i, u, v in rows])
            self.db.commit()
            self._cache.clear()

    def delete(self, image_ids):
        with self.lock:
            cur = self.db.executemany(
                "DELETE FROM vectors WHERE image_id=?",
                [(int(i),) for i in image_ids])
            self.db.commit()
            self._cache.clear()
            return cur.rowcount if cur.rowcount and cur.rowcount > 0 else 0

    def count(self):
        with self.lock:
            return self.db.execute("SELECT COUNT(*) FROM vectors").fetchone()[0]

    def get(self, image_id):
        import numpy as np
        with self.lock:
            row = self.db.execute(
                "SELECT vector FROM vectors WHERE image_id=?",
                (int(image_id),)).fetchone()
        if not row:
            return None
        return np.frombuffer(row[0], dtype=np.float32).copy()

    def matrix(self, user_id):
        """(ids, 归一化向量矩阵)；user_id 为 None 时全部。个人量级全表余弦。"""
        import numpy as np
        with self.lock:
            if user_id in self._cache:
                return self._cache[user_id]
            if user_id is None:
                rows = self.db.execute(
                    "SELECT image_id, vector FROM vectors").fetchall()
            else:
                rows = self.db.execute(
                    "SELECT image_id, vector FROM vectors WHERE user_id=?",
                    (int(user_id),)).fetchall()
            if rows:
                ids = [r[0] for r in rows]
                mat = np.stack([np.frombuffer(r[1], dtype=np.float32)
                                for r in rows])
            else:
                ids, mat = [], np.empty((0, DIM), dtype=np.float32)
            self._cache[user_id] = (ids, mat)
            return ids, mat


STORE = None  # VectorStore，就绪后赋值（numpy 依赖引导完成后）


def topk(query_vec, user_id, limit, exclude_id=None):
    ids, mat = STORE.matrix(user_id)
    if not ids:
        return []
    scores = mat @ query_vec
    order = scores.argsort()[::-1]
    results = []
    for idx in order:
        image_id = ids[idx]
        if exclude_id is not None and image_id == exclude_id:
            continue
        results.append({"image_id": int(image_id),
                        "score": round(float(scores[idx]), 6)})
        if len(results) >= limit:
            break
    return results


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
            url, headers={"User-Agent": "slink-semantic-search/0.1"})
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
        img = Image.open(io.BytesIO(data))
        img.load()
        return img
    except Exception as e:
        raise BadRequest(f"图片解码失败: {e}")


def _image_id(item):
    v = item.get("image_id")
    if v is None:
        raise BadRequest("缺少 image_id")
    return int(v)


def cap_embed(body):
    _require_ready()
    image_id = _image_id(body)
    img = _load_image(body)
    vec = MODEL.encode_images([img])[0]
    STORE.upsert_many([(image_id, int(body.get("user_id") or 0), vec)])
    return {"ok": True, "dim": int(vec.shape[0])}


def cap_embed_batch(body):
    _require_ready()
    items = body.get("items")
    if not isinstance(items, list):
        raise BadRequest("items 必须是数组")
    failed, pending = [], []  # pending: (image_id, user_id, PIL)
    for item in items:
        try:
            pending.append((_image_id(item), int(item.get("user_id") or 0),
                            _load_image(item)))
        except Exception as e:
            log("embed_batch item failed:", e)
            failed.append(item.get("image_id"))
    embedded = 0
    chunk = 8
    for i in range(0, len(pending), chunk):
        part = pending[i:i + chunk]
        try:
            vecs = MODEL.encode_images([p[2] for p in part])
            STORE.upsert_many([(p[0], p[1], vecs[j])
                               for j, p in enumerate(part)])
            embedded += len(part)
        except Exception as e:
            log("embed_batch chunk failed, 逐张重试:", e)
            for image_id, user_id, img in part:
                try:
                    vec = MODEL.encode_images([img])[0]
                    STORE.upsert_many([(image_id, user_id, vec)])
                    embedded += 1
                except Exception:
                    failed.append(image_id)
    return {"ok": True, "embedded": embedded, "failed": failed}


def _limit(body, default=60):
    try:
        return max(1, min(500, int(body.get("limit") or default)))
    except (TypeError, ValueError):
        return default


def _user_filter(body):
    """user_id>0 按用户隔离；没传或 0（管理员）则全库。"""
    v = body.get("user_id")
    if v is None:
        return None
    uid = int(v)
    return uid if uid > 0 else None


def cap_search(body):
    _require_ready()
    query = (body.get("query") or "").strip()
    if not query:
        raise BadRequest("query 不能为空")
    vec = MODEL.encode_text(query)
    return {"results": topk(vec, _user_filter(body), _limit(body))}


def cap_similar(body):
    _require_ready()
    image_id = _image_id(body)
    vec = STORE.get(image_id)
    if vec is None:
        raise BadRequest(f"image_id {image_id} 尚未索引（先 embed）")
    return {"results": topk(vec, _user_filter(body), _limit(body),
                            exclude_id=image_id)}


def cap_delete(body):
    _require_ready()
    ids = body.get("image_ids")
    if not isinstance(ids, list):
        raise BadRequest("image_ids 必须是数组")
    return {"ok": True, "deleted": STORE.delete(ids)}


CAPABILITIES = {
    "/embed": cap_embed,
    "/embed_batch": cap_embed_batch,
    "/search": cap_search,
    "/similar": cap_similar,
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
            indexed = 0
            if STORE is not None:
                try:
                    indexed = STORE.count()
                except Exception:
                    pass
            # 始终 200：下载/安装期间核心启动健康检查要能通过，状态看 body。
            self._send(200, {
                "status": "ok" if phase == "ok" else phase,
                "model_ready": MODEL is not None,
                "indexed": indexed,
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
        STORE = VectorStore(DB_PATH)
        model_path, vocab_path = ensure_model_files()
        STATE.set("loading", "加载模型…")
        MODEL = Model(model_path, vocab_path)
        STATE.set("ok", f"就绪，已索引 {STORE.count()} 张")
    except Exception as e:  # noqa: BLE001
        STATE.fail(e)


def main():
    port = int(os.environ.get("SLINK_PLUGIN_PORT") or 18091)
    server = ThreadingHTTPServer(("127.0.0.1", port), Handler)
    threading.Thread(target=bootstrap, daemon=True).start()
    log(f"listening on 127.0.0.1:{port}, data_dir={DATA_DIR}")
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass


if __name__ == "__main__":
    main()
