# Runtime-only image: the Linux binary is cross-compiled on the build host
# (make build-linux), so the container build needs no Go/npm toolchain and no
# module downloads. This keeps the image buildable on networks where the Go
# module proxy is unreachable from inside Docker.
#
#   make build-linux
#   docker build -t upside-down-lobby:0.1.0 .
#
FROM alpine:3.20

RUN apk --no-cache add ca-certificates tzdata docker-cli \
    && adduser -D -u 10001 lobby

WORKDIR /app
COPY release/lobby-server-linux-amd64 ./lobby-server
COPY config/config.yaml ./config/config.yaml

RUN mkdir -p /app/data/storage && chown -R lobby:lobby /app
USER lobby

EXPOSE 8080
VOLUME ["/app/data"]
HEALTHCHECK --interval=30s --timeout=5s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/health || exit 1

ENTRYPOINT ["./lobby-server"]
CMD ["-config", "config/config.yaml"]
