#!/usr/bin/env python3
"""Slink 插件：AI 超分辨率放大（Real-ESRGAN realesr-general-x4v3，ONNX fp32）。

契约（见核心 plugin/manifest.go）：
  - 核心注入 SLINK_PLUGIN_PORT，插件只监听 127.0.0.1:<port>。
  - GET  /health    健康检查（模型下载/安装期间也返回 200，状态在 body 里）
  - POST /upscale   {image_base64, scale:2|4, format?: "jpeg"|"png"}
                    -> {image_base64, mime_type, width, height, scale}

模型：xinntao/Real-ESRGAN 官方权重 realesr-general-x4v3（SRVGGNetCompact，
1.2M 参数，BSD-3-Clause）的 ONNX 转换（skillsafe-ai/realesr-general-x4v3
的 model.onnx，约 4.9MB，动态 H/W，输入 RGB float32 [0,1] NCHW，
输出 4 倍尺寸）。首次启动自动下载到 SLINK_PLUGIN_DATA_DIR/model/ 并校验
SHA-256，不随插件包分发。选轻量版而非 RealESRGAN_x4plus（64MB、16.7M
参数，CPU 慢一个量级）：个人照片放大场景 general-x4v3 质量/速度更均衡。

scale=2 的做法与官方 --outscale 一致：模型先出 4x，再 Lanczos 缩到 2x，
耗时与 4x 相同但细节优于直接插值。大图分块推理（tile 256 + pad 16）
防内存爆；输入限制见 MAX_* 常量，超限明确报错不硬扛。

依赖：onnxruntime + numpy + pillow。首次启动若当前 Python 缺依赖，
自动 pip install --target 到 data_dir/pylibs（不污染系统环境）；
下载/安装进度通过 /health 的 status/detail 可见，期间能力接口返回 503。
"""

import base64
import hashlib
import io
import json
import os
import subprocess
import sys
import threading
import time
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PLUGIN_ID = "upscale"
MODEL_NAME = "realesr-general-x4v3"
MODEL_SCALE = 4

HF_REPO = "skillsafe-ai/realesr-general-x4v3"
MODEL_FILE = "model.onnx"
# skillsafe-ai 模型卡公布的 model.onnx SHA-256；下载后校验，防镜像/传输损坏。
MODEL_SHA256 = "a946f7a9397021b9b6b7e71df3d2821b04cc09ff244423b7ca79cb191ce4a00e"

MAX_BODY = 64 << 20          # 与核心转发上限一致
MAX_IMAGE_BYTES = 32 << 20
MAX_INPUT_DIM = 2048         # 输入单边上限（px）
MAX_INPUT_PIXELS = 4_200_000  # 输入总像素上限（约 2048x2048）
TILE = 256                   # 分块边长（输入像素）
TILE_PAD = 16                # 分块重叠上下文，拼接时裁掉

DATA_DIR = os.environ.get("SLINK_PLUGIN_DATA_DIR") or os.path.join(
    os.path.dirname(os.path.abspath(__file__)), "data")
MODEL_DIR = os.path.join(DATA_DIR, "model")
PYLIBS_DIR = os.path.join(DATA_DIR, "pylibs")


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
    headers = {"User-Agent": "slink-upscale/0.1"}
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


def _verify_sha256(path, expected):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    actual = h.hexdigest()
    if actual != expected:
        os.remove(path)
        raise RuntimeError(
            f"模型 SHA-256 校验失败（期望 {expected[:16]}…，实际 {actual[:16]}…），"
            "已删除损坏文件，重启将重新下载")
    log("model sha256 ok:", actual[:16] + "…")


