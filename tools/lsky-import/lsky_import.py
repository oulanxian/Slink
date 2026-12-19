#!/usr/bin/env python3
"""把 lsky-pro（兰空图床）的图片与记录导入 Slink。

零依赖：只用 Python 3 标准库。

数据源（二选一，自动识别）：
  * lsky 的 SQLite 数据库文件（如 database.sqlite）
  * mysqldump 导出的 .sql 文件（解析其中的 INSERT INTO `images` ...）

做的事：
  1. 读 lsky `images` 表（pathname / origin_name / size / mimetype /
     extension / md5 / sha1 / width / height / created_at 等，缺的现算）；
  2. 把图片文件按原相对路径拷进 Slink 的 static/ 目录
     （于是 nginx 加一条 `location /i/ { alias <static>/; }`，
      旧外链 https://域名/i/2024/01/01/xxx.jpg 原样存活）；
  3. 往 Slink 的 SQLite `images` 表 INSERT 记录
     （path 存相对路径不带 static/ 前缀，image_key=md5）；
  4. 同 md5 去重：首条为原始记录，后续同 md5 记录 ref_image_id 指向首条，
     文件只在各自 pathname 不同时才各拷一份（保旧链接不断）。

用法见同目录 README.md。先跑 --dry-run 对账，再正式导入。
导入前请停掉 Slink 服务（或至少确保没人上传），并备份 Slink 的数据库文件。
"""

import argparse
import hashlib
import json
import mimetypes
import os
import re
import shutil
import sqlite3
import struct
import sys
from pathlib import Path

# ---------------------------------------------------------------- 工具函数


def human_size(n):
    for unit in ("B", "KB", "MB", "GB"):
        if n < 1024 or unit == "GB":
            return f"{n:.1f}{unit}" if unit != "B" else f"{n}B"
        n /= 1024


def hash_file(path):
    md5, sha1, size = hashlib.md5(), hashlib.sha1(), 0
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            md5.update(chunk)
            sha1.update(chunk)
            size += len(chunk)
    return md5.hexdigest(), sha1.hexdigest(), size


def image_size(path):
    """用标准库解析常见图片宽高（PNG/JPEG/GIF/BMP/WebP），失败返回 (0, 0)。"""
    try:
        with open(path, "rb") as f:
            head = f.read(64 * 1024)
    except OSError:
        return 0, 0
    try:
        if head[:8] == b"\x89PNG\r\n\x1a\n" and head[12:16] == b"IHDR":
            return struct.unpack(">II", head[16:24])
        if head[:6] in (b"GIF87a", b"GIF89a"):
            return struct.unpack("<HH", head[6:10])
        if head[:2] == b"BM" and len(head) >= 26:
            w, h = struct.unpack("<ii", head[18:26])
            return abs(w), abs(h)
        if head[:4] == b"RIFF" and head[8:12] == b"WEBP":
            if head[12:16] == b"VP8X" and len(head) >= 30:
                w = int.from_bytes(head[24:27], "little") + 1
                h = int.from_bytes(head[27:30], "little") + 1
                return w, h
            if head[12:16] == b"VP8 " and len(head) >= 30:
                w = struct.unpack("<H", head[26:28])[0] & 0x3FFF
                h = struct.unpack("<H", head[28:30])[0] & 0x3FFF
                return w, h
            if head[12:16] == b"VP8L" and len(head) >= 25:
                bits = int.from_bytes(head[21:25], "little")
                return (bits & 0x3FFF) + 1, ((bits >> 14) & 0x3FFF) + 1
        if head[:2] == b"\xff\xd8":  # JPEG：扫 SOF 标记
            i = 2
            while i + 9 < len(head):
                if head[i] != 0xFF:
                    i += 1
                    continue
                marker = head[i + 1]
                if marker in (0xC0, 0xC1, 0xC2):
                    h, w = struct.unpack(">HH", head[i + 5 : i + 9])
                    return w, h
                if marker in (0xD8, 0x01) or 0xD0 <= marker <= 0xD7:
                    i += 2
                    continue
                seg_len = struct.unpack(">H", head[i + 2 : i + 4])[0]
                i += 2 + seg_len
    except (struct.error, IndexError):
        pass
    return 0, 0


