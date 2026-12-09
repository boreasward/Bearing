# Go 版镜像：前端生产构建、全部服务二进制（不带测试构建标记）、一个小运行层。Python 版镜像见 deploy/legacy-python/。
FROM node:22-bookworm-slim AS frontend
WORKDIR /src/frontend
ARG http_proxy
ARG https_proxy
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci
COPY frontend ./
RUN npm run build

FROM golang:1.23-bookworm AS backend
WORKDIR /src/backend
ARG http_proxy
ARG https_proxy
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend ./
RUN mkdir -p /out && CGO_ENABLED=0 go build -trimpath -o /out/ ./cmd/...

# Pi 从宿主挂进来，它的 node 需要 glibc：运行层用 debian 而不是 alpine
FROM debian:bookworm-slim
ARG http_proxy
ARG https_proxy
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata && rm -rf /var/lib/apt/lists/*
# 服务以「有 backend/migrations/ 的目录」认定根目录，布局与仓库一致
WORKDIR /app
COPY --from=backend /out/ ./backend/bin/
COPY --from=frontend /src/frontend/dist ./frontend/dist
COPY backend/migrations ./backend/migrations
COPY config ./config
COPY agent/playbook.md agent/instructions.md ./agent/
COPY docs/knowledge ./docs/knowledge
RUN chmod -R a+rX /app

CMD ["/app/backend/bin/gateway"]
