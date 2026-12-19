# Slink 插件：自动标签（auto-tag）

图片自动打标 + NSFW 敏感检测。核心插件页点安装即可，首次启动自动
下载模型与 Python 依赖（进度见插件健康状态），不用不占空间。

## 能力

| 能力 | 接口 | 说明 |
|---|---|---|
| `tag` | `POST /tag` | 单图打标：`{image_id, user_id?, image_base64\|image_url, top_k?=8, min_score?=0.20}` → `{image_id, tags:[{name, score, probability}], nsfw_score, is_nsfw}` |
| `tag_batch` | `POST /tag_batch` | 批量：`{items:[{image_id, user_id?, image_base64\|image_url}], top_k?}` → `{results:[{image_id, tags, nsfw_score, is_nsfw}], failed:[image_id...]}` |
| `delete` | `POST /delete` | `{image_ids:[...]}` → `{ok, deleted:0}`（无状态，见下） |
| 健康 | `GET /health` | `{status, model_ready, labels, detail, progress}`，下载/安装期间也返回 200 |

- `score` 是图片与标签文本的余弦相似度（约 0.1–0.5），
  `probability` 是 temperature=0.01 的 softmax 置信度，适合展示百分比。
- `nsfw_score` 为敏感概率 0–1，`is_nsfw` 按阈值判定（默认 0.5）。

**无状态设计**：插件不保存打标结果，核心负责落库。插件卸载/重装
不丢已有标签；`delete` 是幂等空操作，仅为契约完整保留。

## 选型

| 部分 | 模型 | 体积 | 许可证 |
|---|---|---|---|
| 打标 | Chinese-CLIP ViT-B/16（OFA-Sys，约 2 亿中文图文对）Xenova int8 量化 ONNX，157 个预设中文标签零样本分类 | 模型约 191MB | MIT |
| NSFW | Yahoo open_nsfw ResNet-50，经 `opennsfw-onnx` 包分发 ONNX 权重 | 约 22.5MB（随 wheel） | 权重 BSD-2-Clause，包 Apache-2.0 |

对比过的 NSFW 方案：Falconsai/nsfw_image_detection（ViT-Base，
Apache-2.0，fp32 约 343MB、int8 ONNX 约 87MB）更重且需第三方转换包；
opennsfw2 原版依赖 Keras/TensorFlow。open_nsfw 是经典基线、体积最小、
许可证干净，故选它。注意它是 2016 年的模型，对新型内容的召回有限，
适合做「自动隐藏/标记待复核」，不适合当唯一审核依据。

打标与 semantic-search 插件同模型但独立下载、互不依赖（插件按需
安装的取舍：只装一个时不多占，两个都装会各存一份模型）。

标签集在 `plugin.py` 的 `LABELS`（场景/自然/动物/人物活动/食物/
城市建筑/交通/物品/文档截图/艺术节日共 157 个），改完重启即可，
标签向量缓存会按标签集哈希自动失效重算（约 10 秒）。

## 体积与资源（实测，x86_64 4 线程 CPU）

- 数据目录合计约 **375MB**：CLIP 模型 183MB + Python 依赖约 191MB
  （含 NSFW 权重）+ 标签向量缓存 0.3MB。manifest 声明 size_mb=400。
- 运行内存 RSS 约 **496MB**，manifest 声明 memory_mb=640。
- 单图打标约 0.47 秒，批量约 0.33 秒/张（含 NSFW 检测）。
- 重启命中标签缓存，数秒就绪。

## 安装

核心插件管理页安装（目录条目 `auto-tag`），或手动：

```sh
./build_package.sh            # 产出 auto-tag.zip（约 33KB，不含模型/依赖）
# 在核心插件页用 local_path 指向 zip 或本目录安装
```

要求：Python 3.10+（Linux/macOS；Windows 核心需 WSL 等 shell 环境
跑 `run.sh`）。HEIC 需核心传 JPEG/缩略图再打标。

## 环境变量

| 变量 | 说明 |
|---|---|
| `SLINK_PLUGIN_PORT` | 核心注入，监听端口（只绑 127.0.0.1） |
| `SLINK_PLUGIN_DATA_DIR` | 核心注入，模型/依赖/缓存目录 |
| `HF_ENDPOINT` | Hugging Face 镜像（国内加速，如 `https://hf-mirror.com`） |
| `PIP_INDEX_URL` | pip 镜像（国内加速） |
| `SLINK_AUTOTAG_MODEL_PATH` | 离线预置的 CLIP ONNX 文件路径 |
| `SLINK_AUTOTAG_MODEL_URL` / `SLINK_AUTOTAG_VOCAB_URL` | 自定义模型/词表下载地址 |
| `SLINK_AUTOTAG_NSFW_THRESHOLD` | NSFW 判定阈值，默认 0.5 |
| `SLINK_AUTOTAG_MIN_SCORE` | 标签最低余弦分，默认 0.20 |
| `SLINK_AUTOTAG_THREADS` | ONNX 线程数，默认 min(4, CPU 核数) |
| `SLINK_AUTOTAG_PYTHON` | 指定 python3 路径 |
