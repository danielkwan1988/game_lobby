# DOCKER — Docker 部署指南

镜像为**纯运行时**：Linux 二进制在宿主机交叉编译后拷入，容器构建过程零网络
下载，在受限网络里也能稳定复现。

The image is runtime-only: the Linux binary is cross-compiled on the host and
copied in. Nothing is downloaded during `docker build`, so it reproduces
reliably on restricted networks.

## 构建与运行 / Build & run

```bash
make docker-build          # = build-linux + docker build
docker run -d --name lobby \
  -p 8080:8080 \
  -e DATABASE_DRIVER=sqlite \
  -e DATABASE_DSN=/app/data/lobby.db \
  -e SECURITY_JWT_SECRET=change-me \
  -v lobby-data:/app/data \
  upside-down-lobby:0.1.0
curl http://127.0.0.1:8080/health
```

SQLite 模式数据全部落在 `lobby-data` 卷里，升级镜像不丢数据。

## 生产配置 / Production stack

完整栈（app + MySQL 8 + Redis + Nginx）：

```bash
cd deploy
docker compose up -d
```

`deploy/docker-compose.yml` 概要：

- `app`：本镜像，环境变量注入 MySQL DSN 与 JWT 密钥
- `mysql`：utf8mb4，数据卷持久化，healthcheck 就绪后 app 才启动
- `redis`：可选，AOF 持久化
- `nginx`：80/443 → app:8080，WebSocket `/ws/` 已配置 upgrade

首次启动顺序由 `depends_on.condition: service_healthy` 保证，不会出现
"app 先于数据库启动而崩溃" 的经典问题。

## 反向代理 / Reverse proxy

### Nginx（含花生壳场景）

```nginx
server {
    listen 80;
    server_name 你的域名.vicp.fun;

    location / {
        proxy_pass http://app:8080;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_read_timeout 86400s;
    }
}
```

关键点：`proxy_read_timeout` 必须拉长，否则对局中 WebSocket 每 60 秒被掐断；
`Upgrade/Connection` 头缺失会让 `/ws/relay` 握手失败。

### Traefik

```yaml
http:
  routers:
    lobby:
      rule: Host(`你的域名.vicp.fun`)
      service: lobby
      entryPoints: [web, websecure]
  services:
    lobby:
      loadBalancer:
        servers: [{ url: "http://app:8080" }]
```

Traefik 对 WebSocket 无需特殊配置（自动升级），但要把 `entryPoints` 的
`respondingTimeouts.readTimeout` 设为 0 或足够大。

## https 与微信 / HTTPS and WeChat

- 微信内浏览器与微信 OAuth 回调强制 https。花生壳升级 https 后：
  1. `server.public_url` 改为 `https://域名`
  2. `wechat.enabled: true` 并填入 AppID/Secret
  3. 重启服务，微信登录与微信内游玩即生效
- 证书：花生壳自带映射证书，或用 certbot 为 nginx 出 Let's Encrypt。

## 环境变量速查 / Environment variables

| 变量 | 说明 |
|---|---|
| `SERVER_PORT` | 监听端口（默认 8080） |
| `SERVER_PUBLIC_URL` | 对外 URL（推导微信回调与 CORS） |
| `DATABASE_DRIVER` | `mysql` / `sqlite` |
| `DATABASE_DSN` | 连接串；**不要带 `mysql:` 前缀**（会被校验拒绝） |
| `REDIS_ADDR` / `REDIS_DISABLED` | Redis 地址 / 停用 |
| `SECURITY_JWT_SECRET` | 必设，否则重启后所有登录失效 |
| `SECURITY_SUPER_ADMIN_EMAIL/PASSWORD` | 首次启动创建超管 |
| `ROOM_IDLE_TIMEOUT_HOURS` | 房间空闲销毁时间（默认 24） |
| `WECHAT_ENABLED` / `WECHAT_APP_ID` / `WECHAT_APP_SECRET` | 微信登录 |

完整清单见 `internal/config/config.go` 的 `applyEnv`。

## Windows 10 / 发布环境

**Win10 上不需要 Docker。** 直接使用 `scripts\build-windows.bat` 产出的单文件
exe（见 `deploy/windows/RELEASE.md`）。Docker Desktop 在 Win10 依赖 WSL2，
仅建议开发机使用。
