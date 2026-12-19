#!/usr/bin/env python3
"""Slink 插件：去水印 / 图片修复（MI-GAN inpainting ONNX + 传统修复兜底）。

用途：修复用户自己图片上的水印、污点或不需要的元素（框选区域后 inpainting
补全背景）。请仅处理自己拥有权利的图片。

契约（见核心 plugin/manifest.go）：
  - 核心注入 SLINK_PLUGIN_PORT，插件只监听 127.0.0.1:<port>。
  - GET  /health            健康检查（下载/安装期间也返回 200，状态在 body 里）
  - POST /inpaint           {image_base64, mask_base64|regions, format?, dilate?}
                            -> {image_base64, mime_type, method, width, height}
                            mask 约定：白色（>127）= 待修复区域；regions 为
                            [[x,y,w,h],...] 像素坐标（原图坐标系）。
  - POST /detect_watermark  {image_base64}
                            -> {regions:[[x,y,w,h]...], confidence, note}
                            启发式角落文字检测，不可靠，仅供参考，手动框选为主。

模型：MI-GAN（Picsart AI Research，ICCV 2023，MIT 许可，含权重）的官方
ONNX pipeline 版 migan_pipeline_v2.onnx（约 28MB，andraniksargsyan/migan）。
输入 uint8 RGB + uint8 mask（255=保留，0=填充），任意尺寸，图内自带
围绕孔洞裁剪→512×512 填充→贴回。首次启动自动下载到
SLINK_PLUGIN_DATA_DIR/model/ 并校验 SHA-256，不随插件包分发。
选它而非 LaMa：LaMa fp32 ONNX 约 208MB，MI-GAN 28MB 且 CPU 更快，
水印这种小面积修复质量足够。训练数据 Places2 条款为非商用研究，
MIT 覆盖代码与权重，商用前请自行评估（见 README）。

降级：模型下载失败/不可用时自动降级传统修复——有 OpenCV 用 Telea，
没有用纯 numpy 扩散填充；/health 的 status=degraded、model_ready=false，
/inpaint 返回的 method 字段标明实际用的方法，不假装用了模型。

依赖：onnxruntime + numpy + pillow（必需）；opencv-python-headless（可选，
仅降级路径用，装不上不影响模型路径）。首次启动自动 pip install --target
到 data_dir/pylibs，不污染系统环境。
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

PLUGIN_ID = "dewatermark"

HF_REPO = "andraniksargsyan/migan"
MODEL_FILE = "migan_pipeline_v2.onnx"
MODEL_SHA256 = "6f1f3530a1a2324b19752018ce756088b07973cda8d7d890034ace5c8a48c40b"
MODEL_SIZE = 28079181

MAX_BODY = 64 << 20        # 与核心转发上限一致
MAX_IMAGE_BYTES = 32 << 20
MAX_PIXELS = 64_000_000    # 64MP 上限，防解压炸弹拖垮内存

DATA_DIR = os.environ.get("SLINK_PLUGIN_DATA_DIR") or os.path.join(
    os.path.dirname(os.path.abspath(__file__)), "data")
MODEL_DIR = os.path.join(DATA_DIR, "model")
PYLIBS_DIR = os.path.join(DATA_DIR, "pylibs")
HERE = os.path.dirname(os.path.abspath(__file__))


def log(*args):
    print(f"[{PLUGIN_ID}]", *args, flush=True)


# ---------------------------------------------------------------- 状态

class State:
    """插件生命周期状态，/health 直接读它。"""

    def __init__(self):
        self.lock = threading.Lock()
        # installing|downloading|loading|ok|degraded|error
        self.phase = "starting"
        self.detail = "启动中"
        self.progress = None
        self.error = None

    def set(self, phase, detail, progress=None):
        with self.lock:
            self.phase, self.detail, self.progress = phase, detail, progress
        log(phase, detail)

    def snapshot(self):
        with self.lock:
            return self.phase, self.detail, self.progress, self.error


STATE = State()
SESSION = None       # onnxruntime InferenceSession，就绪后赋值
SESSION_LOCK = threading.Lock()
DEPS_READY = False   # numpy/pillow 可用（降级路径也需要）
CV2 = None           # opencv 模块（可选）


# ---------------------------------------------------------------- 依赖引导

def _pip_install(req_file, label):
    tmp_dir = os.path.join(DATA_DIR, "tmp")
    os.makedirs(tmp_dir, exist_ok=True)
    os.makedirs(PYLIBS_DIR, exist_ok=True)
    cmd = [sys.executable, "-m", "pip", "install", "--target", PYLIBS_DIR,
           "--no-cache-dir", "-r", os.path.join(HERE, req_file)]
    log("running:", " ".join(cmd))
    env = dict(os.environ, TMPDIR=tmp_dir)
    proc = subprocess.run(cmd, capture_output=True, text=True, env=env)
    if proc.returncode != 0:
        log(f"pip({label}) 失败，尝试 ensurepip 后重试:", proc.stderr[-500:])
        subprocess.run([sys.executable, "-m", "ensurepip", "--upgrade"],
                       capture_output=True, text=True)
        proc = subprocess.run(cmd, capture_output=True, text=True, env=env)
    return proc


def ensure_deps():
    """确保 numpy/pillow/onnxruntime 可导入；OpenCV 可选，失败不致命。"""
    global CV2
    if os.path.isdir(PYLIBS_DIR) and PYLIBS_DIR not in sys.path:
        sys.path.insert(0, PYLIBS_DIR)

    def core_ok():
        import numpy  # noqa: F401
        import onnxruntime  # noqa: F401
        from PIL import Image  # noqa: F401

    try:
        core_ok()
    except ImportError:
        STATE.set("installing", "首次启动：安装 Python 依赖（onnxruntime/numpy/pillow）…")
        proc = _pip_install("requirements.txt", "core")
        if proc.returncode != 0:
            raise RuntimeError(
                "依赖安装失败（需要能访问 PyPI，或预先 pip install -r requirements.txt）: "
                + (proc.stderr or proc.stdout)[-800:])
        if PYLIBS_DIR not in sys.path:
            sys.path.insert(0, PYLIBS_DIR)
        core_ok()

    if os.environ.get("SLINK_DEWATERMARK_NO_CV2"):
        log("SLINK_DEWATERMARK_NO_CV2 已设，跳过 OpenCV，降级用 numpy 扩散")
        return
    try:
        import cv2
        CV2 = cv2
        log("opencv 可用，降级路径用 Telea:", cv2.__version__)
    except ImportError:
        STATE.set("installing", "安装可选依赖 OpenCV（传统修复兜底）…")
        proc = _pip_install("requirements-optional.txt", "opencv")
        if proc.returncode == 0:
            try:
                import cv2
                CV2 = cv2
                log("opencv 安装完成:", cv2.__version__)
            except ImportError as e:
                log("opencv 装完仍不可导入，降级用 numpy 扩散:", e)
        else:
            log("opencv 安装失败（不影响模型路径），降级用 numpy 扩散:",
                (proc.stderr or "")[-300:])


# ---------------------------------------------------------------- 模型下载

def _sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def _download(url, dest, label):
    if os.path.isfile(dest) and os.path.getsize(dest) == MODEL_SIZE \
            and _sha256(dest) == MODEL_SHA256:
        return
    os.makedirs(os.path.dirname(dest), exist_ok=True)
    part = dest + ".part"
    have = os.path.getsize(part) if os.path.isfile(part) else 0
    if have >= MODEL_SIZE:
        have = 0
        os.remove(part)
    headers = {"User-Agent": "slink-dewatermark/0.1"}
    if have:
        headers["Range"] = f"bytes={have}-"
    req = urllib.request.Request(url, headers=headers)
    STATE.set("downloading", f"下载{label}：{url}")
    with urllib.request.urlopen(req, timeout=60) as resp:
        if have and resp.status != 206:
            have = 0
        total = resp.headers.get("Content-Length")
        total = (int(total) + have) if total else MODEL_SIZE
        mode = "ab" if have else "wb"
        done, last_report = have, 0.0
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
    if done != MODEL_SIZE:
        raise RuntimeError(f"{label}下载不完整：{done}/{MODEL_SIZE} 字节，重试将续传")
    if _sha256(part) != MODEL_SHA256:
        os.remove(part)
        raise RuntimeError(f"{label} SHA-256 校验失败，已删除，请重试或换镜像")
    os.replace(part, dest)
    log(f"{label}下载完成并校验通过：{dest}")


def ensure_model():
    preset = os.environ.get("SLINK_DEWATERMARK_MODEL_PATH")
    if preset and os.path.isfile(preset):
        return preset
    model_path = os.path.join(MODEL_DIR, MODEL_FILE)
    endpoint = (os.environ.get("HF_ENDPOINT") or "https://huggingface.co").rstrip("/")
    url = os.environ.get("SLINK_DEWATERMARK_MODEL_URL") or \
        f"{endpoint}/{HF_REPO}/resolve/main/{MODEL_FILE}"
    _download(url, model_path, "MI-GAN 模型（约 28MB）")
    return model_path


def load_session(model_path):
    import onnxruntime as ort
    opts = ort.SessionOptions()
    threads = int(os.environ.get("SLINK_DEWATERMARK_THREADS") or 0) or \
        min(4, os.cpu_count() or 1)
    opts.intra_op_num_threads = threads
    opts.inter_op_num_threads = 1
    # 关 CPU arena：推理后不长期占着峰值内存（小服务器友好，速度影响很小）
    opts.enable_cpu_mem_arena = False
    opts.enable_mem_pattern = False
    session = ort.InferenceSession(
        model_path, sess_options=opts, providers=["CPUExecutionProvider"])
    log("model inputs:", [(i.name, i.type) for i in session.get_inputs()],
        "outputs:", [o.name for o in session.get_outputs()])
    return session


# ---------------------------------------------------------------- 图像工具

class BadRequest(Exception):
    pass


class NotReady(Exception):
    pass


def _decode_b64(value, what):
    if not value or not isinstance(value, str):
        raise BadRequest(f"缺少 {what}")
    if value.startswith("data:"):
        value = value.split(",", 1)[-1]
    try:
        data = base64.b64decode(value, validate=False)
    except Exception as e:
        raise BadRequest(f"{what} 解码失败: {e}")
    if len(data) > MAX_IMAGE_BYTES:
        raise BadRequest(f"{what} 过大（>32MB）")
    return data


def _load_image(body):
    from PIL import Image
    data = _decode_b64(body.get("image_base64"), "image_base64")
    try:
        img = Image.open(io.BytesIO(data))
        img.load()
    except Exception as e:
        raise BadRequest(f"图片解码失败: {e}")
    if img.width * img.height > MAX_PIXELS:
        raise BadRequest("图片像素过大（>64MP）")
    return img


def _build_mask(body, width, height):
    """返回 uint8 numpy mask：255=待修复，0=保留。"""
    import numpy as np
    mask = np.zeros((height, width), dtype=np.uint8)
    if body.get("mask_base64"):
        from PIL import Image
        data = _decode_b64(body["mask_base64"], "mask_base64")
        try:
            m = Image.open(io.BytesIO(data)).convert("L")
            m.load()
        except Exception as e:
            raise BadRequest(f"mask 解码失败: {e}")
        if m.size != (width, height):
            m = m.resize((width, height), Image.NEAREST)
        arr = np.asarray(m)
        mask = np.where(arr > 127, 255, 0).astype(np.uint8)
        if body.get("mask_inverted"):
            mask = np.where(mask > 0, 0, 255).astype(np.uint8)
    regions = body.get("regions")
    if regions:
        if not isinstance(regions, list):
            raise BadRequest("regions 必须是 [[x,y,w,h],...] 数组")
        for r in regions:
            try:
                x, y, w, h = (int(round(float(v))) for v in r[:4])
            except Exception:
                raise BadRequest(f"regions 元素格式错误: {r!r}")
            x0, y0 = max(0, x), max(0, y)
            x1, y1 = min(width, x + w), min(height, y + h)
            if x1 > x0 and y1 > y0:
                mask[y0:y1, x0:x1] = 255
    if not mask.any():
        raise BadRequest("没有待修复区域：请提供 mask_base64 或 regions")
    if mask.all():
        raise BadRequest("待修复区域覆盖全图，无背景可参考")
    dilate = body.get("dilate")
    dilate = 2 if dilate is None else max(0, min(32, int(dilate)))
    if dilate:
        mask = _dilate(mask, dilate)
    return mask


def _dilate(mask, px):
    """二值膨胀（numpy 平移 OR，px 小够用；有 cv2 走 cv2）。"""
    import numpy as np
    if CV2 is not None:
        kernel = CV2.getStructuringElement(
            CV2.MORPH_ELLIPSE, (2 * px + 1, 2 * px + 1))
        return CV2.dilate(mask, kernel)
    out = mask.copy()
    for dy in range(-px, px + 1):
        for dx in range(-px, px + 1):
            if dx * dx + dy * dy > px * px:
                continue
            shifted = np.zeros_like(mask)
            ys = slice(max(0, dy), mask.shape[0] + min(0, dy))
            xs = slice(max(0, dx), mask.shape[1] + min(0, dx))
            yt = slice(max(0, -dy), mask.shape[0] + min(0, -dy))
            xt = slice(max(0, -dx), mask.shape[1] + min(0, -dx))
            shifted[ys, xs] = mask[yt, xt]
            out = np.maximum(out, shifted)
    return out


def _crop_box(mask, width, height):
    """围绕待修复区域裁剪并留上下文，界定模型输入规模。"""
    import numpy as np
    ys, xs = np.nonzero(mask)
    x0, x1, y0, y1 = int(xs.min()), int(xs.max()) + 1, int(ys.min()), int(ys.max()) + 1
    bw, bh = x1 - x0, y1 - y0
    margin = max(96, int(1.0 * max(bw, bh)))
    # 裁剪框上限约 1600px，超大图小水印也不把整图喂模型
    margin = min(margin, max(64, (1600 - max(bw, bh)) // 2))
    # 裁剪框尽量不小于 512（模型内部工作尺寸），上下文越足补得越自然
    cx0 = max(0, x0 - margin)
    cy0 = max(0, y0 - margin)
    cx1 = min(width, x1 + margin)
    cy1 = min(height, y1 + margin)
    if cx1 - cx0 < 768:
        need = 768 - (cx1 - cx0)
        cx0 = max(0, cx0 - need // 2)
        cx1 = min(width, cx1 + need - need // 2)
    if cy1 - cy0 < 768:
        need = 768 - (cy1 - cy0)
        cy0 = max(0, cy0 - need // 2)
        cy1 = min(height, cy1 + need - need // 2)
    return cx0, cy0, cx1, cy1


# ---------------------------------------------------------------- 修复实现

def _inpaint_migan(rgb, mask):
    """rgb: HxWx3 uint8, mask: HxW uint8(255=修复)。返回同尺寸 rgb。"""
    import numpy as np
    height, width = mask.shape
    cx0, cy0, cx1, cy1 = _crop_box(mask, width, height)
    crop = rgb[cy0:cy1, cx0:cx1]
    crop_mask = mask[cy0:cy1, cx0:cx1]
    # MI-GAN pipeline 约定：image uint8 [1,3,H,W]，mask uint8 [1,1,H,W]
    # 255=保留、0=填充，与本插件 mask 约定相反，取反。
    image_in = np.ascontiguousarray(crop.transpose(2, 0, 1)[None])
    mask_in = np.ascontiguousarray(
        np.where(crop_mask > 0, 0, 255).astype(np.uint8)[None, None])
    input_names = [i.name for i in SESSION.get_inputs()]
    feeds = {input_names[0]: image_in, input_names[1]: mask_in}
    with SESSION_LOCK:
        result = SESSION.run(None, feeds)[0]
    filled = np.clip(result[0].transpose(1, 2, 0), 0, 255).astype(np.uint8)
    if filled.shape[:2] != crop.shape[:2]:
        from PIL import Image
        filled = np.asarray(Image.fromarray(filled).resize(
            (crop.shape[1], crop.shape[0]), Image.BILINEAR))
    out = rgb.copy()
    region = out[cy0:cy1, cx0:cx1]
    # 只替换 mask 内像素，边缘 1px 羽化避免接缝
    alpha = _feather_alpha(crop_mask)
    blended = (filled.astype(np.float32) * alpha[..., None] +
               region.astype(np.float32) * (1 - alpha[..., None]))
    out[cy0:cy1, cx0:cx1] = np.clip(blended, 0, 255).astype(np.uint8)
    return out


def _feather_alpha(mask):
    """mask 内=1，边缘向外 2px 线性衰减。"""
    import numpy as np
    alpha = (mask > 0).astype(np.float32)
    grown = alpha.copy()
    for step, weight in ((1, 0.66), (2, 0.33)):
        dilated = _dilate(mask, step) > 0
        grown = np.where(dilated, np.maximum(grown, weight), grown)
    return np.maximum(alpha, grown)


def _inpaint_opencv(rgb, mask):
    import numpy as np
    bgr = rgb[:, :, ::-1].copy()
    filled = CV2.inpaint(bgr, mask, 3, CV2.INPAINT_TELEA)
    return filled[:, :, ::-1].copy()


def _inpaint_diffusion(rgb, mask):
    """纯 numpy 多尺度扩散填充（无模型无 OpenCV 时的最后兜底）。

    对裁剪区做金字塔：粗尺度先把颜色扩散进孔洞，再逐级上采样细化。
    水印文字这种细笔画掩码效果尚可，大面积区域会糊——如实降级。
    """
    import numpy as np
    height, width = mask.shape
    cx0, cy0, cx1, cy1 = _crop_box(mask, width, height)
    crop = rgb[cy0:cy1, cx0:cx1].astype(np.float32)
    hole = mask[cy0:cy1, cx0:cx1] > 0

    def diffuse(img, hole_mask, iters):
        known = ~hole_mask
        out = img.copy()
        if known.any():
            out[hole_mask] = img[known].mean(axis=0)
        for _ in range(iters):
            acc = np.zeros_like(out)
            cnt = np.zeros(hole_mask.shape, dtype=np.float32)
            for dy, dx in ((1, 0), (-1, 0), (0, 1), (0, -1)):
                shifted = np.roll(out, (dy, dx), axis=(0, 1))
                # roll 会卷边，把卷过来的边清掉
                if dy == 1:
                    shifted[0] = out[0]
                elif dy == -1:
                    shifted[-1] = out[-1]
                if dx == 1:
                    shifted[:, 0] = out[:, 0]
                elif dx == -1:
                    shifted[:, -1] = out[:, -1]
                acc += shifted
                cnt += 1
            avg = acc / cnt[..., None]
            out[hole_mask] = avg[hole_mask]
        return out

    # 金字塔层数：最粗层短边约 32px
    levels = [(crop, hole)]
    while min(levels[-1][0].shape[:2]) > 64 and len(levels) < 6:
        img, hm = levels[-1]
        h2, w2 = img.shape[0] // 2, img.shape[1] // 2
        if h2 < 8 or w2 < 8:
            break
        small = img[:h2 * 2, :w2 * 2].reshape(h2, 2, w2, 2, 3).mean(axis=(1, 3))
        small_hole = hm[:h2 * 2, :w2 * 2].reshape(h2, 2, w2, 2).any(axis=(1, 3))
        levels.append((small, small_hole))

    filled = None
    for img, hm in reversed(levels):
        if filled is not None:
            from PIL import Image
            up = np.asarray(Image.fromarray(
                np.clip(filled, 0, 255).astype(np.uint8)).resize(
                (img.shape[1], img.shape[0]), Image.BILINEAR)).astype(np.float32)
            img = img.copy()
            img[hm] = up[hm]
        filled = diffuse(img, hm, iters=60)

    out = rgb.copy()
    region = out[cy0:cy1, cx0:cx1].astype(np.float32)
    alpha = _feather_alpha(mask[cy0:cy1, cx0:cx1])
    blended = filled * alpha[..., None] + region * (1 - alpha[..., None])
    out[cy0:cy1, cx0:cx1] = np.clip(blended, 0, 255).astype(np.uint8)
    return out


def cap_inpaint(body):
    if not DEPS_READY:
        phase, detail, progress, _ = STATE.snapshot()
        raise NotReady(f"not_ready: {phase} {detail}")
    import numpy as np
    from PIL import Image
    t0 = time.time()
    img = _load_image(body)
    alpha = None
    if img.mode in ("RGBA", "LA") or (img.mode == "P" and "transparency" in img.info):
        rgba = img.convert("RGBA")
        alpha = rgba.split()[3]
        rgb_img = rgba.convert("RGB")
    else:
        rgb_img = img.convert("RGB")
    rgb = np.asarray(rgb_img).copy()
    height, width = rgb.shape[:2]
    mask = _build_mask(body, width, height)

    method = None
    result = None
    if SESSION is not None:
        try:
            result = _inpaint_migan(rgb, mask)
            method = "migan"
        except Exception as e:
            log("MI-GAN 推理失败，降级传统修复:", repr(e))
    if result is None:
        if CV2 is not None:
            result = _inpaint_opencv(rgb, mask)
            method = "opencv-telea"
        else:
            result = _inpaint_diffusion(rgb, mask)
            method = "diffusion"

    fmt = (body.get("format") or "png").lower()
    out_img = Image.fromarray(result)
    if alpha is not None and fmt == "png":
        out_img = out_img.convert("RGBA")
        out_img.putalpha(alpha)
    buf = io.BytesIO()
    if fmt in ("jpg", "jpeg"):
        out_img.convert("RGB").save(buf, "JPEG", quality=92)
        mime = "image/jpeg"
    else:
        out_img.save(buf, "PNG")
        mime = "image/png"
    return {
        "image_base64": base64.b64encode(buf.getvalue()).decode("ascii"),
        "mime_type": mime,
        "method": method,
        "width": width,
        "height": height,
        "elapsed_ms": int((time.time() - t0) * 1000),
    }


# ---------------------------------------------------------------- 水印检测（启发式）

def cap_detect_watermark(body):
    """角落半透明文字启发式检测：边缘密度网格聚类。

    不可靠！繁忙背景会误报、淡水印会漏报。只给候选框 + 低置信度，
    前端应让用户确认/手动框选，不要直接拿去自动修复。
    """
    if not DEPS_READY:
        phase, detail, _, _ = STATE.snapshot()
        raise NotReady(f"not_ready: {phase} {detail}")
    import numpy as np
    img = _load_image(body).convert("RGB")
    width, height = img.size
    # 缩到长边 1024 做分析，坐标最后映射回原图
    scale = min(1.0, 1024 / max(width, height))
    aw, ah = max(8, int(width * scale)), max(8, int(height * scale))
    from PIL import Image
    small = np.asarray(img.resize((aw, ah), Image.BILINEAR)).astype(np.float32)
    gray = small.mean(axis=2)
    gx = np.abs(np.gradient(gray, axis=1))
    gy = np.abs(np.gradient(gray, axis=0))
    edge = gx + gy
    # 自适应阈值：强边缘（文字笔画）远高于背景纹理
    thresh = max(28.0, float(np.percentile(edge, 96)))
    binary = edge > thresh

    # 网格化：16px 单元内边缘像素占比高 = 文字笔画密集
    cell = 16
    gw, gh = aw // cell, ah // cell
    if gw < 4 or gh < 4:
        return {"regions": [], "confidence": 0.0,
                "note": "图片太小，无法启发式检测，请手动框选"}
    grid = binary[:gh * cell, :gw * cell].reshape(gh, cell, gw, cell)
    density = grid.mean(axis=(1, 3))
    hot = density > 0.10

    # 只看四个角 + 底部条带（水印常见位置），中间区域不报
    zone = np.zeros_like(hot)
    zx, zy = max(1, int(gw * 0.45)), max(1, int(gh * 0.35))
    zone[:zy, :zx] = zone[:zy, -zx:] = True
    zone[-zy:, :zx] = zone[-zy:, -zx:] = True
    zone[int(gh * 0.82):, :] = True
    hot = hot & zone
    if not hot.any():
        return {"regions": [], "confidence": 0.0,
                "note": "未检测到角落文字样区域（启发式不可靠），请手动框选"}

    # 连通域聚类（网格 BFS）
    visited = np.zeros_like(hot)
    clusters = []
    for sy in range(gh):
        for sx in range(gw):
            if not hot[sy, sx] or visited[sy, sx]:
                continue
            stack, cells = [(sy, sx)], []
            visited[sy, sx] = True
            while stack:
                y, x = stack.pop()
                cells.append((y, x))
                for dy in (-1, 0, 1):
                    for dx in (-1, 0, 1):
                        ny, nx = y + dy, x + dx
                        if 0 <= ny < gh and 0 <= nx < gw \
                                and hot[ny, nx] and not visited[ny, nx]:
                            visited[ny, nx] = True
                            stack.append((ny, nx))
            clusters.append(cells)

    regions = []
    for cells in clusters:
        ys = [c[0] for c in cells]
        xs = [c[1] for c in cells]
        gx0, gx1, gy0, gy1 = min(xs), max(xs) + 1, min(ys), max(ys) + 1
        bw, bh = (gx1 - gx0) * cell, (gy1 - gy0) * cell
        # 文字水印形态过滤：横条状、面积占比小、格子填充率适中
        if bw < aw * 0.04 or bw > aw * 0.75:
            continue
        if bh < ah * 0.015 or bh > ah * 0.30:
            continue
        if bw < bh * 1.2:  # 太方正不像文字行
            continue
        fill = len(cells) / max(1, (gx1 - gx0) * (gy1 - gy0))
        if fill < 0.25:
            continue
        mean_density = float(np.mean([density[y, x] for y, x in cells]))
        conf = min(0.6, 0.25 + mean_density)  # 启发式，置信度封顶 0.6
        regions.append({
            "region": [int(gx0 * cell / scale), int(gy0 * cell / scale),
                       int(bw / scale), int(bh / scale)],
            "confidence": round(conf, 3),
        })
    regions.sort(key=lambda r: (r["region"][1], r["region"][0]))
    merged = []
    for r in regions:
        x, y, w, h = r["region"]
        if merged:
            px, py, pw, ph = merged[-1]["region"]
            same_line = abs(y - py) < max(h, ph) * 0.6
            gap = x - (px + pw)
            if same_line and -pw * 0.2 < gap < width * 0.10:
                nx, ny = min(px, x), min(py, y)
                merged[-1]["region"] = [nx, ny,
                                         max(px + pw, x + w) - nx,
                                         max(py + ph, y + h) - ny]
                merged[-1]["confidence"] = max(merged[-1]["confidence"],
                                               r["confidence"])
                continue
        merged.append(r)
    regions = sorted(merged, key=lambda r: -r["confidence"])[:4]
    return {
        "regions": [r["region"] for r in regions],
        "confidence": regions[0]["confidence"] if regions else 0.0,
        "candidates": regions,
        "note": "启发式检测不可靠（可能误报/漏报），请确认后再修复，手动框选为主",
    }


CAPABILITIES = {
    "/inpaint": cap_inpaint,
    "/detect_watermark": cap_detect_watermark,
}


# ---------------------------------------------------------------- HTTP 服务

class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):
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
            self._send(200, {
                "status": phase,
                "model_ready": SESSION is not None,
                "fallback_ready": DEPS_READY,
                "fallback_method": "opencv-telea" if CV2 is not None else "diffusion",
                "detail": detail,
                "progress": progress,
                "error": error,
                "plugin": PLUGIN_ID,
                "model": "migan_pipeline_v2",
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
        except Exception as e:  # noqa: BLE001
            log("capability error:", self.path, repr(e))
            self._send(500, {"error": str(e)})


def bootstrap():
    global SESSION, DEPS_READY
    try:
        os.makedirs(DATA_DIR, exist_ok=True)
        ensure_deps()
        DEPS_READY = True
    except Exception as e:  # noqa: BLE001
        STATE.set("error", f"依赖准备失败: {e}")
        with STATE.lock:
            STATE.error = str(e)
        log("ERROR", e)
        return
    try:
        model_path = ensure_model()
        STATE.set("loading", "加载 MI-GAN 模型…")
        SESSION = load_session(model_path)
        STATE.set("ok", "就绪（MI-GAN 模型可用）")
    except Exception as e:  # noqa: BLE001 - 模型失败降级，不让插件死
        with STATE.lock:
            STATE.error = str(e)
        STATE.set("degraded",
                  f"模型不可用（{e}），降级传统修复"
                  f"（{'OpenCV Telea' if CV2 is not None else 'numpy 扩散'}）")
        log("模型准备失败，降级运行:", repr(e))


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