def normalize_pathname(raw, strip_prefixes):
    """把 lsky pathname 规范成相对路径：去前导 /、去 i/ 等前缀、统一分隔符。"""
    p = str(raw or "").strip().replace("\\", "/").lstrip("/")
    for prefix in strip_prefixes:
        prefix = prefix.strip("/")
        if prefix and (p == prefix or p.startswith(prefix + "/")):
            p = p[len(prefix) :].lstrip("/")
    # 防路径穿越：丢弃 .. 段
    parts = [seg for seg in p.split("/") if seg not in ("", ".", "..")]
    return "/".join(parts)


# ------------------------------------------------------------ lsky 数据读取


def read_lsky_sqlite(db_path):
    conn = sqlite3.connect(f"file:{db_path}?mode=ro", uri=True)
    conn.row_factory = sqlite3.Row
    try:
        tables = {r[0] for r in conn.execute(
            "SELECT name FROM sqlite_master WHERE type='table'")}
        if "images" not in tables:
            sys.exit(f"错误：{db_path} 里没有 images 表（表：{sorted(tables)}），"
                     "确认这是 lsky 的数据库文件")
        rows = [dict(r) for r in conn.execute("SELECT * FROM images")]
    finally:
        conn.close()
    return rows


def _parse_mysql_values(text):
    """解析 mysqldump VALUES 后面的 (...) , (...) 列表，返回 list[list]。"""
    rows, i, n = [], 0, len(text)
    while i < n:
        if text[i] in " \t\r\n,":
            i += 1
            continue
        if text[i] == ";":
            break
        if text[i] != "(":
            i += 1
            continue
        i += 1
        row = []
        while i < n:
            while i < n and text[i] in " \t\r\n":
                i += 1
            if i >= n:
                break
            if text[i] == ")":
                i += 1
                break
            if text[i] == ",":
                i += 1
                continue
            if text[i] in "'\"":
                quote = text[i]
                i += 1
                buf = []
                while i < n:
                    c = text[i]
                    if c == "\\" and i + 1 < n:
                        esc = text[i + 1]
                        buf.append({"n": "\n", "r": "\r", "t": "\t",
                                    "0": "\0", "b": "\b", "Z": "\x1a"}.get(esc, esc))
                        i += 2
                    elif c == quote:
                        if i + 1 < n and text[i + 1] == quote:  # '' 转义
                            buf.append(quote)
                            i += 2
                        else:
                            i += 1
                            break
                    else:
                        buf.append(c)
                        i += 1
                row.append("".join(buf))
            else:
                start = i
                while i < n and text[i] not in ",)":
                    i += 1
                token = text[start:i].strip()
                if token.upper() == "NULL":
                    row.append(None)
                else:
                    try:
                        row.append(int(token))
                    except ValueError:
                        try:
                            row.append(float(token))
                        except ValueError:
                            row.append(token)
        rows.append(row)
    return rows


def read_lsky_mysql_dump(sql_path):
    text = Path(sql_path).read_text(encoding="utf-8", errors="replace")
    rows = []
    # INSERT INTO `images` (`id`, ...) VALUES (...),(...);
    pattern = re.compile(
        r"INSERT\s+INTO\s+`?images`?\s*\(([^)]*)\)\s*VALUES\s*(.*?);\s*(?:\n|$)",
        re.IGNORECASE | re.DOTALL)
    for m in pattern.finditer(text):
        columns = [c.strip().strip("`") for c in m.group(1).split(",")]
        for values in _parse_mysql_values(m.group(2)):
            rows.append(dict(zip(columns, values)))
    if not rows:
        sys.exit(f"错误：{sql_path} 里没解析到 INSERT INTO `images` 记录，"
                 "确认是 mysqldump 导出且包含 images 表数据"
                 "（导出时不要加 --no-data）")
    return rows


def read_lsky(db_path):
    head = Path(db_path).read_bytes()[:16]
    if head.startswith(b"SQLite format 3"):
        return read_lsky_sqlite(db_path), "sqlite"
    return read_lsky_mysql_dump(db_path), "mysql-dump"


# ---------------------------------------------------------------- 主流程


