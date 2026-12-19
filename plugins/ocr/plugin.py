#!/usr/bin/env python3
"""Slink 插件：OCR 文字识别（RapidOCR / PP-OCRv4，ONNX，中文优先）。

契约（见核心 plugin/manifest.go）：
  - 核心注入 SLINK_PLUGIN_PORT，插件只监听 127.0.0.1:<port>。
  - GET  /health        健康检查（依赖安装期间也返回 200，状态在 body 里）
  - POST /ocr           {image_id, user_id?, image_base64|image_url}
                        -> {ok, text, lines:[{text, score, box:[[x,y]x4]}]}
  - POST /ocr_batch     {items:[{image_id, user_id?, image_base64|image_url}]}
                        -> {ok, done, failed:[image_id...]}
  - POST /search_text   {query, user_id?, limit?}
                        -> {results:[{image_id, snippet, text}]}
  - POST /delete        {image_ids:[...]} -> {ok, deleted}

引擎选型：RapidOCR（Apache-2.0）= PP-OCRv4 det/rec/cls 三个 ONNX 模型
（合计约 16MB，随 rapidocr-onnxruntime wheel 分发，无需单独下载模型），
中文识别质量接近 PaddleOCR 原版，体积远小于 PaddleOCR/EasyOCR 全家桶，
也远好于 Tesseract 中文。依赖首次启动自动 pip 装到
SLINK_PLUGIN_DATA_DIR/pylibs（不污染系统环境），进度见 /health，
期间能力接口返回 503。识别结果存插件自己的 SQLite（ocr.db），
search_text 用 LIKE 匹配（原文 + 去空白版，容忍 OCR 插空格）。
"""

import base64
import io
import json
import os
import re
import sqlite3
import subprocess
import sys
import threading
import time
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PLUGIN_ID = "ocr"
MAX_BODY = 64 << 20        # 与核心转发上限一致
MAX_IMAGE_BYTES = 32 << 20
# rapidocr-onnxruntime 的元数据依赖写的是完整版 opencv-python（带 GUI 库，
# 体积大且无头服务器装不上），实际只需要 cv2 的图像处理部分，故分两步装：
# 先按 requirements.txt 装显式依赖（含 opencv-python-headless 顶替），
# 再 --no-deps 装 rapidocr 本体（模型随 wheel 一起下来）。
RAPIDOCR_SPEC = "rapidocr-onnxruntime==1.4.4"

DATA_DIR = os.environ.get("SLINK_PLUGIN_DATA_DIR") or os.path.join(
    os.path.dirname(os.path.abspath(__file__)), "data")
PYLIBS_DIR = os.path.join(DATA_DIR, "pylibs")
DB_PATH = os.path.join(DATA_DIR, "ocr.db")


def log(*args):
    print(f"[{PLUGIN_ID}]", *args, flush=True)


# ---------------------------------------------------------------- 状态

class State:
    """插件生命周期状态，/health 直接读它。"""

    def __init__(self):
        self.lock = threading.Lock()
        self.phase = "starting"   # installing|loading|ok|error
        self.detail = "启动中"
        self.error = None

    def set(self, phase, detail):
        with self.lock:
            self.phase, self.detail = phase, detail
        log(phase, detail)

    def fail(self, err):
        with self.lock:
            self.phase, self.error = "error", str(err)
            self.detail = str(err)
        log("ERROR", err)

    def snapshot(self):
        with self.lock:
            return self.phase, self.detail, self.error


STATE = State()
ENGINE = None  # OcrEngine 实例，就绪后赋值


# ---------------------------------------------------------------- 依赖引导

def _try_import_deps():
    import cv2  # noqa: F401
    import numpy  # noqa: F401
    import onnxruntime  # noqa: F401
    from PIL import Image  # noqa: F401
    from rapidocr_onnxruntime import RapidOCR  # noqa: F401
    return True


def _pip_install(args, env):
    cmd = [sys.executable, "-m", "pip", "install", "--target", PYLIBS_DIR,
           "--no-cache-dir"] + args
    log("running:", " ".join(cmd))
    return subprocess.run(cmd, capture_output=True, text=True, env=env)


