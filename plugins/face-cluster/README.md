# 人脸聚类插件（face-cluster）

Slink 的 AI 插件：人脸检测 + 特征向量 + 增量聚类分组，按人找照片。
核心保持小体积，本插件按需安装、独立进程运行，不用可卸载。

## 模型选型

**YuNet 检测 + SFace 特征**（OpenCV Zoo），ONNX CPU 推理，不依赖 torch/OpenCV：

| 模型 | 文件 | 体积 | 许可 |
|---|---|---|---|
| YuNet 检测 | `face_detection_yunet_2023mar.onnx` | 约 233KB | MIT |
| SFace 特征（128 维） | `face_recognition_sface_2021dec_int8.onnx` | 约 9.9MB | Apache-2.0 |

选它的原因（对比 InsightFace buffalo_l/s、RetinaFace+ArcFace）：

- **许可证干净可商用**：InsightFace 的 buffalo 系列权重为非商用研究许可，
  ArcFace 官方权重同理，故不用；YuNet（MIT）+ SFace（Apache-2.0）无此限制。
  注：训练语料本身的条款与权重分发许可不同，如需严格合规请自行评估。
- **体积小**：模型合计约 10MB（SFace int8 量化，LFW 精度 0.9932，
  fp32 为 0.9940）；YuNet 在 WIDER Face 上 AP 0.884/0.866/0.750。
- **CPU 可跑**：实测单图检测+特征约 0.35 秒（x86_64，4 线程）。

实现细节：YuNet 输入 BGR 原始像素、letterbox 640×640；五点相似变换对齐到
112×112 后喂 SFace，输入为 **RGB 原始像素值 0–255、不归一化**
（与 OpenCV FaceRecognizerSF 一致；归一化会让所有人脸向量挤在一起）。
图片加载时做 EXIF 方向转正，bbox 为转正后图的归一化坐标。

## 聚类

增量聚类：新脸与同用户已有 person 的中心向量算余弦相似度，
>= 阈值（默认 0.45，环境变量 `SLINK_FACE_CLUSTER_THRESHOLD` 可调）归入该
person 并更新中心，否则新建 person。OpenCV 官方 SFace 同人判定阈值为 0.363，
聚类用更高阈值避免把不同人误并——宁可多拆几个 person，用户可用 merge 合并，
并用 rename 命名。检测置信度阈值默认 0.6（`SLINK_FACE_SCORE_THRESHOLD`）。

## 安装

在 Slink 管理后台「插件」页安装，或调用管理员接口：

```bash
# 方式一：本地目录（开发/离线）
POST /api/admin/plugins/face-cluster/install
{"local_path": "/path/to/plugins/face-cluster"}

# 方式二：打包 zip 后用 URL
./build_package.sh   # 产出 face-cluster.zip（不含模型/依赖，约几十 KB）
POST /api/admin/plugins/face-cluster/install
{"source_url": "https://example.com/face-cluster.zip"}
```

然后在插件页点「启动」。**首次启动**会自动：

1. 安装 Python 依赖（onnxruntime + numpy + pillow）到插件数据目录 `pylibs/`
   （约 168MB，不污染系统 Python；需能访问 PyPI，可用 `PIP_INDEX_URL` 换国内镜像）；
2. 下载两个模型（合计约 10MB）到数据目录 `model/`（支持断点续传）。

进度在插件页/健康检查可见（`GET /health` 的 `status`/`detail`/`progress`）：
`installing → downloading → loading → ok`。就绪前能力接口返回 503。
之后每次启动直接加载本地模型，几秒就绪。

### 国内网络 / 离线

- PyPI 镜像：`PIP_INDEX_URL=https://pypi.tuna.tsinghua.edu.cn/simple`。
- 模型下载地址可覆盖：`SLINK_FACE_DET_URL` / `SLINK_FACE_REC_URL`
  （默认走 GitHub `media.githubusercontent.com` 的 OpenCV Zoo LFS 文件）。
- 完全离线：预先把两个 `.onnx` 放到插件数据目录 `model/` 下，
  或设置 `SLINK_FACE_MODEL_DIR=/path/to/models` 指向已有模型目录；
  依赖预装到系统 Python（`pip install -r requirements.txt`）即可跳过自动安装。

## 能力接口（核心转发 `POST /api/plugins/face-cluster/<capability>`）

| 能力 | 请求 | 响应 |
|---|---|---|
| `detect` | `{image_id, user_id, image_base64}` 或 `{image_id, user_id, image_url}` | `{faces:[{person_id, bbox:[x,y,w,h], score}]}` |
| `detect_batch` | `{items:[{image_id, user_id, image_base64\|image_url}]}` | `{ok, processed, failed:[image_id]}` |
| `persons` | `{user_id}` | `{persons:[{person_id, name, face_count, cover_image_id, cover_bbox}]}` |
| `person_images` | `{person_id, user_id, limit}` | `{image_ids:[...]}`（按检测置信度降序） |
| `rename` | `{person_id, name}` | `{ok}` |
| `merge` | `{from_person_id, to_person_id}` | `{ok}`（目标无名时继承来源名字） |
| `delete` | `{image_ids:[...]}` | `{ok, deleted}`（删脸记录并重算 person） |
| 健康检查 | `GET /health` | `{status, model_ready, indexed, persons, detail, progress}` |

说明：

- **bbox / cover_bbox 为归一化 `[x, y, w, h]`（0..1）**，以 EXIF 转正后的图为准，
  前端叠框与分辨率无关。
- **核心调用时应始终传 `user_id`**，聚类按用户隔离；不传或 0（管理员）则全部。
- 同一 `image_id` 重复 `detect` 会先删旧脸再重新聚类（幂等），
  已命名 person 不会因暂时无脸被删。
- `image_url` 可以是核心本机 static 直链（插件只经核心鉴权转发可达，故不拦内网）。
- 人脸数据存插件自己的 SQLite（数据目录 `faces.db`：faces/persons 两表），
  卸载插件时随数据目录保留/删除由核心插件管理器决定。

## 体积与资源（实测，x86_64 Linux）

- 插件包 zip：几十 KB（代码+manifest）
- 数据目录：模型约 9.7MB + Python 依赖约 168MB
- 运行内存 RSS：约 160MB
- 单图耗时：约 0.35 秒（检测+全部人脸特征，4 线程 CPU）
