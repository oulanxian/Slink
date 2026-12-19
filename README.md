# Slink

自托管个人图床:Go(Gin)+ Vue 3,单二进制部署,支持多存储后端、多数据库与多级缓存。

## 功能特性

- **图片上传**:拖拽/粘贴/多文件/URL 拉取,失败可重试;页内最大化预览
- **MD5 去重**:相同内容只落盘一次,数据库记录共享同一文件与 URL
- **原样存储**:不转码不压缩,落盘文件与原图格式、MD5 完全一致
- **多存储后端**:本地、S3、MinIO、OSS、COS、七牛、又拍云、WebDAV、FTP、SFTP
- **多数据库**:SQLite(零依赖默认)/ MySQL / PostgreSQL / SQL Server
- **多级缓存**:内存 / 文件 / Redis;用户与配置读取走 L1(进程内)+ L2(Redis) 两级缓存
- **多用户与权限**:注册开关、管理员后台、按用户分配存储策略与上传策略组(限流/命名规则/大小限制)、存储容量配额
- **图片分享**:密码、有效期、最大查看次数
- **备份恢复**:全量导出/导入(config + 数据库 + 本地图片);大库请优先用外部备份方案(见下文)

## 快速开始

### Docker(SQLite 单容器,推荐)

前端在镜像内多阶段构建,宿主机不需要 Node/pnpm/Go,全新 clone 两条命令:

```bash
cp .env.example .env   # 改掉 SLINK_JWT_SECRET 占位值(长随机串:openssl rand -base64 48)
docker compose up -d --build
```

容器只绑 `127.0.0.1:8080`,数据落在 `./docker-data/{config,data,static}`
(容器以 uid/gid 1000 运行,目录不可写时
`mkdir -p docker-data/{config,data,static} && sudo chown -R 1000:1000 docker-data`)。
公网访问走 nginx 反代,示例见 `deploy/nginx.conf.example`。

**初始化向导填写要点**(首次打开页面时):

- 数据库选 `sqlite`,路径填 **`/app/data/data.db`**(持久化卷内的绝对路径;
  不要用默认的相对路径 `data.db`,重建容器会丢库并被锁死);
- 缓存选内存(memory),单实例不需要 Redis;
- 完成后在后台把**默认存储策略 URL 改为 `https://你的域名/static`**
  (默认是 `http://127.0.0.1:8080/static`,不改复制出去的链接全是本机地址);
- 确认注册开关关闭(个人自用)、按需开启防盗链并填域名白名单。

> 警告:初始化向导完成前不要把端口直接暴露公网,否则任何人扫到端口
> 都能抢先初始化成为管理员。compose 默认只绑回环就是为此。

### Docker Compose(PostgreSQL + Redis 全量)

个人图床单实例用上面的 SQLite 版就够了(资源占用更低、维护更简单);
已有 PG/Redis 运维习惯或多实例场景再用全量版:

```bash
cp .env.example .env   # 改掉 SLINK_JWT_SECRET / POSTGRES_PASSWORD 占位值
docker compose -f docker-compose.postgres.yml up -d --build
```

初始化向导中数据库选 `postgres`(主机 `postgres`,端口 5432,用户/密码/库名见 `.env`),
缓存选 `redis`(主机 `redis`,端口 6379)。其余注意点同上。

### 裸机 systemd(单二进制 + SQLite)

1核1G 小鸡也够跑(常驻约 40–70MB)。在开发机/CI 构建,别在小鸡上编:

```bash
cd SlinkWeb && pnpm install && pnpm build && cd ..
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o slink .
```

把 `slink` 二进制与 `SlinkWeb/dist` 放到服务器 `/opt/slink/`,
按 `deploy/slink.service` 头部注释安装 systemd unit 与环境文件
(`deploy/slink.env.example`),nginx 反代见 `deploy/nginx.conf.example`。
注意后端按相对路径找 `config/`、`static/`、`SlinkWeb/dist`,
`WorkingDirectory` 必须指向部署目录;向导里 SQLite 路径填
`/opt/slink/data/data.db` 这类持久化绝对路径。

### 本地开发运行

```bash
cd SlinkWeb && pnpm install && pnpm build && cd ..
go build -o slink .
SLINK_JWT_SECRET=<长随机串> ./slink   # 监听 :8080,首次打开进入初始化向导
```

### 环境变量

| 变量 | 说明 | 默认 |
|---|---|---|
| `SLINK_ADDR` | 监听地址(生产建议 `127.0.0.1:8080` + nginx 反代) | `:8080` |
| `SLINK_JWT_SECRET` | JWT 签名密钥,**必填长随机串,未设或太短拒绝启动** | 无 |
| `DB_TYPE` / `DB_HOST` / `DB_PORT` / `DB_USER` / `DB_PASSWORD` / `DB_NAME` | 数据库(无 `config/database.json` 时生效,向导完成后以配置文件为准) | sqlite |
| `CACHE_TYPE` / `REDIS_HOST` / `REDIS_PORT` / `REDIS_PASSWORD` / `REDIS_DB` | 缓存(无 `config/cache.json` 时生效) | memory |

## 从 lsky-pro 迁移

仓库自带零依赖导入工具 `tools/lsky-import/`(Python 3 标准库):
读 lsky 的 SQLite 文件或 mysqldump 的 `.sql`,把图片按原相对路径拷进
Slink 的 `static/` 并写入数据库记录;nginx 加一条
`location /i/ { alias <static目录>/; }` 兼容层,旧外链
`https://域名/i/2024/01/01/xxx.jpg` 原样存活,新图走 `/static/...`。
先 `--dry-run` 对账(条数/总大小/缺失清单)再正式导入,
完整步骤与切换清单见 `tools/lsky-import/README.md`。

