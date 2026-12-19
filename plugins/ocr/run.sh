#!/bin/sh
# Slink 插件入口：核心 exec 本文件并注入 SLINK_PLUGIN_PORT 等环境变量。
# 依赖（RapidOCR/onnxruntime/opencv-headless，含 PP-OCRv4 模型）由
# plugin.py 首次启动时自动装到数据目录，进度见 GET /health；
# 这里只负责找到 python3 并 exec，保证进程信号直达。
set -e
DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
PYTHON=${SLINK_OCR_PYTHON:-python3}
if ! command -v "$PYTHON" >/dev/null 2>&1; then
  echo "ocr: 未找到 python3，请先安装 Python 3.10+" >&2
  exit 1
fi
exec "$PYTHON" "$DIR/plugin.py"
