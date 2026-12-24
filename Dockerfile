# Multi-stage build for running HomeLab OS off-box (e.g. Docker next to RouterOS).
FROM node:26-bookworm AS web-builder
WORKDIR /src
RUN npm install -g pnpm@12
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY . .
RUN pnpm build

FROM golang:1.26-bookworm AS go-builder
WORKDIR /src/agent
ENV GOTOOLCHAIN=auto
COPY agent/go.mod agent/go.sum ./
RUN go mod download
COPY agent/ ./
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/homelab-agent .

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates curl iputils-ping traceroute tzdata \
    && rm -rf /var/lib/apt/lists/*
ENV TZ=Asia/Shanghai \
    HOMELAB_DATA_DIR=/data \
    HOMELAB_STATIC_DIR=/app/dist
WORKDIR /app
COPY --from=go-builder /out/homelab-agent /app/homelab-agent
COPY --from=web-builder /src/dist /app/dist
EXPOSE 4180 8443
ENTRYPOINT ["/app/homelab-agent"]
CMD ["-listen", "127.0.0.1:4180", "-data", "/data", "-static", "/app/dist"]
