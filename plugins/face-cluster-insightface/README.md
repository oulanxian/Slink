# 人脸聚类插件 · InsightFace 版（face-cluster-insightface）

Slink 的可选 AI 插件：InsightFace buffalo_l 人脸检测 + ArcFace 特征 +
增量聚类分组，按人找照片。接口与默认版 `face-cluster` 完全一致，
核心可二选一无缝切换（不要两个同时启用喂同一批图，人脸库是各自独立的）。

## ⚠️ 许可警告（安装前必读）

**InsightFace buffalo_l 模型权重为非商业研究许可（non-commercial
research only），不是开源许可。**

- 本插件**代码**开源；Slink 核心与本插件**均不分发模型权重**，
  插件包里只有代码。
- 首次启动时，模型包由**你自己的机器**从 InsightFace 官方发布地址
  （GitHub deepinsight/insightface releases）直接下载。
- **下载/使用即表示你自行确认并接受该非商业许可，并自行承担合规责任。**
  个人非商业使用一般在其许可范围内；任何商业用途（收费服务、商业产品
  内置、为客户部署等）请不要用本插件，改用默认版
  [`face-cluster`](../face-cluster/)（YuNet+SFace，MIT/Apache-2.0，
  许可证干净可商用，模型仅约 10MB）。

## 模型

| 模型 | 文件 | 体积 | 说明 |
|---|---|---|---|
| SCRFD-10G 检测 | `det_10g.onnx` | 约 17MB | buffalo_l 检测器 |
| ArcFace ResNet50 特征 | `w600k_r50.onnx` | 约 166MB | 512 维，WebFace600K 训练 |

官方包 `buffalo_l.zip` 约 281MB（含另外三个本插件用不到的模型，
下载后只解出上面两个、删掉 zip，数据目录实际占用约 183MB + 依赖）。
推理手写 SCRFD 解码 + 五点相似变换对齐，只依赖
onnxruntime + numpy + pillow，不装 insightface 包本体。

与默认版对比：ArcFace 512 维特征区分度更高（同人/异人余弦间隔更大），
小脸、侧脸检测更稳；代价是模型大 18 倍、内存与耗时更高。
个人相册默认版通常够用，本版适合照片量大、人物多、想要更高聚类纯度的人。

## 聚类

增量聚类：新脸与同用户已有 person 中心向量余弦 >= 阈值（默认 0.45，
`SLINK_FACE_CLUSTER_THRESHOLD` 可调；ArcFace 同人通常 >0.5、异人 <0.3）
归入该 person 并更新中心，否则新建。宁可多拆、靠 merge 合并。
检测置信度阈值默认 0.5（`SLINK_FACE_SCORE_THRESHOLD`）。

## 安装

在 Slink 管理后台「插件」页安装，或调用管理员接口：

```bash
POST /api/admin/plugins/face-cluster-insightface/install
{"local_path": "/path/to/plugins/face-cluster-insightface"}

# 或打包 zip 后用 URL
./build_package.sh
POST /api/admin/plugins/face-cluster-insightface/install
{"source_url": "https://example.com/face-cluster-insightface.zip"}
```

然后点「启动」。**首次启动**自动：

1. 安装 Python 依赖到数据目录 `pylibs/`（约 168MB，需访问 PyPI，
   可用 `PIP_INDEX_URL` 换国内镜像）；
2. 从 InsightFace 官方下载 `buffalo_l.zip`（约 281MB，断点续传），
   只解出 det_10g + w600k_r50 后删除 zip。

进度见 `GET /health`（`installing → downloading → loading → ok`），
就绪前能力接口返回 503。之后启动直接加载本地模型。

### 国内网络 / 离线

- 模型包地址可覆盖：`SLINK_INSIGHTFACE_ZIP_URL=<镜像或自备包地址>`。
- 完全离线：预先把 `det_10g.onnx`、`w600k_r50.onnx` 放到插件数据
  目录 `model/`，或 `SLINK_FACE_MODEL_DIR=/path/to/models` 指向已有目录
  （例如你已用 InsightFace 下载过 buffalo_l，指向 `~/.insightface/models/buffalo_l`
  即可复用）；依赖预装到系统 Python 可跳过自动安装。

## 能力接口（核心转发 `POST /api/plugins/face-cluster-insightface/<capability>`）

与默认版完全一致：

| 能力 | 请求 | 响应 |
|---|---|---|
| `detect` | `{image_id, user_id, image_base64}` 或 `{..., image_url}` | `{faces:[{person_id, bbox:[x,y,w,h], score}]}` |
| `detect_batch` | `{items:[...]}` | `{ok, processed, failed:[image_id]}` |
| `persons` | `{user_id}` | `{persons:[{person_id, name, face_count, cover_image_id, cover_bbox}]}` |
| `person_images` | `{person_id, user_id, limit}` | `{image_ids:[...]}` |
| `rename` | `{person_id, name}` | `{ok}` |
| `merge` | `{from_person_id, to_person_id}` | `{ok}` |
| `delete` | `{image_ids:[...]}` | `{ok, deleted}` |
| 健康检查 | `GET /health` | `{status, model_ready, indexed, persons, detail, progress}` |

bbox 为 EXIF 转正后图的归一化 `[x, y, w, h]`；聚类按 `user_id` 隔离
（不传或 0 为管理员全部）；同一 `image_id` 重复 detect 幂等；
人脸数据存插件自己的 SQLite（数据目录 `faces.db`）。

## 体积与资源（实测，x86_64 Linux，4 线程）

- 插件包 zip：几十 KB（代码+manifest，不含权重）
- 首次下载：buffalo_l.zip 约 289MB（解出两模型 183MB 后删 zip）
  + Python 依赖约 168MB，数据目录合计约 350MB
- 运行内存 RSS：约 540MB（默认版约 156MB）
- 单图耗时：约 0.5–0.8 秒（默认版约 0.35 秒）
- 同图对比（4 人样本）：同人余弦 0.944 / 异人最高 0.026；
  默认版同人 0.922 / 异人最高 0.171——本版异人间隔明显更大，
  聚类更不容易误并。样本小，真实相册效果以实际为准。
