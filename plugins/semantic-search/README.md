# 向量语义搜索插件（semantic-search）

Slink 的第一个 AI 插件：中文语义搜图（搜「海边日落」直接出图）+ 以图搜图。
核心保持小体积，本插件按需安装、独立进程运行，不用可卸载。

## 模型选型

**Chinese-CLIP ViT-B/16**（OFA-Sys，约 2 亿中文图文对训练，MIT 许可），
使用 Xenova 导出的 **int8 量化 ONNX**（`Xenova/chinese-clip-vit-base-patch16`
的 `onnx/model_quantized.onnx`，约 191MB，512 维向量）。

选它的原因（对比过 jina-clip-v2 / SigLIP2 multilingual / MobileCLIP）：

| 模型 | 中文效果 | ONNX 体积 | 许可 | tokenizer |
|---|---|---|---|---|
| **Chinese-CLIP ViT-B/16（选）** | 中文原生训练，最好 | int8 约 191MB | MIT | BERT WordPiece，纯 Python 可实现 |
| jina-clip-v2 | 多语言好 | int8 约 877MB | CC BY-NC（非商用） | XLM-R SentencePiece |
| SigLIP2 base multilingual | 多语言，中文弱于上者 | int8 约 412MB（含 34MB tokenizer） | Apache-2.0 | Gemma BPE，实现重 |
| MobileCLIP | 英文为主 | 小 | Apple 研究许可 | 英文 BPE |

代价：双塔在同一个 ONNX 图里，算图片向量时附带跑一遍短文本塔（反之亦然），
CPU 上实测仍约 0.2 秒/张（4 线程），个人量级够用。

## 安装

在 Slink 管理后台「插件」页安装，或调用管理员接口：

```bash
# 方式一：本地目录（开发/离线）
POST /api/admin/plugins/semantic-search/install
{"local_path": "/path/to/plugins/semantic-search"}

# 方式二：打包 zip 后用 URL
./build_package.sh   # 产出 semantic-search.zip（不含模型/依赖，约几十 KB）
POST /api/admin/plugins/semantic-search/install
{"source_url": "https://example.com/semantic-search.zip"}
```

然后在插件页点「启动」。**首次启动**会自动：

1. 安装 Python 依赖（onnxruntime + numpy + pillow）到插件数据目录 `pylibs/`
   （约 168MB，不污染系统 Python；需能访问 PyPI，可用 `PIP_INDEX_URL` 换国内镜像）；
2. 下载模型（约 191MB）与词表到数据目录 `model/`（支持断点续传）。

进度在插件页/健康检查可见（`GET /health` 的 `status`/`detail`/`progress`）：
`installing → downloading → loading → ok`。就绪前能力接口返回 503。
之后每次启动直接加载本地模型，几秒就绪。

### 国内网络 / 离线

- Hugging Face 镜像：给核心进程设置环境变量 `HF_ENDPOINT=https://hf-mirror.com`
  （插件继承核心环境），模型与词表都走镜像。
- PyPI 镜像：`PIP_INDEX_URL=https://pypi.tuna.tsinghua.edu.cn/simple`。
- 完全离线：预先把 `model_quantized.onnx` 放到插件数据目录 `model/` 下，
  或设置 `SLINK_SEMANTIC_MODEL_PATH=/path/to/model_quantized.onnx`；
  依赖预装到系统 Python（`pip install -r requirements.txt`）即可跳过自动安装。
- 自定义下载地址：`SLINK_SEMANTIC_MODEL_URL` / `SLINK_SEMANTIC_VOCAB_URL`。

## 能力接口（核心转发 `POST /api/plugins/semantic-search/<capability>`）

| 能力 | 请求 | 响应 |
|---|---|---|
| `embed` | `{image_id, user_id, image_base64}` 或 `{image_id, user_id, image_url}` | `{ok, dim:512}` |
| `embed_batch` | `{items:[{image_id, user_id, image_base64\|image_url}]}` | `{ok, embedded, failed:[image_id]}` |
| `search` | `{query:"海边日落", user_id, limit:60}` | `{results:[{image_id, score}]}` |
| `similar` | `{image_id, user_id, limit:60}` | `{results:[{image_id, score}]}`（排除自身） |
| `delete` | `{image_ids:[...]}` | `{ok, deleted}` |
| 健康检查 | `GET /health` | `{status, model_ready, indexed, detail, progress}` |

说明：

- **核心调用时应始终传 `user_id`**，向量按用户隔离检索；不传则全库检索。
- `image_url` 可以是核心本机 static 直链（插件只经核心鉴权转发可达，故不拦内网）。
- 向量存插件自己的 SQLite（数据目录 `vectors.db`），卸载插件时随数据目录保留/删除
  由核心插件管理器决定；重装后已索引向量可继续用。
- 检索为全表余弦（numpy 矩阵化），个人量级（数万张）毫秒级。

## 体积与资源（实测，x86_64 Linux）

- 插件包 zip：几十 KB（代码+manifest）
- 首次启动后数据目录：模型约 183MB + Python 依赖约 168MB ≈ **351MB**
- 运行内存 RSS：约 **490MB**（manifest 声明 memory_mb=768 留余量）
- 速度（4 线程 CPU）：批量 embed 约 0.22 秒/张，单图约 0.35 秒，
  文本搜索约 0.1–0.4 秒。线程数可用 `SLINK_SEMANTIC_THREADS` 调整。

## 要求与限制

- Python 3.10+（`python3` 在 PATH 中，或用 `SLINK_SEMANTIC_PYTHON` 指定）。
- 入口是 `run.sh`，面向 Linux/macOS；Windows 核心下需 WSL 等 shell 环境。
- 架构 `any`：依赖 onnxruntime 官方 wheel（linux/windows/macos × amd64/arm64）。
- HEIC 等 Pillow 不支持的格式需核心传缩略图/JPEG 版本再 embed。
