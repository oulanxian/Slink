#!/bin/sh
# Slink 插件入口：核心 exec 本文件并注入 SLINK_PLUGIN_PORT 等环境变量。
# 依赖（onnxruntime/numpy/pillow）与模型由 plugin.py 首次启动时自动准备，
# 进度见 GET /health；这里只负责找到 python3 并 exec，保证进程信号直达。
set -e
DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
PYTHON=${SLINK_FACE_PYTHON:-python3}
if ! command -v "$PYTHON" >/dev/null 2>&1; then
  echo "face-cluster-insightface: 未找到 python3，请先安装 Python 3.10+" >&2
  exit 1
fi
exec "$PYTHON" "$DIR/plugin.py"
