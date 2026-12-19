#!/bin/bash
# 单文件构建：构建前端 -> 嵌入 -> 编译一个可执行文件，直接运行。
set -e
cd "$(dirname "$0")"
if [ -d SlinkWeb/node_modules ] || command -v pnpm >/dev/null; then
  (cd SlinkWeb && (pnpm install --frozen-lockfile 2>/dev/null || npm install) && (pnpm build || npm run build))
fi
rm -rf web/dist && mkdir -p web/dist && cp -r SlinkWeb/dist/. web/dist/
mkdir -p dist-release
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist-release/slink-linux-amd64 .
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist-release/slink-windows-amd64.exe .
echo "构建完成: dist-release/slink-linux-amd64 / slink-windows-amd64.exe"
echo "直接运行即可，首次启动自动生成密钥与数据目录，默认 http://localhost:8080"