## 备份建议

内置全量导出/导入适合小库搬家;数据几百 MB 以上请用外部方案,
不要把内置 zip 当唯一备份:

- SQLite:定时 `sqlite3 data.db ".backup backup.db"`(或停服拷贝),
  不要在服务运行时直接拷 WAL 模式的库文件;
- 图片与配置:`static/` + `config/` 用 rsync/restic 同步到另一台机器;
- `config/` 里含数据库等明文凭据,备份按密钥等级保管;
- 定期实际恢复演练一次,没验过的备份等于没有。

## 性能测试

### 实测环境(作者本机 Mac 实测,非服务器实测)

Apple Silicon(M 系列)/ 16GB,应用裸机运行;PostgreSQL 18 与 Redis 8 运行于 Docker Desktop(存在虚拟化网络往返,每次 DB 查询约 +1ms——**这是上传链路的主要限制,Linux 同宿部署会显著更快**,见下方估算)。以下数字为作者 Mac 上的实测结果,服务器上请以自测为准。

| 场景 | 并发 | QPS | p50 | p95 | p99 | 应用内存峰值 |
|---|---|---|---|---|---|---|
| 图片访问 | 50 | 12,721 | 1.9ms | 11.2ms | 75.0ms | 41MB |
| 图片访问 | 200 | **18,302** | 2.9ms | 15.5ms | 316ms | 48MB |
| 上传(64KB) | 10 | **519** | 15.6ms | 34.3ms | 44.0ms | 48MB |
| 上传(1MB) | 10 | 168 | 54.0ms | 111ms | 119ms | 94MB |
| 图片列表 API | 20 | 1,018 | 11.7ms | 55.2ms | 79.2ms | 95MB |

资源占用:应用常驻 ~40MB;PostgreSQL ~75MB;Redis ~36MB。

### Linux 服务器估算

以下为作者 Mac 实测结合"消除 macOS Docker 虚拟化网络往返(每次 DB/Redis 查询省约 0.8~1ms)"推算的**估算值,非实测**,仅供容量参考;实际受 CPU 单核性能、磁盘 IOPS、虚拟化方式影响:

| 规格 | 图片访问 QPS | 上传 QPS(64KB) | 图片列表 QPS | 说明 |
|---|---|---|---|---|
| 2C4G VPS | 8,000 ~ 12,000 | 700 ~ 1,000 | 800 ~ 1,200 | 可流畅跑全栈(App+PG+Redis) |
| 4C8G | 15,000 ~ 20,000 | 1,200 ~ 2,000 | 1,500 ~ 2,500 | 推荐生产规格 |
| 8C16G | 25,000 ~ 35,000 | 2,000 ~ 3,500 | 2,500 ~ 4,000 | 上传瓶颈转向 PG 提交 fsync |

个人图床单人使用远用不到上述量级:SQLite + 内存缓存 + 本地存储
在 1核1G 上即可与其它服务共存。内存基线估算:App ~60MB +
PostgreSQL ~200MB + Redis ~50MB,**2GB 内存即可起步**,4GB 宽裕。

### 复现压测

```bash
# 上传(每个请求内容唯一,避免去重干扰;-token 为登录 JWT)
go run ./tools/loadtest -mode upload -url http://127.0.0.1:8080/api/image/upload -token <JWT> -n 300 -c 10 -size 64

# 图片访问
go run ./tools/loadtest -mode get -url http://127.0.0.1:8080/static/<图片路径> -n 10000 -c 200

# 图片列表(鉴权 + DB)
go run ./tools/loadtest -mode get -url "http://127.0.0.1:8080/api/image/list?page=1&limit=20" -token <JWT> -n 1000 -c 20
```

输出 QPS 与 p50/p95/p99/max 延迟;服务端 CPU/内存可在压测期间用 `ps -o %cpu=,rss= -p <PID>` 采样。

## 目录结构

```
├── main.go / router.go    # 入口与路由
├── api/                   # HTTP 接口(上传/用户/管理/分享/备份)
├── middleware/            # JWT/Bearer 鉴权、管理员校验、防盗链、用户缓存
├── model/                 # GORM 模型与各数据库初始化
├── storage/               # 存储后端(local/s3/oss/cos/qiniu/upyun/webdav/ftp/sftp/minio)
├── cache/                 # 内存/文件/Redis 缓存
├── utils/                 # 文件保存、链接生成等
├── tools/loadtest/        # 压测工具
├── tools/lsky-import/     # lsky-pro 迁移导入工具
├── deploy/                # nginx 反代 / systemd unit 示例
└── SlinkWeb/              # Vue 3 + Vite 前端(构建产物 dist 由后端直接托管)
```

## 安全说明

- `SLINK_JWT_SECRET` 必设长随机串(`openssl rand -base64 48`),
  未设或太短后端拒绝启动;不要把 `.env` 提交进仓库;
- 管理员账号由初始化向导创建,系统不会生成任何默认/后门账号;
  初始化完成前不要把服务端口暴露公网,完成后初始化接口自动关闭,
  也可在 nginx 层再封一层 `/api/init/`(见 deploy 示例);
- 管理接口由管理员中间件强制校验,普通注册用户无法访问;
  个人自用请保持注册开关关闭;
- 服务只绑本机回环、经 nginx 反代 HTTPS 对外,是推荐的公网形态;
- `config/` 目录含数据库等明文凭据,注意文件权限与备份保管。
