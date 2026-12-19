#!/usr/bin/env python3
"""Slink 插件：自动标签 + NSFW 敏感检测。

契约（见核心 plugin/manifest.go）：
  - 核心注入 SLINK_PLUGIN_PORT，插件只监听 127.0.0.1:<port>。
  - GET  /health     健康检查（下载/安装期间也返回 200，状态在 body 里）
  - POST /tag        {image_id, user_id?, image_base64|image_url, top_k?, min_score?}
                     -> {image_id, tags:[{name, score, probability}],
                         nsfw_score, is_nsfw}
  - POST /tag_batch  {items:[{image_id, user_id?, image_base64|image_url}], top_k?}
                     -> {results:[{image_id, tags, nsfw_score, is_nsfw}], failed:[...]}
  - POST /delete     {image_ids:[...]} -> {ok, deleted:0}（无状态，见下）

打标：Chinese-CLIP ViT-B/16（OFA-Sys，MIT）Xenova int8 量化 ONNX
（约 191MB，与 semantic-search 插件同模型但独立下载、互不依赖），
对预设的 140+ 中文标签做零样本分类：标签文本向量启动时预计算并缓存到
数据目录，单图只需跑图像塔。score 为余弦相似度，probability 为
temperature=0.01 的 softmax（CLIP logit scale 约 100 的等价置信度）。

NSFW：opennsfw-onnx（Yahoo open_nsfw ResNet-50 的 ONNX 版，权重
BSD-2-Clause、包 Apache-2.0，约 22.5MB 随 wheel 分发），
阈值默认 0.5，可用 SLINK_AUTOTAG_NSFW_THRESHOLD 调。

无状态设计：插件不存打标结果，核心负责落库（标签归核心数据模型管，
插件卸载/重装不丢标签）；/delete 因此是幂等空操作，仅为契约完整保留。

依赖：onnxruntime + numpy + pillow + opennsfw-onnx。首次启动缺依赖时
自动 pip install --target 到 data_dir/pylibs；模型下载到 data_dir/model/。
进度见 /health，期间能力接口返回 503。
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
import unicodedata
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PLUGIN_ID = "auto-tag"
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
LABEL_CACHE = os.path.join(DATA_DIR, "label_embeddings.npz")

# 预设中文标签集：场景 / 自然 / 动物 / 人物活动 / 食物 / 城市建筑 /
# 交通 / 物品 / 文档截图 / 艺术节日。零样本分类，改这里即可增删标签
#（标签向量缓存按标签集哈希失效，重启自动重算）。
LABELS = [
    # 自然风景
    "日落", "日出", "海边", "沙滩", "海洋", "湖泊", "河流", "瀑布",
    "森林", "草原", "雪山", "山峰", "天空", "云朵", "星空", "月亮",
    "雨天", "雪景", "彩虹", "花朵", "树木", "沙漠", "田野", "公园",
    "夜景", "夕阳", "晚霞", "岛屿", "峡谷", "冰川", "温泉", "竹林",
    # 动物植物
    "猫", "狗", "鸟", "鱼", "马", "熊猫", "兔子", "蝴蝶", "宠物",
    "野生动物", "昆虫", "植物", "盆栽", "樱花", "红叶",
    # 人物与活动
    "人物肖像", "自拍", "合影", "儿童", "老人", "情侣", "婚礼",
    "聚会", "运动", "跑步", "游泳", "旅行", "露营", "钓鱼", "工作",
    "学习", "读书", "烹饪", "购物", "演出", "比赛", "生日派对",
    # 食物
    "美食", "水果", "蔬菜", "蛋糕", "咖啡", "茶", "面条", "火锅",
    "烧烤", "甜点", "饮料", "海鲜", "寿司", "面包", "冰淇淋",
    # 城市与建筑
    "城市", "街道", "建筑", "桥梁", "寺庙", "古镇", "高楼大厦",
    "室内", "办公室", "卧室", "厨房", "餐厅", "商店", "学校",
    "医院", "机场", "火车站", "博物馆", "图书馆", "城堡", "灯塔",
    # 交通
    "汽车", "火车", "飞机", "船", "自行车", "摩托车", "地铁",
    "公交车", "轮船", "热气球",
    # 物品
    "手机", "电脑", "书本", "衣服", "鞋子", "包包", "玩具",
    "乐器", "相机", "家具", "手表", "眼镜", "化妆品", "珠宝",
    # 文档与截图
    "文档", "截图", "票据", "证件", "海报", "图表", "文字",
    "二维码", "地图", "菜单",
    # 艺术与节日
    "绘画", "动漫", "插画", "雕塑", "书法", "烟花", "节日",
    "圣诞节", "春节", "灯笼", "舞台", "电影",
    # 其他场景
    "火焰", "水中倒影", "微距特写", "黑白照片", "航拍", "全景",
]
LABEL_TEMPLATE = "一张关于{}的照片"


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
MODEL = None       # ClipModel 实例，就绪后赋值
NSFW = None        # opennsfw_onnx.NSFWClassifier 实例
LABEL_VECS = None  # 归一化标签向量矩阵 [len(LABELS), 512]


# ---------------------------------------------------------------- 依赖引导

def _try_import_deps():
    import numpy  # noqa: F401
    import onnxruntime  # noqa: F401
    import opennsfw_onnx  # noqa: F401
    from PIL import Image  # noqa: F401
    return True


def ensure_deps():
    """确保依赖可导入；缺则装到 data_dir/pylibs（不污染系统环境）。"""
    if os.path.isdir(PYLIBS_DIR) and PYLIBS_DIR not in sys.path:
        sys.path.insert(0, PYLIBS_DIR)
    try:
        _try_import_deps()
        return
    except ImportError:
        pass

    STATE.set("installing",
              "首次启动：安装 Python 依赖（onnxruntime/numpy/pillow/opennsfw-onnx）…")
    req = os.path.join(os.path.dirname(os.path.abspath(__file__)),
                       "requirements.txt")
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
    headers = {"User-Agent": "slink-auto-tag/0.1"}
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
    preset = os.environ.get("SLINK_AUTOTAG_MODEL_PATH")
    model_path = preset if preset and os.path.isfile(preset) \
        else os.path.join(MODEL_DIR, MODEL_FILE)
    vocab_path = os.path.join(MODEL_DIR, VOCAB_FILE)

    endpoint = (os.environ.get("HF_ENDPOINT")
                or "https://huggingface.co").rstrip("/")
    model_url = os.environ.get("SLINK_AUTOTAG_MODEL_URL") or \
        f"{endpoint}/{HF_REPO}/resolve/main/onnx/{MODEL_FILE}"
    vocab_url = os.environ.get("SLINK_AUTOTAG_VOCAB_URL") or \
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

class ClipModel:
    def __init__(self, model_path, vocab_path):
        import numpy as np
        import onnxruntime as ort
        self.np = np
        self.tokenizer = BertTokenizer(vocab_path)
        opts = ort.SessionOptions()
        threads = int(os.environ.get("SLINK_AUTOTAG_THREADS") or 0) or \
            min(4, os.cpu_count() or 1)
        opts.intra_op_num_threads = threads
        opts.inter_op_num_threads = 1
        self.session = ort.InferenceSession(
            model_path, sess_options=opts, providers=["CPUExecutionProvider"])
        self.input_names = {i.name for i in self.session.get_inputs()}
        self.output_names = [o.name for o in self.session.get_outputs()]
        self.lock = threading.Lock()
        log("model inputs:", sorted(self.input_names),
            "outputs:", self.output_names)

    def _preprocess(self, images):
        """PIL 图像列表 -> pixel_values float32 [N,3,224,224]（与
        ChineseCLIPProcessor 一致：直接 bicubic 缩放到 224×224 不裁剪）。"""
        from PIL import Image
        np = self.np
        batch = np.empty((len(images), 3, IMAGE_SIZE, IMAGE_SIZE),
                         dtype=np.float32)
        mean = np.array(MEAN, dtype=np.float32).reshape(3, 1, 1)
        std = np.array(STD, dtype=np.float32).reshape(3, 1, 1)
        for i, img in enumerate(images):
            img = img.convert("RGB").resize((IMAGE_SIZE, IMAGE_SIZE),
                                            Image.BICUBIC)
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

    def encode_texts(self, texts):
        """批量文本向量：双塔 batch 互相独立，dummy 图只喂 1 张。"""
        np = self.np
        dummy_img = np.zeros((1, 3, IMAGE_SIZE, IMAGE_SIZE), dtype=np.float32)
        vecs = []
        chunk = 32
        for i in range(0, len(texts), chunk):
            part = texts[i:i + chunk]
            ids = [self.tokenizer.encode(t) for t in part]
            out = self._run(dummy_img, ids)
            vecs.append(self._normalize(out["text_embeds"]))
        return np.concatenate(vecs, axis=0)


def _labels_fingerprint(model_path):
    h = hashlib.sha256()
    h.update("\n".join(LABELS).encode("utf-8"))
    h.update(LABEL_TEMPLATE.encode("utf-8"))
    try:
        st = os.stat(model_path)
        h.update(f"{st.st_size}:{int(st.st_mtime)}".encode())
    except OSError:
        pass
    return h.hexdigest()


def load_label_vecs(model, model_path):
    """标签向量预计算 + 磁盘缓存（标签集/模型变了自动失效重算）。"""
    import numpy as np
    fingerprint = _labels_fingerprint(model_path)
    if os.path.isfile(LABEL_CACHE):
        try:
            with np.load(LABEL_CACHE, allow_pickle=False) as data:
                if str(data["fingerprint"]) == fingerprint and \
                        data["vecs"].shape[0] == len(LABELS):
                    log(f"标签向量命中缓存（{len(LABELS)} 个）")
                    return data["vecs"].astype(np.float32)
        except Exception as e:
            log("标签缓存读取失败，重算:", e)
    STATE.set("loading", f"预计算 {len(LABELS)} 个标签向量…")
    t0 = time.time()
    vecs = model.encode_texts([LABEL_TEMPLATE.format(x) for x in LABELS])
    os.makedirs(DATA_DIR, exist_ok=True)
    tmp = LABEL_CACHE + ".tmp.npz"
    np.savez(tmp, vecs=vecs, fingerprint=np.array(fingerprint))
    os.replace(tmp, LABEL_CACHE)
    log(f"标签向量预计算完成 {time.time()-t0:.1f}s，已缓存")
    return vecs


def load_nsfw():
    from opennsfw_onnx import NSFWClassifier
    threshold = float(os.environ.get("SLINK_AUTOTAG_NSFW_THRESHOLD") or 0.5)
    # jpeg_reencode=False 跳过参考实现的 JPEG 往返，分数偏差 <1e-2，明显更快。
    clf = NSFWClassifier(providers=["CPUExecutionProvider"],
                         threshold=threshold, jpeg_reencode=False)
    clf.warmup()
    return clf


# ---------------------------------------------------------------- 能力实现

class BadRequest(Exception):
    pass


class NotReady(Exception):
    pass


def _require_ready():
    if MODEL is None or NSFW is None or LABEL_VECS is None:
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
            url, headers={"User-Agent": "slink-auto-tag/0.1"})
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


def _top_k(body):
    try:
        return max(1, min(50, int(body.get("top_k") or 8)))
    except (TypeError, ValueError):
        return 8


def _min_score(body):
    try:
        v = body.get("min_score")
        if v is None:
            v = os.environ.get("SLINK_AUTOTAG_MIN_SCORE") or 0.20
        return float(v)
    except (TypeError, ValueError):
        return 0.20


def _tag_images(images, top_k, min_score):
    """批量打标+NSFW，返回与 images 等长的结果列表。"""
    import numpy as np
    vecs = MODEL.encode_images(images)          # [N,512] 已归一化
    sims = vecs @ LABEL_VECS.T                  # [N,len(LABELS)] 余弦
    # CLIP logit scale≈100 等价的 softmax 置信度
    logits = sims * 100.0
    logits = logits - logits.max(axis=1, keepdims=True)
    probs = np.exp(logits)
    probs = probs / probs.sum(axis=1, keepdims=True)
    nsfw_preds = NSFW.classify_batch(
        [img.convert("RGB") for img in images])
    results = []
    for i in range(len(images)):
        order = sims[i].argsort()[::-1][:top_k]
        tags = [{
            "name": LABELS[j],
            "score": round(float(sims[i][j]), 6),
            "probability": round(float(probs[i][j]), 6),
        } for j in order if sims[i][j] >= min_score]
        pred = nsfw_preds[i]
        results.append({
            "tags": tags,
            "nsfw_score": round(float(pred.nsfw), 6),
            "is_nsfw": bool(pred.is_nsfw),
        })
    return results


def cap_tag(body):
    _require_ready()
    img = _load_image(body)
    result = _tag_images([img], _top_k(body), _min_score(body))[0]
    if body.get("image_id") is not None:
        result = {"image_id": int(body["image_id"]), **result}
    return result


def cap_tag_batch(body):
    _require_ready()
    items = body.get("items")
    if not isinstance(items, list):
        raise BadRequest("items 必须是数组")
    top_k, min_score = _top_k(body), _min_score(body)
    failed, pending = [], []  # pending: (image_id, PIL)
    for item in items:
        try:
            if item.get("image_id") is None:
                raise BadRequest("缺少 image_id")
            pending.append((int(item["image_id"]), _load_image(item)))
        except Exception as e:
            log("tag_batch item failed:", e)
            failed.append(item.get("image_id"))
    results = []
    chunk = 8
    for i in range(0, len(pending), chunk):
        part = pending[i:i + chunk]
        try:
            tagged = _tag_images([p[1] for p in part], top_k, min_score)
            results.extend({"image_id": p[0], **r}
                           for p, r in zip(part, tagged))
        except Exception as e:
            log("tag_batch chunk failed, 逐张重试:", e)
            for image_id, img in part:
                try:
                    r = _tag_images([img], top_k, min_score)[0]
                    results.append({"image_id": image_id, **r})
                except Exception:
                    failed.append(image_id)
    return {"results": results, "failed": failed}


def cap_delete(body):
    # 无状态插件：不存打标结果（核心落库），删除是幂等空操作。
    ids = body.get("image_ids")
    if not isinstance(ids, list):
        raise BadRequest("image_ids 必须是数组")
    return {"ok": True, "deleted": 0}


CAPABILITIES = {
    "/tag": cap_tag,
    "/tag_batch": cap_tag_batch,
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
            # 始终 200：下载/安装期间核心启动健康检查要能通过，状态看 body。
            self._send(200, {
                "status": "ok" if phase == "ok" else phase,
                "model_ready": MODEL is not None and NSFW is not None
                               and LABEL_VECS is not None,
                "labels": len(LABELS),
                "detail": detail,
                "progress": progress,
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
            phase, detail, progress, _ = STATE.snapshot()
            self._send(503, {"error": str(e), "status": phase,
                             "detail": detail, "progress": progress})
        except BadRequest as e:
            self._send(400, {"error": str(e)})
        except Exception as e:  # noqa: BLE001 - 插件边界，错误回给核心即可
            log("capability error:", self.path, repr(e))
            self._send(500, {"error": str(e)})


def bootstrap():
    global MODEL, NSFW, LABEL_VECS
    try:
        os.makedirs(DATA_DIR, exist_ok=True)
        ensure_deps()
        model_path, vocab_path = ensure_model_files()
        STATE.set("loading", "加载模型…")
        MODEL = ClipModel(model_path, vocab_path)
        LABEL_VECS = load_label_vecs(MODEL, model_path)
        STATE.set("loading", "加载 NSFW 模型…")
        NSFW = load_nsfw()
        # 预热一次，顺便验证整条管线能跑
        from PIL import Image
        t0 = time.time()
        _tag_images([Image.new("RGB", (224, 224), (128, 128, 128))], 1, 0.0)
        log(f"warmup done in {time.time()-t0:.2f}s")
        STATE.set("ok", f"就绪，{len(LABELS)} 个标签")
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
