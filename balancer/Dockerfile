# Keep etcd 3.6.15 data/protocol compatibility, but rebuild with patched Go/dependencies.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS mesh-etcd-build
ARG TARGETARCH
WORKDIR /etcd
RUN go mod init sharx-etcd-runtime && \
    go get go.etcd.io/etcd/server/v3@v3.6.15 github.com/grpc-ecosystem/grpc-gateway/v2@v2.29.0 github.com/klauspost/compress@v1.20.2 golang.org/x/crypto@v0.60.0 golang.org/x/net@v0.64.0 golang.org/x/sys@v0.50.0 && \
    CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w" -o /out/etcd go.etcd.io/etcd/server/v3
FROM scratch AS mesh-etcd
COPY --from=mesh-etcd-build /out/etcd /out/etcd

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS mesh-wireguard
ARG TARGETARCH
WORKDIR /wg
RUN go mod init sharx-mesh-runtime && go get golang.zx2c4.com/wireguard@v0.0.0-20261024220952-b3bc704ef0ee golang.org/x/crypto@v0.60.0 golang.org/x/net@v0.64.0 golang.org/x/sys@v0.50.0 && \
    CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w" -o /out/wireguard-go golang.zx2c4.com/wireguard

# SharX balancer agent + HAProxy + nginx (stream). Build from the repo root:
#   docker build -f balancer/Dockerfile -t sharxbalancer .
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS builder
ARG TARGETOS=linux
ARG TARGETARCH
WORKDIR /build
COPY go.mod go.sum ./
# Let go build fetch only the module graph reachable from this target.
COPY config/ ./config/
COPY logger/ ./logger/
COPY mesh/ ./mesh/
COPY util/ ./util/
COPY node/auth/ ./node/auth/
COPY balancer/ ./balancer/
RUN --mount=type=cache,target=/root/.cache/go-build --mount=type=cache,target=/go/pkg/mod \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w" -o /out/sharx-balancer ./balancer

FROM alpine:3.22
RUN apk --no-cache upgrade && apk --no-cache add ca-certificates tzdata "busybox>=1.37.0-r21" "libcrypto3>=3.5.9-r2" "libssl3>=3.5.9-r2" haproxy nginx nginx-mod-stream iproute2-ss && \
    mkdir -p /app/data /var/run && rm -f /etc/nginx/http.d/default.conf
COPY --from=mesh-etcd /out/etcd /usr/local/bin/etcd
COPY --from=mesh-wireguard /out/wireguard-go /usr/local/bin/wireguard-go
RUN apk --no-cache add wireguard-tools iproute2 iptables procps

WORKDIR /app
COPY --from=builder /out/sharx-balancer /app/sharx-balancer
ENV SHARX_BALANCER_DATA=/app/data
EXPOSE 8080
ENTRYPOINT ["/app/sharx-balancer"]