def ensure_model_file():
    """返回模型路径。支持离线预置与镜像；下载件校验 SHA-256。"""
    preset = os.environ.get("SLINK_UPSCALE_MODEL_PATH")
    if preset and os.path.isfile(preset):
        return preset  # 用户自备模型（如换 x4plus），不校验哈希
    model_path = os.path.join(MODEL_DIR, MODEL_FILE)
    endpoint = (os.environ.get("HF_ENDPOINT") or "https://huggingface.co").rstrip("/")
    model_url = os.environ.get("SLINK_UPSCALE_MODEL_URL") or \
        f"{endpoint}/{HF_REPO}/resolve/main/{MODEL_FILE}"
    fresh = not (os.path.isfile(model_path) and os.path.getsize(model_path) > 0)
    _download(model_url, model_path, "模型（约 4.9MB）")
    if fresh and not os.environ.get("SLINK_UPSCALE_MODEL_URL"):
        _verify_sha256(model_path, MODEL_SHA256)
    return model_path


# ---------------------------------------------------------------- 模型推理

class Model:
    def __init__(self, model_path):
        import numpy as np
        import onnxruntime as ort
        self.np = np
        opts = ort.SessionOptions()
        threads = int(os.environ.get("SLINK_UPSCALE_THREADS") or 0) or \
            min(4, os.cpu_count() or 1)
        opts.intra_op_num_threads = threads
        opts.inter_op_num_threads = 1
        self.session = ort.InferenceSession(
            model_path, sess_options=opts, providers=["CPUExecutionProvider"])
        self.input_name = self.session.get_inputs()[0].name
        self.output_name = self.session.get_outputs()[0].name
        # 串行推理：一张大图分块已吃满 CPU，并发只会抢内存。
        self.lock = threading.Lock()
        log("model input:", self.input_name, "output:", self.output_name)
        t0 = time.time()
        self._run_tile(np.zeros((3, 64, 64), dtype=np.float32))
        log(f"warmup done in {time.time()-t0:.2f}s")

    def _run_tile(self, chw):
        """chw: float32 [3,h,w] in [0,1] -> float32 [3,4h,4w]（未裁剪）。"""
        with self.lock:
            out = self.session.run(
                [self.output_name], {self.input_name: chw[None]})[0]
        return out[0]

    def upscale_rgb(self, img):
        """PIL RGB 图像 -> PIL RGB 图像（4 倍）。分块推理防内存爆。"""
        from PIL import Image
        np = self.np
        w, h = img.size
        arr = np.asarray(img, dtype=np.float32) / 255.0  # HWC
        # 输出缓冲用 uint8（2048px 输入 -> 8192px 输出时 float32 要 800MB+）
        out = np.empty((h * MODEL_SCALE, w * MODEL_SCALE, 3), dtype=np.uint8)
        for ty in range(0, h, TILE):
            for tx in range(0, w, TILE):
                # 带 pad 上下文的输入块，边缘处 pad 被图像边界截断
                x0, y0 = max(0, tx - TILE_PAD), max(0, ty - TILE_PAD)
                x1, y1 = min(w, tx + TILE + TILE_PAD), min(h, ty + TILE + TILE_PAD)
                tile = arr[y0:y1, x0:x1].transpose(2, 0, 1)
                result = self._run_tile(np.ascontiguousarray(tile))
                # 裁掉 pad 对应的输出区域，只留本块负责的中心部分
                cx0, cy0 = (tx - x0) * MODEL_SCALE, (ty - y0) * MODEL_SCALE
                cw = min(TILE, w - tx) * MODEL_SCALE
                ch = min(TILE, h - ty) * MODEL_SCALE
                patch = result[:, cy0:cy0 + ch, cx0:cx0 + cw]
                patch = np.clip(patch, 0.0, 1.0)
                out[ty * MODEL_SCALE:ty * MODEL_SCALE + ch,
                    tx * MODEL_SCALE:tx * MODEL_SCALE + cw] = \
                    (patch.transpose(1, 2, 0) * 255.0 + 0.5).astype(np.uint8)
        return Image.fromarray(out, "RGB")


# ---------------------------------------------------------------- 能力实现

class BadRequest(Exception):
    pass


class NotReady(Exception):
    pass


def _require_ready():
    if MODEL is None:
        phase, detail, _, _ = STATE.snapshot()
        raise NotReady(f"model_not_ready: {phase} {detail}")


