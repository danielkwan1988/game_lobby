# 独立 Go 服务与联机权威边界

更新：2026-10-08，大厅 `0.4.0-services.1`。各游戏的联机规则位于自身工程的 `service/`，由包内 Go 可执行文件或 Docker 镜像运行。大厅通过统一 `lobby-game/1` 调用，不包含游戏 ID 白名单或三款规则实现。部署、SDK 打包及旧对局迁移见 `game-services.md`。

## 发布版本

| 游戏 | 大厅前端版本 | 服务端引擎版本 |
| --- | --- | --- |
| 反转大陆 | 0.8.0 | go-1 |
| 熵战 | 0.6.0 | go-1 |
| 芝士之夜 | 1.3.0 | go-1 |

游戏前端仍保留独立桌面／热座／局域网模式。大厅模式中，房主与其他玩家统一提交动作，不运行房主结算链路。游戏 zip 包含 manifest、前端、资源及运行文件，也可绑定已部署的外部服务。新版本另建发布目录，已有版本与战绩保留。

## 请求与权威边界

1. 大厅 REST 开局成功后，用数据库中的房间、游戏版本、配置和席位创建原生会话。
2. WebSocket 身份决定动作发起者；客户端传入的 seat、uid 不授予权限。
3. 前端为动作生成 `actionId`。同席位重复 ID 返回原回执，服务端还支持可选 `expectedRevision` 检查。
4. 同房间的动作、计时、机器人和撤回由会话互斥锁串行执行；其他房间拥有各自会话锁。
5. 执行成功且快照／动作记录持久化后，发送 `action-ack` 与服务器视图；规则失败或写库失败回滚状态。
6. 独立服务房间拒绝客户端 `state`、`game-over`。房主的开局、重开和解散通过大厅 REST 鉴权。
7. 结算从引擎结果直接写入战绩，按房间与 `match_seq` 幂等；写入失败可重试。

动作示例：

```json
{"type":"action","actionId":"uuid","action":{"type":"move","heroId":"ranger","q":4,"r":1}}
```

芝士之夜同时支持 `payload.event` 信封。会话已在 REST 开局阶段创建，客户端不能通过 `__init` 设置人数、身份或随机种子。

## 私密视图

- 服务端内部生成逐席位视图，但每个连接只收到自己的 `state`，不会收到完整 `states` 映射。
- 观战连接收到公共视图。实际大厅席位映射为引擎下标，只在该连接的 `meta.seat` 中返回。
- 熵战隐藏其他玩家手牌、牌库、未揭示程序和私密信息。
- 芝士之夜的身份、骰点、线索与芝士是否消失按本人知识生成；夜晚共 6 个 20 秒时段，由服务器时钟推进。
- 反转大陆不下发随机状态和装备牌库顺序；撤回恢复服务器保存的完整状态与随机状态。
- 重连缓存同样逐连接裁剪；旧连接断开不会删除同身份的新连接，旧版本帧不会覆盖较新状态。

反转大陆的视图额外携带已成功结算的公开 `__action`。客户端用连续状态帧播放原有攻击／技能特效，视觉队列不锁游戏操作；守卫反应最终提交后才发送原始攻击动作。撤回取消未完成的视觉队列，重连初始帧不重播旧动作。致胜攻击演出结束后显示胜利对话框。

## 持久化与生命周期

迁移 `008_native_sessions.sql` 新增：

- `game_sessions`：房间、对局序号、引擎版本、完整快照、修订号、去重记录、结算状态。
- `game_actions`：按对局与修订号记录已接受动作和时钟推进。

迁移 `010_game_runtimes.sql` 新增每游戏版本的固定运行绑定。程序启动只恢复仍在 playing／finished 且序号相符的会话，旧对局缺少兼容服务或引擎版本不匹配会阻止启动。服务使用传入快照恢复规则状态，运行失败时不提交动作。重开会关闭旧会话并增加下一局序号。对局中的离开保留固定席位，原身份可重连；所有人断线后时钟继续运行。

