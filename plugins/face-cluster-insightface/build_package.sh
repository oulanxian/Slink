#!/bin/sh
# 打包插件为 face-cluster-insightface.zip（不含模型/依赖/数据，首次启动自动下载）。
# 产物可被核心插件管理器以 source_url 或 local_path（zip）安装。
set -e
DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
OUT=${1:-"$DIR/face-cluster-insightface.zip"}
python3 - "$DIR" "$OUT" <<'PYEOF'
import os, sys, zipfile

src, out = sys.argv[1], sys.argv[2]
files = ["manifest.json", "run.sh", "plugin.py", "requirements.txt", "README.md"]
with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
    for name in files:
        path = os.path.join(src, name)
        info = zipfile.ZipInfo(name)
        # run.sh 保留可执行位（核心安装时也会 chmod entry，双保险）
        info.external_attr = (0o755 if name == "run.sh" else 0o644) << 16
        with open(path, "rb") as f:
            z.writestr(info, f.read())
print(f"built {out} ({os.path.getsize(out)} bytes)")
PYEOF
