# Slink 多阶段构建：前端在容器内构建，全新 clone 一条命令即可起：
#   cp .env.example .env   # 改掉里面的占位密钥
#   docker compose up -d --build
# 宿主机不需要 Node / pnpm / Go。

# ---------- 阶段 1：构建前端 ----------
FROM node:22-alpine3.22 AS frontend

WORKDIR /web

# 先只拷依赖清单，利用层缓存；pnpm 版本与 SlinkWeb/package.json 的
# packageManager 字段锁定一致（pnpm@10.13.1）
COPY SlinkWeb/package.json SlinkWeb/pnpm-lock.yaml ./
RUN corepack enable \
    && corepack prepare pnpm@10.13.1 --activate \
    && pnpm install --frozen-lockfile

COPY SlinkWeb/ ./
RUN pnpm build \
    && test -f dist/index.html

# ---------- 阶段 2：构建后端 ----------
FROM golang:1.25-alpine3.22 AS backend

RUN apk add --no-cache git ca-certificates tzdata \
    && update-ca-certificates

WORKDIR /src

# SQLite 使用 github.com/glebarez/sqlite（纯 Go / modernc），CGO_ENABLED=0 静态编译
ENV CGO_ENABLED=0 \
    GOOS=linux \
    GOTOOLCHAIN=local

COPY go.mod go.sum ./
RUN go mod download

# .dockerignore 已排除 config/ static/ data.db SlinkWeb/dist node_modules 等，
# 这里拷进来的是纯源码
COPY . .

RUN go build -ldflags="-s -w" -trimpath -o /slink .

# ---------- 阶段 3：运行 ----------
FROM alpine:3.22

# ca-certificates 用于 HTTPS 请求；wget 为 BusyBox 自带（健康检查用）
# 创建非 root 用户（uid/gid 1000，宿主机挂载目录需对该 uid 可写，见 compose 注释）
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -g 1000 slink \
    && adduser -D -h /app -s /sbin/nologin -G slink -u 1000 slink \
    && rm -rf /var/cache/apk/*

WORKDIR /app

RUN mkdir -p /app/config /app/data /app/static /app/SlinkWeb/dist \
    && chown -R slink:slink /app

COPY --from=backend /slink /app/slink
COPY --from=frontend /web/dist /app/SlinkWeb/dist

USER slink
EXPOSE 8080
ENV GIN_MODE=release \
    SLINK_ADDR=:8080 \
    DB_TYPE=sqlite \
    DB_NAME=/app/data/data.db

# 后端提供真 /health 端点；BusyBox wget 只支持 -q / -O / -T 等参数，
# 不要用 GNU wget 的 --no-verbose / --tries / --spider
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:8080/health || exit 1

CMD ["/app/slink"]
