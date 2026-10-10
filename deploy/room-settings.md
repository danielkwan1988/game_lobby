# 房间人数与玩法设置

大厅 `0.4.2-services.1`，芝士之夜 `1.3.2`。

房主在房间的「修改人数与玩法」中修改人数上限、模式和各游戏的规则选项。准备阶段可修改；结算后保存设置会回到准备阶段，下一次开局使用新设置。进行中的对局维持开局时的规则。

人数不能小于已入座玩家数。缩小房间时，仍在房间的玩家保留身份；必要时重新排列席位并自动重连 WebSocket。普通玩家实时收到设置变更，刷新页面后设置仍保留。

接口 `PUT /api/rooms/{roomId}/settings` 接收 `mode`、`maxPlayers`、`config`，按房间固定游戏版本的 manifest 校验。`GET /api/rooms/{roomId}` 返回该版本的 `modes`。这也是任意新游戏的通用设置接入方式，大厅没有按游戏 ID 编写玩法分支。

游戏服务请求的 `options.maxPlayers` 表示房间人数上限，`capacity` 表示当前引擎人数；支持机器人补位的游戏可自行使用人数上限。芝士之夜 1.3.2 按所选人数补机器人（最低4、最高8），6人以上支持背锅鼠。旧版本房间仍使用旧游戏服务；新建房间使用当前上架版。

## 解耦边界

- 大厅提供身份、房间、通用设置校验、运行服务管理、通信、快照存储和战绩。
- 各游戏工程独立维护网页、规则、机器人、逐玩家视图和结算。
- 新游戏实现 `lobby-game/1`，在包内声明模式、配置 schema 和 executable／Docker runtime，上传后由管理员部署、上架；不修改或重编大厅。
- `sdk/game-service` 是通用协议辅助库；各游戏 vendor 固定依赖，部署不需要大厅源码。

## 验证

`go test ./...` 及房间／中继／会话竞态测试通过。新增测试覆盖房主权限、非法模式／人数、进行中拒绝修改、结算后下一局配置、缩减席位与 WebSocket 重连、芝士补机器人和背锅鼠。

`node scripts/smoke-room-settings.mjs` 对实际大厅测试三款游戏：房主修改、客人同步、刷新持久化及新游戏服务接收的真实配置。

`node scripts/smoke-independent-runtime.mjs --docker` 已用当前大厅二进制再次验证新增 counter-demo 的可执行文件和 Docker 包上架；整个期间大厅二进制 SHA256 不变。

升级前备份：`data-before-room-settings-20261009.tar.gz`。本轮 Windows 程序为交叉编译，未进行 Windows 实机测试。