def ensure_deps():
    """确保依赖可导入；缺则装到 data_dir/pylibs（两步，见 RAPIDOCR_SPEC 注释）。"""
    if os.path.isdir(PYLIBS_DIR) and PYLIBS_DIR not in sys.path:
        sys.path.insert(0, PYLIBS_DIR)
    try:
        _try_import_deps()
        return
    except ImportError:
        pass

    STATE.set("installing",
              "首次启动：安装 Python 依赖（RapidOCR/onnxruntime/opencv-headless）…")
    req = os.path.join(os.path.dirname(os.path.abspath(__file__)),
                       "requirements.txt")
    os.makedirs(PYLIBS_DIR, exist_ok=True)
    # pip 解包 wheel 用临时目录；小 tmpfs 的机器上 /tmp 可能装不下，指到数据目录。
    # pip 镜像可由用户环境变量 PIP_INDEX_URL 控制（国内加速），这里不写死。
    tmp_dir = os.path.join(DATA_DIR, "tmp")
    os.makedirs(tmp_dir, exist_ok=True)
    env = dict(os.environ, TMPDIR=tmp_dir)
    for args in (["-r", req], ["--no-deps", RAPIDOCR_SPEC]):
        proc = _pip_install(args, env)
        if proc.returncode != 0:
            # 无 pip 模块时先 ensurepip 再重试一次
            log("pip 失败，尝试 ensurepip 后重试:", proc.stderr[-500:])
            subprocess.run([sys.executable, "-m", "ensurepip", "--upgrade"],
                           capture_output=True, text=True)
            proc = _pip_install(args, env)
        if proc.returncode != 0:
            raise RuntimeError(
                "依赖安装失败（需要能访问 PyPI，或预先按 README 装好依赖）: "
                + (proc.stderr or proc.stdout)[-800:])
    if PYLIBS_DIR not in sys.path:
        sys.path.insert(0, PYLIBS_DIR)
    _try_import_deps()


# ---------------------------------------------------------------- OCR 引擎

class OcrEngine:
    def __init__(self):
        from rapidocr_onnxruntime import RapidOCR
        # RapidOCR 非线程安全（内部 session 复用），串行化识别；
        # 个人量级单张几百毫秒，排队可接受。
        self.lock = threading.Lock()
        t0 = time.time()
        self.ocr = RapidOCR()
        log(f"RapidOCR 模型加载完成 {time.time()-t0:.2f}s")

    def recognize(self, pil_img):
        """PIL 图像 -> lines:[{text, score, box}]，按阅读顺序（先上后下）排。"""
        import numpy as np
        arr = np.asarray(pil_img.convert("RGB"))[:, :, ::-1]  # RGB -> BGR
        with self.lock:
            result, _elapse = self.ocr(arr)
        lines = []
        for box, text, score in (result or []):
            text = (text or "").strip()
            if not text:
                continue
            lines.append({
                "text": text,
                "score": round(float(score), 4),
                "box": [[round(float(x), 1), round(float(y), 1)]
                        for x, y in box],
            })
        lines.sort(key=lambda l: (min(p[1] for p in l["box"]),
                                  min(p[0] for p in l["box"])))
        return lines


# ---------------------------------------------------------------- 结果库

def _nospace(text):
    return re.sub(r"\s+", "", text or "")


class OcrStore:
    def __init__(self, path):
        os.makedirs(os.path.dirname(path), exist_ok=True)
        self.lock = threading.Lock()
        self.db = sqlite3.connect(path, check_same_thread=False)
        self.db.execute(
            "CREATE TABLE IF NOT EXISTS ocr_texts ("
            " image_id INTEGER PRIMARY KEY,"
            " user_id INTEGER NOT NULL DEFAULT 0,"
            " text TEXT NOT NULL DEFAULT '',"
            " text_nospace TEXT NOT NULL DEFAULT '',"
            " lines TEXT NOT NULL DEFAULT '[]',"
            " updated_at INTEGER NOT NULL)")
        self.db.execute(
            "CREATE INDEX IF NOT EXISTS idx_ocr_user ON ocr_texts(user_id)")
        self.db.commit()

    def upsert(self, image_id, user_id, lines):
        text = "\n".join(l["text"] for l in lines)
        with self.lock:
            self.db.execute(
                "INSERT INTO ocr_texts(image_id,user_id,text,text_nospace,"
                "lines,updated_at) VALUES(?,?,?,?,?,?)"
                " ON CONFLICT(image_id) DO UPDATE SET"
                " user_id=excluded.user_id, text=excluded.text,"
                " text_nospace=excluded.text_nospace, lines=excluded.lines,"
                " updated_at=excluded.updated_at",
                (int(image_id), int(user_id), text, _nospace(text),
                 json.dumps(lines, ensure_ascii=False), int(time.time())))
            self.db.commit()
        return text

    def delete(self, image_ids):
        with self.lock:
            cur = self.db.executemany(
                "DELETE FROM ocr_texts WHERE image_id=?",
                [(int(i),) for i in image_ids])
            self.db.commit()
            return cur.rowcount if cur.rowcount and cur.rowcount > 0 else 0

    def count(self):
        with self.lock:
            return self.db.execute(
                "SELECT COUNT(*) FROM ocr_texts").fetchone()[0]

    def search(self, query, user_id, limit):
        """空格分词 AND 匹配；每词在原文或去空白版里命中即可。"""
        terms = [t for t in re.split(r"\s+", query.strip()) if t]
        if not terms:
            return []
        clauses, params = [], []
        for term in terms:
            like = "%" + term.replace("\\", "\\\\").replace("%", "\\%") \
                              .replace("_", "\\_") + "%"
            clauses.append(
                "(text LIKE ? ESCAPE '\\' OR text_nospace LIKE ? ESCAPE '\\')")
            params += [like, "%" + _nospace(term) + "%"]
        sql = "SELECT image_id, text FROM ocr_texts WHERE " + \
            " AND ".join(clauses)
        if user_id is not None:
            sql += " AND user_id=?"
            params.append(int(user_id))
        sql += " ORDER BY updated_at DESC LIMIT ?"
        params.append(int(limit))
        with self.lock:
            rows = self.db.execute(sql, params).fetchall()
        return [{"image_id": int(i), "text": t,
                 "snippet": _snippet(t, terms)} for i, t in rows]


