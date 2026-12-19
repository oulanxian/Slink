# Slink 插件：去水印（图片修复）

框选图片上的水印/污点/不需要的元素，用 inpainting 模型补全背景。

> **用途说明**：这是修复工具，请仅处理**自己拥有权利**的图片
> （例如自己照片上误加的日期戳、自己导出图上的标记）。
> 不要用它去除他人作品的版权水印。

## 选型

| 候选 | 体积 | 许可证 | 结论 |
|---|---|---|---|
| **MI-GAN pipeline ONNX**（选用） | **28MB** | MIT（含权重，Picsart AI Research） | 任意尺寸 uint8 输入，图内自带裁剪→512 填充→贴回，CPU 快 |
| LaMa fp32 ONNX（big-lama，lama-cleaner/IOPaint 同款） | 208MB | Apache-2.0 | 大面积修复更强，但体积 7 倍，水印小面积用不上 |
| OpenCV Telea / numpy 扩散 | 0（传统算法） | — | 作降级兜底：模型下不了也能修细笔画水印 |

模型：`migan_pipeline_v2.onnx`，MI-GAN 官方 ONNX 导出
（[andraniksargsyan/migan](https://huggingface.co/andraniksargsyan/migan)，
作者本人仓库），SHA-256
`6f1f3530a1a2324b19752018ce756088b07973cda8d7d890034ace5c8a48c40b`，
下载后自动校验。训练数据 Places2 条款为非商用研究；MIT 覆盖代码与
权重（LICENSE-WEIGHTS），商用前请自行评估训练数据条款。

实测（1024×768 合成场景图，右下角半透明文字水印，4 核 CPU）：
笔画掩码修复区域 MAE 32.6→4.8（MI-GAN）/ 3.3（Telea 兜底）；
矩形框选 MAE 32.6→13.8；单次修复约 1.5–5 秒（视裁剪大小与机器负载）；
运行 RSS 约 175MB 空闲、约 245MB 推理后。数据目录总占用约 360MB
（依赖 329MB + 模型 28MB），其中 OpenCV 占约 78MB，可不装。

## 安装

核心插件页安装（`local_path` 指向本目录或 `build_package.sh` 打出的
`dewatermark.zip`）。首次启动自动：

1. pip 安装依赖到数据目录 `pylibs/`（onnxruntime/numpy/pillow 必需；
   opencv-python-headless 可选，装不上自动改用 numpy 扩散兜底）；
2. 下载 MI-GAN 模型（约 28MB）到数据目录 `model/` 并校验 SHA-256。

进度看 `GET /health` 的 `status/detail/progress`。模型下载失败时插件
不死：`status=degraded`，修复自动降级传统方法，`/inpaint` 返回的
`method` 字段标明实际方法（`migan` / `opencv-telea` / `diffusion`）。

国内加速 / 离线：

- `HF_ENDPOINT=https://hf-mirror.com`（模型下载镜像）
- `PIP_INDEX_URL=...`（pip 镜像）
- `SLINK_DEWATERMARK_MODEL_PATH=/path/to/migan_pipeline_v2.onnx`（离线预置模型）
- `SLINK_DEWATERMARK_MODEL_URL=...`（自定义模型下载地址）
- `SLINK_DEWATERMARK_NO_CV2=1`（跳过 OpenCV，省约 78MB）
- `SLINK_DEWATERMARK_THREADS=4`（推理线程数）

需要系统有 Python 3.10+（`run.sh` 找 `python3`，
可用 `SLINK_DEWATERMARK_PYTHON` 指定）。

## 接口

核心经 `POST /api/plugins/dewatermark/<capability>` 转发，插件只监听
`127.0.0.1:SLINK_PLUGIN_PORT`。

### `POST /inpaint`

```json
{
  "image_base64": "...",
  "regions": [[614, 689, 380, 45]],
  "format": "png",
  "dilate": 2
}
```

- `mask_base64` 与 `regions` 二选一（可同时给，取并集）。
  mask 约定：**白色（>127）= 待修复区域**，尺寸不一致自动缩放；
  `mask_inverted: true` 可反转。笔画形 mask 效果明显好于矩形框。
- `regions`：`[[x, y, w, h], ...]` 原图像素坐标。
- `dilate`：掩码膨胀像素（默认 2，吃掉水印边缘残影）。
- `format`：`png`（默认，保留 alpha）或 `jpeg`。
- 返回 `{image_base64, mime_type, method, width, height, elapsed_ms}`。
  只替换掩码内像素（边缘 2px 羽化），区域外不动。

### `POST /detect_watermark`

```json
{ "image_base64": "..." }
```

返回 `{regions: [[x,y,w,h]...], confidence, candidates, note}`。
角落/底部边缘密度启发式检测，**不可靠**：繁忙背景会误报、淡水印会
漏报，置信度封顶 0.6。只作候选提示，用户确认或手动框选为主，
不要直接拿去自动修复。

### `GET /health`

`{status: ok|degraded|downloading|installing|loading|error, model_ready,
fallback_ready, fallback_method, detail, progress, error, ...}`，
下载/安装期间也返回 200。

## 已知限制

- 矩形框选大面积区域时模型生成纹理与原图有差异，可能留淡淡残影；
  笔画形 mask 效果好得多，前端涂抹式选区优先。
- 合成图验证通过，真实照片未实测；复杂背景（人脸、文字密集区）效果打折。
- 图片上限 32MB / 64MP；请求体上限 64MB（与核心转发一致）。
- HEIC 等格式需核心先转 JPEG/PNG 再传。
