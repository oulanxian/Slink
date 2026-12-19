# lsky-pro → Slink 迁移工具

把兰空图床（lsky-pro）的图片文件与数据库记录导入 Slink，旧外链不断。
Python 3 标准库实现，零依赖。

## 原理

- lsky 旧链接形如 `https://域名/i/2024/01/01/xxx.jpg`，文件在磁盘上是
  `storage/app/uploads/2024/01/01/xxx.jpg`（本地存储策略时）；
- 本工具把文件按原相对路径 `2024/01/01/xxx.jpg` 拷进 Slink 的 `static/`，
  并往 Slink 的 SQLite `images` 表写记录（`path` 存相对路径、不带 `static/` 前缀）；
- nginx 加一条 `location /i/ { alias <Slink的static目录>/; }`，
  旧链接 `/i/...` 与新链接 `/static/...` 指向同一份文件，两个入口都活。

## 准备

1. Slink 先装好并完成初始化向导（管理员账号、本地存储策略就绪），
   后台确认默认存储策略 URL 已改为 `https://你的域名/static`；
2. 拿到 lsky 的数据：
   - 数据库：SQLite 版直接拿 `database/database.sqlite`；
     MySQL 版导出：`mysqldump -u用户 -p 库名 images > lsky-images.sql`
     （不要加 `--no-data`）；
   - 图片文件目录：本地存储一般是 `storage/app/uploads`；
3. 导入前停掉 Slink 服务，并备份它的数据库文件。

## 用法

先对账（不写任何东西）：

```bash
python3 lsky_import.py \
  --lsky-db /path/to/database.sqlite \
  --lsky-files /path/to/lsky/storage/app/uploads \
  --slink-db /opt/slink/data/data.db \
  --slink-static /opt/slink/static \
  --dry-run --report report.json
```

输出待导入条数、待拷文件数与总大小、缺失文件清单。
缺失多半是 `--lsky-files` 根目录不对（工具会自动试 `i/`、`uploads/` 子目录）。

确认无误后正式导入（去掉 `--dry-run`）：

```bash
python3 lsky_import.py \
  --lsky-db /path/to/lsky-images.sql \
  --lsky-files /path/to/lsky/storage/app/uploads \
  --slink-db /opt/slink/data/data.db \
  --slink-static /opt/slink/static \
  --user-id 1 --group-id 1 --strategy-id 1
```

参数说明：

| 参数 | 说明 |
|---|---|
| `--lsky-db` | lsky 的 SQLite 文件或 mysqldump 的 `.sql`，自动识别 |
| `--lsky-files` | lsky 图片文件根目录，`pathname` 相对它解析 |
| `--slink-db` / `--slink-static` | Slink 的 SQLite 文件与 `static/` 目录 |
| `--user-id` / `--group-id` / `--strategy-id` | 导入记录的归属，默认均为 1（管理员/默认组/本地策略），按后台实际 ID 改 |
| `--strip-prefix` | `pathname` 需剥掉的前缀，可多次指定，默认剥 `i` |
| `--dry-run` | 只对账不执行 |
| `--report` | 对账报告写 JSON（含完整缺失清单） |

行为细节：

- md5/sha1/size/宽高在 lsky 记录缺失时现算（宽高支持 PNG/JPEG/GIF/BMP/WebP 头解析）；
- 同 md5 去重：首条为原始记录，后续记录 `ref_image_id` 指向首条；
  文件在各自 pathname 不同时各拷一份，保证每条旧链接都能打开；
- Slink 里已存在的 `path` 跳过，工具可重复跑（增量补导）；
- 写库单事务，失败整体回滚；文件先拷，失败重跑即可；
- `permissions` 一律写 0（公开），与 lsky 公开图行为一致。

## nginx 兼容层

在 Slink 的 nginx server 块里加（完整示例见仓库 `deploy/nginx.conf.example`）：

```nginx
# lsky 旧外链兼容：/i/2024/01/01/xxx.jpg -> static/2024/01/01/xxx.jpg
location /i/ {
    alias /opt/slink/static/;
    expires 7d;
    add_header Cache-Control "public, immutable";
    add_header X-Content-Type-Options nosniff;
}
# lsky 缩略图旧链（备份里有 thumbnails 目录时，把它拷到 static 同级再启用）
location /thumbnails/ {
    alias /opt/slink/thumbnails/;
    expires 7d;
    add_header X-Content-Type-Options nosniff;
}
```

## 切换清单

1. 旧站挑低峰设只读或停写，最后一次增量同步图片文件；
2. 跑导入工具，抽查：后台图片列表能看到、随机抽 20 条新旧 URL 都能打开、
   总数与 lsky 对账一致；
3. 本地 hosts 把域名绑到新机全量自测旧链接；
4. 提前调低 DNS TTL，切域名到新机；观察 nginx 404 日志几天补漏；
5. 旧机与备份只读保留一段时间确认无回滚需求再放行；
   同时给新机建异地备份（见主 README 备份一节），不要只靠内置 zip 备份。