def _snippet(text, terms, width=60):
    flat = text.replace("\n", " ")
    pos = -1
    for term in terms:
        pos = flat.find(term)
        if pos >= 0:
            break
    if pos < 0:  # 命中在去空白版里，截开头
        return flat[:width] + ("…" if len(flat) > width else "")
    start = max(0, pos - width // 3)
    end = min(len(flat), pos + width)
    return ("…" if start else "") + flat[start:end] + \
        ("…" if end < len(flat) else "")


STORE = None  # OcrStore，就绪后赋值


# ---------------------------------------------------------------- 能力实现

class BadRequest(Exception):
    pass


class NotReady(Exception):
    pass


def _require_ready():
    if ENGINE is None or STORE is None:
        phase, detail, _ = STATE.snapshot()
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
            url, headers={"User-Agent": "slink-ocr/0.1"})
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


def _ocr_one(item):
    image_id = _image_id(item)
    img = _load_image(item)
    lines = ENGINE.recognize(img)
    text = STORE.upsert(image_id, int(item.get("user_id") or 0), lines)
    return text, lines


def cap_ocr(body):
    _require_ready()
    text, lines = _ocr_one(body)
    return {"ok": True, "text": text, "lines": lines}


def cap_ocr_batch(body):
    _require_ready()
    items = body.get("items")
    if not isinstance(items, list):
        raise BadRequest("items 必须是数组")
    failed, done = [], 0
    for item in items:
        try:
            _ocr_one(item)
            done += 1
        except Exception as e:
            log("ocr_batch item failed:", e)
            failed.append(item.get("image_id"))
    return {"ok": True, "done": done, "failed": failed}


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


def cap_search_text(body):
    _require_ready()
    query = (body.get("query") or "").strip()
    if not query:
        raise BadRequest("query 不能为空")
    return {"results": STORE.search(query, _user_filter(body), _limit(body))}


def cap_delete(body):
    _require_ready()
    ids = body.get("image_ids")
    if not isinstance(ids, list):
        raise BadRequest("image_ids 必须是数组")
    return {"ok": True, "deleted": STORE.delete(ids)}


CAPABILITIES = {
    "/ocr": cap_ocr,
    "/ocr_batch": cap_ocr_batch,
    "/search_text": cap_search_text,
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
            phase, detail, error = STATE.snapshot()
            indexed = 0
            if STORE is not None:
                try:
                    indexed = STORE.count()
                except Exception:
                    pass
            # 始终 200：安装期间核心启动健康检查要能通过，状态看 body。
            self._send(200, {
                "status": "ok" if phase == "ok" else phase,
                "model_ready": ENGINE is not None,
                "indexed": indexed,
                "detail": detail,
                "error": error,
                "plugin": PLUGIN_ID,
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
            phase, detail, _ = STATE.snapshot()
            self._send(503, {"error": str(e), "status": phase,
                             "detail": detail})
        except BadRequest as e:
            self._send(400, {"error": str(e)})
        except Exception as e:  # noqa: BLE001 - 插件边界，错误回给核心即可
            log("capability error:", self.path, repr(e))
            self._send(500, {"error": str(e)})


def bootstrap():
    global ENGINE, STORE
    try:
        os.makedirs(DATA_DIR, exist_ok=True)
        ensure_deps()
        STORE = OcrStore(DB_PATH)
        STATE.set("loading", "加载 OCR 模型…")
        ENGINE = OcrEngine()
        STATE.set("ok", f"就绪，已识别 {STORE.count()} 张")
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
