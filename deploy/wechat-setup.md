# 微信登录（公众号网页授权）部署指南

域名 `https://144ignr91843.vicp.fun`（花生壳 https）开通后，即可启用微信登录：
玩家在**微信内**打开大厅，点「微信登录」→ 授权后自动注册/登录，昵称与头像来自微信。

## 前置条件（缺一不可）

1. **已认证的服务号**（或测试号）。
   - 获取昵称头像需要 `snsapi_userinfo` 授权范围，**未认证订阅号没有网页授权权限**。
   - 测试号（mp.weixin.qq.com → 开发者工具 → 接口测试号）可先跑通全流程。
2. **公众号后台配置网页授权域名**：
   - 公众号 → 设置与开发 → 公众号设置 → 功能设置 → 网页授权域名 → 填 `144ignr91843.vicp.fun`
   - 下载 `MP_verify_xxx.txt` 放到服务器 `data/www/` 目录（大厅会直接服务该文件），
     然后点"验证"。花生壳隧道需保持在线。
3. **拿到 AppID / AppSecret**（公众号 → 设置与开发 → 基本配置 → 开发者ID/密码）。

## 配置

方式一：环境变量（推荐，密钥不落盘）

```bash
cd ~/work/upside-down-lobby
mkdir -p data/www
# 把公众号下载的校验文件放进来：
# cp ~/Downloads/MP_verify_xxxxx.txt data/www/

DATABASE_DRIVER=sqlite DATABASE_DSN=./data/lobby.db \
SECURITY_JWT_SECRET='<换成强随机串>' \
SECURITY_SUPER_ADMIN_EMAIL='<你的邮箱>' SECURITY_SUPER_ADMIN_PASSWORD='<强密码>' \
SERVER_PUBLIC_URL=https://144ignr91843.vicp.fun \
WECHAT_ENABLED=true \
WECHAT_APP_ID=wx你的appid \
WECHAT_APP_SECRET=你的secret \
./release/lobby-server
```

方式二：config.yaml

```yaml
server:
  public_url: https://144ignr91843.vicp.fun
wechat:
  enabled: true
  app_id: wx你的appid
  app_secret: 你的secret
  scope: snsapi_userinfo   # snsapi_base 拿不到昵称头像，配置校验会拒绝
# redirect_uri 可省略，默认 <public_url>/api/auth/wechat/callback
```

## 流程说明

- **未登录访客**点「微信登录」→ 微信授权 → 按 openid 自动注册/登录 → 前端收到 JWT。
- **已登录用户**（含游客升级）在「我的」页点「绑定微信」→ 授权后微信昵称/头像挂到当前账号。
- 授权结果通过 URL fragment（`#token=…`）回传，不进服务器日志；state 一次性、5 分钟有效。
- 绑定冲突（微信已挂在别的账号）会明确报错，需要先在原账号解绑。

## 常见问题

| 现象 | 原因 |
|---|---|
| `redirect_uri 域名与配置不一致` | 公众号后台网页授权域名没填/没通过校验，或不是 https |
| `invalid appid` | AppID 填错，或用的是小程序 AppID 而非公众号 AppID |
| 授权页提示「该公众号暂时无法提供服务」 | 服务号未认证；未认证订阅号无网页授权权限 |
| 点击登录无反应 | 未启用 wechat.enabled（接口返回 503，前端按钮会提示错误） |

## 本地开发

本地 8080 是 http，微信会拒绝回调——本地保持 `WECHAT_ENABLED=false` 即可，
登录/注册/游客流程与微信无关。想本地调试微信流程，可用花生壳域名直接指向本机端口测试。