随机种子由服务端生成。反转大陆也支持房间配置中的显式地图种子。当前是单个大厅进程拥有房间会话的部署方式。

Go 迁移前的浏览器权威对局没有原生快照，不能凭空恢复为 Go 对局。测试新版请新建房间，使用上表的新前端版本。

## 原生化阶段验证记录（历史）

以下是此前内置规则迁移阶段记录；独立服务阶段的验证见 `game-services.md` 与会话上下文：

- `go test ./...` 与 `go test -race ./...`（SQLite 夹具）。
- 19,208 个原 JS 引擎状态转换样例与 Go 对照；不比较日志文案，规范化兼容字段。样例包括布城、布图、22 英雄技能、反应选择、回合与熵战流程；不将此计数称为 19,208 个独立测试。
- Go 撤回、重复请求、持久化失败回滚、逐席位网络数据、重新加载会话、可信战绩与新旧对局隔离测试。
- 芝士之夜 4–8 人、多种种子的完整 Go 流程，以及个人芝士可见性检查。
- 反转大陆：363 个 Node 测试、144 个 Playwright 测试、规则文档及 macOS／Windows 包构建；包括新增的 9 个原生联机特效测试。
- 熵战：38 个 Node 测试、11 个 Playwright 测试。
- 芝士之夜：32 个 Node 测试、1 个真实 120 秒完整流程 Playwright 测试。
- 大厅 Vue TypeScript 检查与生产构建。
- 实际大厅浏览器冒烟：反转大陆客人点击移动／撤回、暂停房主 RAF、房主断线、客人刷新后撤回；熵战布阵与手牌隔离；芝士之夜房主断线期间的真实夜晚推进、投票、服务器战绩与结算 DOM 稳定性。
- 隔离服务器进程的 SIGKILL 重启验证：席位、状态、revision、请求去重恢复后继续行动。

上述阶段未执行真 MySQL 回归；Windows／Linux 产物是交叉编译结果，实际运行验证在本机 macOS。

## 重跑与发布

在大厅工程运行：

```bash
go test ./...
go test -race ./...
npm run typecheck --prefix web
npm run build --prefix web
make build build-all VERSION=0.4.0-services.1
node scripts/smoke-independent-runtime.mjs --docker
node scripts/smoke-native.mjs
node scripts/smoke-native-restart.mjs
```

浏览器冒烟默认连接 `http://127.0.0.1:8080`，也可设置 `LOBBY_URL`。支持末尾参数 `world`、`combat`、`entropy` 或 `cheese` 单独执行；`combat` 检查真实 Go 攻击／技能事件在房主、客人与观战端的特效、排队和撤回取消。重启冒烟会创建隔离临时数据库、选择空闲端口并启动独立进程。

Windows 的四项目一键打包、独立桌面包、SQLite 导入和运行维护命令见 `deploy/windows/RELEASE.md`，入口是 `scripts/build-release-windows.ps1`。

在各游戏工程执行 `npm run build` 和 `python3 scripts/pack-lobby.py` 后，在大厅工程逐包运行：

```bash
go run ./cmd/e2eseed -db ./data/lobby.db -storage ./data/storage -package ../upside-down-world/lobby-package.zip -skip-demo -uploader-email '实际管理员邮箱'
go run ./cmd/e2eseed -db ./data/lobby.db -storage ./data/storage -package ../entropy-war/lobby-package.zip -skip-demo -uploader-email '实际管理员邮箱'
go run ./cmd/e2eseed -db ./data/lobby.db -storage ./data/storage -package ../cheese-thief/lobby-package.zip -skip-demo -uploader-email '实际管理员邮箱'
```

不要使用 `-force` 更新现有游戏。重复版本现在会在移动资源前跳过；更改前端后应增加 manifest 版本。

规则样例通过 `node scripts/generate-rule-fixtures.mjs` 重建，要求相邻的原游戏工程与 Node 测试可用。样例分别保存在反转大陆与熵战的 `service/testdata/original-rules.ndjson.gz`；在各游戏 `service/` 运行 `go test ./...`，读取静态样例不需要 JavaScript 运行时。
