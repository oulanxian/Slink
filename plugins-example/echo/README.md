# Echo 示例插件

Slink 插件契约的最小参考实现。真实 AI 插件（向量搜索/人脸/OCR 等）照此结构做：
一个独立可执行文件 + `manifest.json`，模型文件随包分发，核心按需下载安装。

## 契约要点

- 插件包 = zip 或目录，根部含 `manifest.json` 与 `entry` 指向的可执行文件。
- 核心启动插件时注入环境变量：
  - `SLINK_PLUGIN_PORT`：插件监听端口（只绑 `127.0.0.1`，不直接对外）
  - `SLINK_PLUGIN_ID` / `SLINK_PLUGIN_DIR` / `SLINK_PLUGIN_DATA_DIR`：身份与私有数据目录
  - `SLINK_CORE_URL`：核心回调地址
- 健康检查：`GET <health_path>`（默认 `/health`）返回 2xx，核心 2s 超时探测。
- 能力调用：`POST /<capability>`，JSON 请求/响应；错误返回非 2xx + `{"error":"..."}`。
- stdout/stderr 由核心落盘到插件目录 `logs/plugin.log`。
- 插件崩溃核心不自动拉起（防 crash loop），状态标 `unhealthy`，管理员看日志后手动重启。

## 构建

```bash
cd plugins-example/echo
go build -o echo .        # Windows: go build -o echo.exe .，并把 manifest entry 改为 echo.exe
```

构建产物不入库（`.gitignore` 已忽略本目录的 `echo`/`echo.exe`——如未忽略请勿提交）。

## 安装与验证

```bash
# 本地目录安装（管理员 token）
curl -X POST http://127.0.0.1:8080/api/admin/plugins/echo/install \
  -H "Authorization: Bearer <ADMIN_JWT>" -H 'Content-Type: application/json' \
  -d '{"local_path":"/absolute/path/to/plugins-example/echo"}'

curl -X POST http://127.0.0.1:8080/api/admin/plugins/echo/start \
  -H "Authorization: Bearer <ADMIN_JWT>"

# 能力转发（任意登录用户）
curl -X POST http://127.0.0.1:8080/api/plugins/echo/echo \
  -H "Authorization: Bearer <JWT>" -H 'Content-Type: application/json' \
  -d '{"hello":"world"}'
# => {"core":"http://127.0.0.1:8080","dataDir":"...","echo":{"hello":"world"},"plugin":"echo"}

curl -X POST http://127.0.0.1:8080/api/admin/plugins/echo/stop -H "Authorization: Bearer <ADMIN_JWT>"
curl -X POST http://127.0.0.1:8080/api/admin/plugins/echo/uninstall -H "Authorization: Bearer <ADMIN_JWT>"
```

也可以把 `echo` + `manifest.json` 打成 zip，放到任意 http(s) 地址后用
`{"source_url":"https://example.com/echo.zip"}` 安装。
