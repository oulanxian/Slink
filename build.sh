#!/bin/bash
# Linux/macOS 编译脚本
# SQLite 为纯 Go 实现（glebarez/sqlite），不需要 CGO / GCC。
# 注意：运行还需要前端构建产物 SlinkWeb/dist（见 README）；
# 只想部署的话直接用 Docker：docker compose up -d --build
set -e
cd "$(dirname "$0")"

echo "正在编译 Slink..."
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o slink .

echo ""
echo "编译成功！可执行文件: slink"
echo "运行前请确保已构建前端（cd SlinkWeb && pnpm install && pnpm build）"
echo "并设置 SLINK_JWT_SECRET 长随机串，然后运行: ./slink"