def _load_image(body):
    from PIL import Image
    b64 = body.get("image_base64")
    if not b64:
        raise BadRequest("需要 image_base64")
    if isinstance(b64, str) and b64.startswith("data:"):
        b64 = b64.split(",", 1)[-1]
    try:
        data = base64.b64decode(b64, validate=False)
    except Exception as e:
        raise BadRequest(f"image_base64 解码失败: {e}")
    if len(data) > MAX_IMAGE_BYTES:
        raise BadRequest("图片过大（>32MB）")
    try:
        img = Image.open(io.BytesIO(data))
        img.load()
    except Exception as e:
        raise BadRequest(f"图片解码失败: {e}")
    w, h = img.size
    if w > MAX_INPUT_DIM or h > MAX_INPUT_DIM or w * h > MAX_INPUT_PIXELS:
        raise BadRequest(
            f"输入图过大（{w}x{h}）：单边上限 {MAX_INPUT_DIM}px、"
            f"总像素上限约 {MAX_INPUT_PIXELS // 1_000_000}MP，"
            "超分面向小图/老照片，大图请先缩小")
    if w < 8 or h < 8:
        raise BadRequest(f"输入图过小（{w}x{h}），至少 8x8")
    return img


def cap_upscale(body):
    _require_ready()
    from PIL import Image
    scale = body.get("scale") or 4
    if scale not in (2, 4):
        raise BadRequest("scale 只支持 2 或 4")
    fmt = (body.get("format") or "").lower()
    if fmt not in ("", "jpeg", "jpg", "png"):
        raise BadRequest("format 只支持 jpeg 或 png")

    img = _load_image(body)
    # 透明通道不进模型：RGB 超分，alpha 用 Lanczos 同步放大后拼回。
    alpha = None
    if img.mode in ("RGBA", "LA") or (img.mode == "P" and "transparency" in img.info):
        rgba = img.convert("RGBA")
        alpha = rgba.getchannel("A")
        rgb = rgba.convert("RGB")
    else:
        rgb = img.convert("RGB")

    t0 = time.time()
    out = MODEL.upscale_rgb(rgb)
    if scale == 2:
        # 官方 --outscale 做法：4x 结果 Lanczos 缩到 2x
        out = out.resize((rgb.width * 2, rgb.height * 2), Image.LANCZOS)
    if alpha is not None:
        alpha = alpha.resize(out.size, Image.LANCZOS)
        out = out.convert("RGBA")
        out.putalpha(alpha)
    elapsed = time.time() - t0

    if fmt in ("jpeg", "jpg") or (not fmt and alpha is None):
        buf = io.BytesIO()
        out.convert("RGB").save(buf, "JPEG", quality=92)
        mime = "image/jpeg"
    else:
        buf = io.BytesIO()
        out.save(buf, "PNG")
        mime = "image/png"
    data = buf.getvalue()
    log(f"upscale {rgb.width}x{rgb.height} -> {out.width}x{out.height} "
        f"({scale}x) in {elapsed:.1f}s, {len(data)/1024:.0f}KB {mime}")
    return {
        "image_base64": base64.b64encode(data).decode("ascii"),
        "mime_type": mime,
        "width": out.width,
        "height": out.height,
        "scale": scale,
    }


CAPABILITIES = {
    "/upscale": cap_upscale,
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
            # 始终 200：下载/安装期间核心启动健康检查要能通过，状态看 body。
            self._send(200, {
                "status": "ok" if phase == "ok" else phase,
                "model_ready": MODEL is not None,
                "detail": detail,
                "progress": progress,
                "error": error,
                "plugin": PLUGIN_ID,
                "model": MODEL_NAME,
                "max_input_dim": MAX_INPUT_DIM,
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
    global MODEL
    try:
        os.makedirs(DATA_DIR, exist_ok=True)
        ensure_deps()
        model_path = ensure_model_file()
        STATE.set("loading", "加载模型…")
        MODEL = Model(model_path)
        STATE.set("ok", f"就绪（{MODEL_NAME}，输入上限 {MAX_INPUT_DIM}px）")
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