def main():
    ap = argparse.ArgumentParser(
        description="把 lsky-pro 的图片与记录导入 Slink（先 --dry-run 对账）")
    ap.add_argument("--lsky-db", required=True,
                    help="lsky 的 SQLite 文件，或 mysqldump 导出的 .sql 文件")
    ap.add_argument("--lsky-files", required=True,
                    help="lsky 图片文件根目录（pathname 相对它解析；"
                         "常见为 storage/app/uploads，工具也会自动试 i/、uploads/ 子目录）")
    ap.add_argument("--slink-db", required=True, help="Slink 的 SQLite 数据库文件")
    ap.add_argument("--slink-static", required=True, help="Slink 的 static/ 目录")
    ap.add_argument("--user-id", type=int, default=1, help="导入归属的用户 ID（默认 1，管理员）")
    ap.add_argument("--group-id", type=int, default=1, help="用户组 ID（默认 1）")
    ap.add_argument("--strategy-id", type=int, default=1,
                    help="存储策略 ID（默认 1，本地存储；确认后台策略列表里 1 是本地）")
    ap.add_argument("--strip-prefix", action="append", default=["i"],
                    help="pathname 需剥掉的前缀，可多次指定（默认剥 i）")
    ap.add_argument("--dry-run", action="store_true",
                    help="只对账报告，不拷文件、不写库")
    ap.add_argument("--report", help="把对账报告同时写成 JSON 到该路径")
    args = ap.parse_args()

    lsky_rows, source_kind = read_lsky(args.lsky_db)
    files_root = Path(args.lsky_files)
    static_root = Path(args.slink_static)
    if not files_root.is_dir():
        sys.exit(f"错误：--lsky-files 不是目录：{files_root}")

    # Slink 库：确认 images 表存在，取现有记录做去重/跳过判断
    slink = sqlite3.connect(args.slink_db)
    slink.row_factory = sqlite3.Row
    tables = {r[0] for r in slink.execute(
        "SELECT name FROM sqlite_master WHERE type='table'")}
    if "images" not in tables:
        sys.exit("错误：Slink 数据库里没有 images 表——先启动 Slink 完成初始化向导再导入")
    slink_columns = {r[1] for r in slink.execute("PRAGMA table_info(images)")}
    existing_paths = {r[0] for r in slink.execute("SELECT path FROM images")}
    existing_md5 = {}  # md5 -> 原始记录 id
    for r in slink.execute(
            "SELECT id, md5 FROM images WHERE ref_image_id IS NULL"):
        existing_md5.setdefault(r[1], r[0])

    report = {
        "source_kind": source_kind,
        "lsky_records": len(lsky_rows),
        "to_import": 0, "skipped_existing_path": 0, "dedup_refs": 0,
        "files_to_copy": 0, "total_bytes": 0,
        "missing_files": [], "bad_records": [],
    }
    planned = []       # 待 INSERT 的记录 dict
    copy_plan = []     # (源文件, 目标文件)
    seen_md5 = dict(existing_md5)   # md5 -> 原始记录 id（新记录用负数占位）
    placeholder = 0

    for row in lsky_rows:
        pathname = normalize_pathname(
            row.get("pathname") or row.get("path"), args.strip_prefix)
        if not pathname:
            report["bad_records"].append({"id": row.get("id"), "reason": "pathname 为空"})
            continue
        if pathname in existing_paths:
            report["skipped_existing_path"] += 1
            continue

        # 定位源文件
        src = None
        for candidate in (files_root / pathname,
                          files_root / "i" / pathname,
                          files_root / "uploads" / pathname):
            if candidate.is_file():
                src = candidate
                break
        if src is None:
            report["missing_files"].append(pathname)
            continue

        md5 = (row.get("md5") or "").strip().lower()
        sha1 = (row.get("sha1") or "").strip().lower()
        size = row.get("size") or 0
        if not md5 or not sha1 or not size:
            f_md5, f_sha1, f_size = hash_file(src)
            md5, sha1, size = md5 or f_md5, sha1 or f_sha1, size or f_size
        width, height = row.get("width") or 0, row.get("height") or 0
        if not width or not height:
            width, height = image_size(src)
        extension = (row.get("extension")
                     or Path(pathname).suffix.lstrip(".")).lower()
        mimetype = row.get("mimetype") or mimetypes.guess_type(pathname)[0] \
            or "application/octet-stream"
        name = row.get("name") or Path(pathname).name
        origin_name = row.get("origin_name") or name
        created_at = row.get("created_at") or None

        record = {
            "user_id": args.user_id,
            "group_id": args.group_id,
            "strategy_id": args.strategy_id,
            "image_key": md5,
            "path": pathname,
            "name": name,
            "origin_name": origin_name,
            "size": int(size),
            "mimetype": mimetype,
            "extension": extension,
            "md5": md5,
            "sha1": sha1,
            "width": int(width),
            "height": int(height),
            "permissions": 0,
            "is_unhealthy": 0,
            "upload_ip": row.get("upload_ip") or "127.0.0.1",
            "ref_image_id": None,
            "created_at": created_at,
            "updated_at": row.get("updated_at") or created_at,
        }
        if md5 in seen_md5:
            record["ref_image_id"] = seen_md5[md5]  # 可能是负数占位，插入时回填
            report["dedup_refs"] += 1
        else:
            placeholder -= 1
            record["_placeholder_id"] = placeholder
            seen_md5[md5] = placeholder

        planned.append(record)
        existing_paths.add(pathname)
        report["to_import"] += 1
        report["total_bytes"] += int(size)

        dst = static_root / pathname
        if not dst.exists():
            copy_plan.append((src, dst))
            report["files_to_copy"] += 1

    # ------------------------------------------------------------ 汇报
    print(f"数据源：{args.lsky_db}（{source_kind}），lsky 记录 {report['lsky_records']} 条")
    print(f"待导入记录：{report['to_import']} 条"
          f"（其中同 md5 去重引用 {report['dedup_refs']} 条）")
    print(f"已存在跳过：{report['skipped_existing_path']} 条")
    print(f"待拷文件：{report['files_to_copy']} 个，总大小 {human_size(report['total_bytes'])}")
    if report["missing_files"]:
        print(f"⚠ 缺失文件 {len(report['missing_files'])} 个（记录在、文件不在，已跳过）：")
        for p in report["missing_files"][:20]:
            print(f"    {p}")
        if len(report["missing_files"]) > 20:
            print(f"    ……另有 {len(report['missing_files']) - 20} 个，见 --report JSON")
    if report["bad_records"]:
        print(f"⚠ 坏记录 {len(report['bad_records'])} 条：{report['bad_records'][:5]}")

    if args.report:
        Path(args.report).write_text(
            json.dumps(report, ensure_ascii=False, indent=2), encoding="utf-8")
        print(f"对账报告已写入 {args.report}")

    if args.dry_run:
        print("\n[dry-run] 未拷文件、未写库。确认无误后去掉 --dry-run 正式导入。")
        slink.close()
        return

    # ------------------------------------------------------------ 执行
    static_root.mkdir(parents=True, exist_ok=True)
    for src, dst in copy_plan:
        dst.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(src, dst)
    print(f"已拷文件 {len(copy_plan)} 个到 {static_root}")

    insert_columns = [c for c in (
        "user_id", "group_id", "strategy_id", "image_key", "path", "name",
        "origin_name", "size", "mimetype", "extension", "md5", "sha1",
        "width", "height", "permissions", "is_unhealthy", "upload_ip",
        "ref_image_id", "created_at", "updated_at") if c in slink_columns]
    sql = (f"INSERT INTO images ({', '.join(insert_columns)}) "
           f"VALUES ({', '.join('?' for _ in insert_columns)})")

    placeholder_to_real = {}
    try:
        with slink:  # 单事务，失败整体回滚
            # 先插原始记录，再插引用记录（引用需要真实 id）
            ordered = sorted(planned, key=lambda r: r["ref_image_id"] is not None)
            for record in ordered:
                ref = record["ref_image_id"]
                if ref is not None and ref < 0:
                    record["ref_image_id"] = placeholder_to_real[ref]
                cur = slink.execute(sql, [record[c] for c in insert_columns])
                if "_placeholder_id" in record:
                    placeholder_to_real[record["_placeholder_id"]] = cur.lastrowid
    except sqlite3.Error as e:
        sys.exit(f"错误：写入 Slink 数据库失败（已回滚，文件已拷可重跑）：{e}")
    finally:
        slink.close()

    print(f"已导入记录 {len(planned)} 条。")
    print("下一步：nginx 加 /i/ 兼容层保旧链接（见同目录 README.md），"
          "并在 Slink 后台确认默认存储策略 URL 已改为 https://你的域名/static。")


if __name__ == "__main__":
    main()
