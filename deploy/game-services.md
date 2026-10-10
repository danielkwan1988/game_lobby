# 独立游戏服务部署与迁移

大厅版本 `0.4.0-services.1`。原生规则已从大厅移至各游戏的 `service/`，大厅没有游戏 ID 白名单或三款游戏构造分支。运行注册以数据库 `game_runtimes` 为准。

## 架构

- 大厅：身份、房间、WebSocket、动作串行与去重、原子持久化、个人视图转发、可信战绩。
- 游戏服务：规则、机器人、时间推进、随机状态、撤回历史、逐玩家视图和结果。
- 协议 `lobby-game/1`：`GET /v1/info` + `POST /v1/evaluate`，服务访问密钥只在后台使用。
- 服务根据输入的完整 JSON 快照计算下一状态，大厅保存不透明快照；服务进程重启后不依赖进程内的旧房间对象。
- 各游戏版本的运行配置固定。运行包 SHA256、服务 gameId、协议版本及 engineVersion 在部署时核对。运行文件不通过游戏静态资源接口提供下载。

## 打包三款游戏

各工程根目录：

```powershell
npm ci
python scripts\pack-lobby.py
```

默认包含 Windows amd64、Linux amd64、macOS amd64/arm64 四个平台的 Go 服务。游戏的 `service/vendor` 已固定 SDK 依赖，构建不需要相邻大厅源码。

Docker 镜像包：

```powershell
python scripts\pack-lobby.py --runtime docker --out lobby-docker-package.zip
```

需要运行中的 Docker（Linux containers）。生成的 zip 包含 `runtime/image.tar`，不是把游戏数据或宿主机镜像目录直接打包。游戏源目录的 manifest 只维护基本元数据，打包脚本注入真实运行文件摘要。

同一版本的 executable 与 Docker zip 是两种可选部署产物，选一种导入。已锁定的版本不能通过上传另一种同版本包切换运行方式；需要切换时发布新版本。

当前迁移版本：反转大陆 `0.8.0`、熵战 `0.6.0`、芝士之夜 `1.3.0`，服务快照版本保持兼容的 `go-1`。

## 上传与上架

开发者上传 zip 不会启动程序。超级管理员上架时自动部署并检查服务；也可在游戏版本的「运行服务」中预部署检查，或登记外部服务的 URL、访问密钥。新游戏只要实现协议并提供运行清单，无需修改或重新构建大厅。

可执行文件运行在大厅所在操作系统，必须提供该平台版本，并遵守 `GAME_SERVICE_HOST`、`GAME_SERVICE_PORT`、`GAME_SERVICE_TOKEN` 启动约定。只打开图形窗口的桌面 exe 不是符合接口的游戏服务。

服务进程输出保存在 `storage.local_path/runtime-logs/`。服务异常时，动作不会落库或退回房主结算；后续请求可重新启动服务，继续使用已保存的快照。

## Docker 内运行大厅

可执行文件游戏包默认可直接运行；在 Linux amd64 大厅镜像中选择包内 Linux amd64 程序。

如果要让容器内大厅部署游戏 Docker 镜像，需要开启游戏 Docker 管理：

```powershell
.\scripts\start-docker-windows.ps1 -EnableGameDocker
```

该模式挂载 Docker socket，并让大厅与游戏容器加入专用网络；游戏容器本身不挂载 Docker socket。发布运行包等同于允许其代码执行，应仅由有权限的超级管理员部署已审核包。

后续重建沿用 `-EnableGameDocker` 和原数据／配置参数。Linux 主机 socket 组不是 0 时，用 `-DockerSocketGroup` 指定实际组号。宿主机直接运行大厅 exe 时，Docker 包使用该账户可调用的 Docker CLI 与守护进程。

## 从原内置引擎版本升级

1. 停止旧大厅，备份整个数据目录和数据库。
2. 同步完整新源码，构建新大厅及三个独立游戏包。
3. 用新版本的导入器逐个导入上面的新游戏版本，不使用 `-force`。
4. 启动新大厅。已有原生快照会关联到同 gameId、兼容 engineVersion 的独立服务，仍保留原房间前端版本和席位。
5. 检查 `/health`、游戏服务就绪状态，重连旧房间并新建房间测试。

如果某款旧对局尚无兼容服务配置，大厅启动会明确报告需要先导入该游戏服务，不会静默丢弃状态。升级后若需回退到旧的内置引擎大厅，应恢复升级前备份，不应直接让旧程序读取新的 RPC 快照格式。

## 验收工具

- `go test ./...`：大厅通用协议、持久化、运行文件哈希及服务生命周期。
- 在各 `service/` 目录运行 `go test ./...`：本游戏规则与恢复测试；反转大陆及熵战保留原 JS 规则转换样例对照。
- `node scripts/smoke-independent-runtime.mjs --docker`：在隔离数据库中新增 counter-demo，分别上传可执行文件和镜像包，完成开局、操作、重启恢复与战绩；验证大厅二进制在整个过程没有变化。
- 添加 `--container`：大厅本身也运行在 Linux amd64 容器内，验证包内程序与独立游戏容器；再添加 `--powershell` 会调用 `start-docker-windows.ps1 -EnableGameDocker` 启动大厅。
- `node scripts/smoke-native.mjs`：实际大厅三款游戏、动画、撤回与私密视图。
- `node scripts/smoke-service-migration.mjs prepare <fixture.json>`：升级前在旧大厅准备三款真实快照；完成备份、导入和升级后用 `verify <fixture.json>` 检查恢复、去重并清理测试房间。夹具包含测试身份令牌，应保存在私有临时目录。

本地已完成三款旧快照迁移、独立服务联机与两种容器运行模式验收；发布构建包含单连接 SQLite 恢复死锁及 Docker DNS 容器名长度修复。Windows／iPad 实机与真 MySQL 本轮未验证。

开发者页面 `/guide` 只描述游戏作者需要的接口、包规范、上架流程和 Q&A；大厅运维参数留在本文件及 Docker／Windows 部署文档。
