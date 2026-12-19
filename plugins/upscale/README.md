# 超分插件（upscale）

Slink AI 插件：老照片/小图 AI 超分辨率放大 2x/4x。核心保持小体积，
本插件按需安装、独立进程运行，不用可卸载。

## 模型选型

**Real-ESRGAN `realesr-general-x4v3`**（xinntao 官方权重，SRVGGNetCompact
1.2M 参数，BSD-3-Clause），使用 ONNX 转换
`skillsafe-ai/realesr-general-x4v3` 的 `model.onnx`（fp32，约 4.9MB，
动态 H/W，opset 17；下载后校验模型卡公布的 SHA-256）。

| 候选 | 体积 | 许可 | 取舍 |
|---|---|---|---|
| **realesr-general-x4v3（选）** | ONNX 4.9MB | BSD-3-Clause | 轻量通用版，CPU 秒级，照片/插画/截图都适用，不过度锐化 |
| RealESRGAN_x4plus | ONNX 64MB | BSD-3-Clause | RRDBNet 16.7M 参数，细节更强但 CPU 慢一个量级，小服务器扛不住 |
| SwinIR | 更大 | Apache-2.0 | Transformer，CPU 推理更慢 |
| OpenCV dnn_superres（EDSR/FSRCNN） | 小 | Apache-2.0 | 传统超分，对真实退化（压缩/模糊/噪点）修复弱 |

注：官方推理默认 denoise strength 0.5（与 wdn 版权重混合），本插件用
纯 x4v3 权重，效果接近、少一份权重文件。

scale=2 与官方 `--outscale` 一致：模型先出 4x 再 Lanczos 缩到 2x，
耗时与 4x 相同，细节优于直接插值放大。

## 安装

在 Slink 管理后台「插件」页安装，或调用管理员接口：

```bash
# 方式一：本地目录（开发/离线）
POST /api/admin/plugins/upscale/install
{"local_path": "/path/to/plugins/upscale"}

# 方式二：打包 zip 后用 URL
./build_package.sh   # 产出 upscale.zip（不含模型/依赖，约几十 KB）
POST /api/admin/plugins/upscale/install
{"source_url": "https://example.com/upscale.zip"}
```

然后在插件页点「启动」。**首次启动**会自动：

1. 安装 Python 依赖（onnxruntime + numpy + pillow）到插件数据目录 `pylibs/`
   （约 168MB，不污染系统 Python；需能访问 PyPI，可用 `PIP_INDEX_URL` 换国内镜像）；
2. 下载模型（约 4.9MB）到数据目录 `model/`（断点续传 + SHA-256 校验）。

进度在插件页/健康检查可见（`GET /health` 的 `status`/`detail`/`progress`）：
`installing → downloading → loading → ok`。就绪前能力接口返回 503。
之后每次启动直接加载本地模型，秒级就绪。

### 国内网络 / 离线

- Hugging Face 镜像：给核心进程设置 `HF_ENDPOINT=https://hf-mirror.com`。
- PyPI 镜像：`PIP_INDEX_URL=https://pypi.tuna.tsinghua.edu.cn/simple`。
- 完全离线：预先把 `model.onnx` 放到插件数据目录 `model/` 下，
  或设置 `SLINK_UPSCALE_MODEL_PATH=/path/to/model.onnx`（可换 x4plus 等
  同契约模型，自备模型不校验哈希）；依赖预装到系统 Python
  （`pip install -r requirements.txt`）即可跳过自动安装。
- 自定义下载地址：`SLINK_UPSCALE_MODEL_URL`（此时不校验哈希）。

## 能力接口（核心转发 `POST /api/plugins/upscale/<capability>`）

| 能力 | 请求 | 响应 |
|---|---|---|
| `upscale` | `{image_base64, scale: 2\|4, format?: "jpeg"\|"png"}` | `{image_base64, mime_type, width, height, scale}` |

- `image_base64` 支持 data URL 前缀；透明图（RGBA）自动输出 PNG 并保留
  透明通道（alpha 用 Lanczos 同步放大），其余默认 JPEG quality 92，
  可用 `format:"png"` 强制无损。
- **输入限制**：单边 ≤2048px、总像素 ≤约 4.2MP、文件 ≤32MB、至少 8x8；
  超限返回 400 并说明原因。超分面向小图/老照片，大图放大收益低且 CPU
  耗时按像素线性增长。
- 大图分块推理（tile 256 + pad 16 拼接），内存有界；推理串行执行，
  并发请求排队。

## 实测（4 线程 CPU，共享算力环境，耗时有波动）

| 输入 | 倍数 | 输出 | 耗时 |
|---|---|---|---|
| 256x256 | 4x | 1024x1024 | 约 1–3 秒 |
| 256x256 | 2x | 512x512 | 约 2–3 秒（同 4x 计算量） |
| 300x200 | 4x | 1200x800 | 约 2 秒（跨分块拼接无缝） |
| 1024x1024 | 4x | 4096x4096 | 约 44 秒 |

体积：模型 4.7MB + pylibs 168MB ≈ 173MB 数据目录；运行 RSS 空闲约
180MB，1024x1024 放大峰值约 580MB。manifest 声明 size 180MB /
memory 1024MB（按上限输入留余量）。

## 环境变量

| 变量 | 说明 |
|---|---|
| `SLINK_PLUGIN_PORT` | 核心注入，监听端口（只绑 127.0.0.1） |
| `SLINK_PLUGIN_DATA_DIR` | 核心注入，数据目录（模型/依赖） |
| `SLINK_UPSCALE_PYTHON` | 指定 python3 路径（run.sh 用） |
| `SLINK_UPSCALE_THREADS` | 推理线程数（默认 min(4, CPU 数)） |
| `SLINK_UPSCALE_MODEL_PATH` / `SLINK_UPSCALE_MODEL_URL` | 离线模型/自定义下载地址 |
| `HF_ENDPOINT` / `PIP_INDEX_URL` | 国内镜像 |
