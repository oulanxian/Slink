# OCR 文字识别插件

图片文字识别（中文优先）：截图、票据、文档照片识别出文字后可按内容搜索。

## 选型

**RapidOCR**（Apache-2.0）= PP-OCRv4 det/rec/cls 三个 ONNX 模型（合计约 16MB，
随 `rapidocr-onnxruntime` wheel 分发，不单独下载模型）。

| 候选 | 结论 |
| --- | --- |
| RapidOCR（PP-OCRv4 ONNX） | ✅ 中文质量接近 PaddleOCR 原版，模型小，Apache-2.0 |
| PaddleOCR 原版 | ❌ 依赖 PaddlePaddle 全家桶，体积/安装重 |
| EasyOCR | ❌ 依赖 PyTorch，数 GB 级 |
| Tesseract | ❌ 中文识别质量明显差一截 |

依赖说明：`rapidocr-onnxruntime` 元数据依赖完整版 `opencv-python`（带 GUI 库），
实际只需要 cv2 图像处理部分。插件分两步安装：先按 `requirements.txt` 装显式依赖
（用 `opencv-python-headless` 顶替），再 `--no-deps` 装 rapidocr 本体。
全部装到数据目录 `pylibs/`，不污染系统 Python。

## 安装

核心插件页安装（local_path 指向本目录或 `build_package.sh` 产出的 `ocr.zip`，
或 source_url 指向 zip）。首次启动自动装依赖，进度见 `GET /health`，
就绪前能力接口返回 503。需要能访问 PyPI；国内可设 `PIP_INDEX_URL` 镜像。
入口 `run.sh` 面向 Linux/macOS，Windows 核心需 WSL 等 shell。

## 接口

核心经 `POST /api/plugins/ocr/<capability>` 转发（登录鉴权在核心侧）。

| 能力 | 请求 | 响应 |
| --- | --- | --- |
| `ocr` | `{image_id, user_id?, image_base64\|image_url}` | `{ok, text, lines:[{text, score, box}]}` |
| `ocr_batch` | `{items:[...]}` | `{ok, done, failed:[image_id...]}` |
| `search_text` | `{query, user_id?, limit?}` | `{results:[{image_id, snippet, text}]}` |
| `delete` | `{image_ids:[...]}` | `{ok, deleted}` |
| `GET /health` | — | `{status, model_ready, indexed, detail}` |

识别结果存插件自己的 SQLite（数据目录 `ocr.db`）。`search_text` 空格分词 AND 匹配，
原文与去空白版双路 LIKE，容忍 OCR 在中文间插空格。
`user_id>0` 按用户隔离；不传或 0（管理员）全库检索，核心应始终传 user_id。

## 体积与资源

见 manifest.json 的 `size_mb` / `memory_mb`（按实测声明）。
