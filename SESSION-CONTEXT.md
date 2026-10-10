# 会话上下文交接文档
# 用法：新开会话后，把本文件内容完整粘贴为第一条消息即可恢复上下文。

## 最新更新：熵战规则、道具和断线恢复（2026-10-09）

- 本地大厅现为 `0.4.4-services.1`，熵战上架 `0.9.0`。其他游戏版本沿用此前发布。
- 熵战v7状态：主动／被动移入警察地点+1手铐且无上限；每次部署前−1，剩余手铐则跳过且不摸牌；手铐不影响执行。枪伤上限默认5可配置，不再减少部署机会，只在达到上限时跳过当前执行效果。旧v5/v6快照保留原规则。
- 通信器可点击时间线卡牌私密翻开，knownSequence按玩家裁剪并持久化，本轮重连保留、下轮重置。四种道具均增加Pinokio小图卡；四种效果的UI和服务测试通过。
- 熵战修复lobby模式误用45秒独立客户端watchdog、旧revision及重复监听器导致2/0等待页的问题。大厅RoomView轮询失败也曾试图跳首页，现仅在明确鉴权／资源错误时离开，网络错误及5xx保留房间。
- 验证：51 Node/17 Playwright、Go服务及竞态；实际大厅双端断网、安装时钟后推进70秒、同revision重连、继续布置、移动手铐和获得通信器后私密查看均通过。大厅额外断网轮询E2E通过。
- 熵战说明 `docs/TURN-RULES-0.9.md`；实际联机脚本 `scripts/smoke-items-reconnect.mjs`。大厅备份 `data/lobby-before-entropy-turn-rules-20261009.db`、`data/lobby-before-reconnect-20261009.db`。新版大厅各平台程序与Docker tar、熵战两种服务zip均已构建。

---

## 最新更新：完整结算长图与首页游戏名（2026-10-09）

- 大厅 `0.4.3-services.1`，芝士 `1.3.3`、反转大陆 `0.8.2`、熵战 `0.7.1` 已导入上架。数据库备份 `data/lobby-before-long-image-20261009.db`。
- 修复 html2canvas 克隆 DOM 重播卷轴动画导致 PNG 只剩334像素高的问题。三游戏的 result-image.js 在导出副本中关闭动画、展开高度与滚动容器，等待图片解码；芝士导出整个 #app 结算页，其余游戏完整结算面板。现场页面不被滚动或改样式。
- 芝士 Chromium/WebKit 8人长图测试检查实际 PNG 尺寸及顶部／底部像素，反转大陆检查嵌套滚动框完整导出；之前仅验证下载事件不能发现此类裁剪问题。反转大陆363 Node/146 Playwright及文档、macOS包构建通过。
- 首页下方房间卡片增加中英文游戏名，离房后首页验证通过。详情见 `deploy/full-result-images.md`。旧房间仍固定旧前端，新建房间使用修复版。

---

## 最新更新：建房后修改人数与玩法（2026-10-09）

- 本地大厅运行 `0.4.2-services.1`，芝士之夜上架 `1.3.2`。房间新增通用「修改人数与玩法」，按固定版本 manifest 生成；准备阶段及结算后由房主修改。进行中保留本局规则，缩人数不丢已入座玩家，必要时重排席位并自动重连。
- 服务协议 Options 新增可选 `maxPlayers` 房间容量，具体游戏决定是否补机器人。芝士自己的 Prepare 使用该值补齐所选人数；大厅未添加芝士、背锅鼠、大乱斗的规则分支。芝士的 SDK vendor 已更新。
- 新接口 `PUT /api/rooms/{roomId}/settings`；房间详情返回 modes。生命周期及入座修改串行化，离开玩家不会被迟到的 socket 回调重新标记为在座。
- Go 全量及房间／中继／会话竞态通过；`scripts/smoke-room-settings.mjs` 对真实大厅三款游戏的 UI、客人同步和实际服务配置全部通过。`smoke-independent-runtime.mjs --docker` 再次证明新游戏 executable／Docker 上架无需改变大厅二进制。
- 备份 `data-before-room-settings-20261009.tar.gz`。新版大厅各平台程序、Windows 导入器、Docker tar，以及芝士 executable／Docker 两种游戏 zip 已构建。详情见 `deploy/room-settings.md`。

---

## 最新更新：大厅与游戏 UI（2026-10-09）

- 本地现运行大厅 `0.4.1-services.1`；已上架反转大陆 `0.8.1`、熵战 `0.7.0`、芝士之夜 `1.3.1`。备份 `data-before-ui-20261009.tar.gz`。逐项功能与验证见 `deploy/ui-update-20261009.md`。
- 大厅：房间游戏名、精简我的页、好友搜索中英文、用户及管理消息分页（默认10、可选10/20/50/100）、所有密码框眼睛按钮。发件箱筛选已在数据库分页前执行。
- 三游戏使用各自 `src/result-image.js` + html2canvas 保存 PNG，iframe 增加 allow-downloads。反转大陆本机音量／静音、规则滚动、内部房间 ID、下一局按钮和客人旧结算弹窗已修复。`restart` 桥可带 `start:true`，由大厅继续通过 REST 权限校验重开并开始。
- 芝士仅保留投票／确认音效；熵战独立音乐偏好、精简导航／情报面板、事件卡命名、完整卡数设置和地图警察位置已更新。熵战大厅 schema 使用 `actionCounts.move` 等扁平字段，由自己的 Go 服务映射，未在大厅添加游戏规则。
- 17 张 Pinokio/ComfyUI 美漫画面位于熵战 `public/assets/comic/`。提示词 `scripts/art-direction.json`；客户端 `pinokio_agent/skills/api/inteliweb-comfyui/clients/illustrations.mjs` 和 provenance 在大厅工程。搜捕卡用同一地图程序叠加真实路线箭头、文字，出警卡程序叠加准确地点。
- Pinokio 已通过 pterm 启动，ComfyUI 保持在线。若 pterm 错连过期内网 IP，先在该命令环境取消代理并设置 NO_PROXY=127.0.0.1,localhost，再查询本机状态；不要改用户全局代理配置。长时间 pterm run 用 nohup，避免工具超时终止应用。
- 验证通过：大厅 Go 全量、Vue 类型／构建、社交与新 UI 三项真实后端 E2E（含 WebKit）；反转大陆363 Node/145 Playwright；熵战38 Node/12 Playwright与Go服务对照／卡数；芝士33 Node/5 Playwright。实际大厅 smoke-native 增加 restart 分支并全量通过，确认结算后 PNG 下载及双端下一局。
- 已生成新版大厅各平台程序、Windows 导入器、Docker 大厅镜像 tar、各游戏可执行服务和 Docker 镜像两种 zip。Windows／iPad 实机与真 MySQL 未验证。

---

## 最新更新：独立游戏服务（2026-10-08）

- 当前源码／发布目标 `0.4.0-services.1`。三款规则已移至各游戏的 `service/`；大厅仅保留通用协议、会话、数据库、运行管理和视图转发，新增游戏无需改大厅代码。
- `lobby-game/1` 支持可执行文件、包内 Docker 镜像归档和外部服务；运行清单摘要校验、逐版本固定绑定、管理员上架部署。开发者须知只涵盖接口、包规范、流程和 Q&A，部署细节见 `deploy/game-services.md`。
- 新游戏包：反转大陆 `0.8.0`、熵战 `0.6.0`、芝士之夜 `1.3.0`。四平台服务已附在 zip 中，SDK vendor 可脱离相邻大厅源码构建。
- 已验证大厅 Go 全量、运行／会话／包／房间竞态、三款独立 Go 规则、SDK、网页类型检查和构建；counter-demo 的 executable／Docker 包上传上架、去重、重启和战绩均通过，验收期间大厅二进制摘要未改变。
- 反转大陆重新通过 363 项 Node 与 144 项 Playwright 测试，规则文档和 macOS 桌面包已重新生成。
- 本地 `http://127.0.0.1:8080` 已运行 `0.4.0-services.1`，三款新版本已非 force 导入并上架。升级前整份数据备份为项目根目录 `data-before-services-20261008.tar.gz`，包含数据库、旧游戏资源与头像删除状态。
- 迁移验收脚本 `scripts/smoke-service-migration.mjs` 已在旧大厅 prepare、升级后 verify：三款真实旧快照、原房间版本和席位恢复通过；反转大陆旧 actionId 去重与后续客人布城通过。修复了单 SQLite 连接下恢复旧快照时嵌套查询造成的启动死锁，已补回归测试。
- 实际大厅三游戏冒烟通过：房主后台／断线时客人移动撤回、攻击／技能与观战特效、熵战手牌隔离、芝士真实夜晚时钟、投票和战绩。战斗冒烟固定地图种子，避免随机地图缺少预设测试路线。
- 容器内 executable 与游戏 Docker 镜像两种模式均通过；`--container --powershell` 还实际调用 Windows Docker 启动脚本的 `-EnableGameDocker` 路径。修复了旧游戏容器名超出 DNS 单标签 63 字符导致服务无法解析的问题，已补测试。
- 熵战最终通过 38 项 Node／11 项 Playwright，芝士通过 33 项 Node／5 项 Playwright。熵战首次与服务导入并行运行时出现一次 WebSocket 401，随后独立重跑全部通过，触发原因未确认。
- 开发者页面 Chromium／WebKit × 中英 × 390/768/1440px 共 12 组验证通过，页面桥接示例也经过执行验证。
- 已重新生成 Windows／macOS 双架构／Linux 大厅程序、Windows 导入器及 `release/upside-down-lobby-0.4.0-services.1.tar`；三游戏分别有 `lobby-package.zip`（可执行服务）与 `lobby-docker-package.zip`（镜像归档）。这两种包是相同游戏版本的部署选项，同版本不能原地切换绑定。
- Windows 与 iPad 实机、真 MySQL 本轮未验证。容器实测为本机 Docker Desktop Linux amd64。宿主大厅正常退出会清理管理的服务；不要将正常重启测试称为所有异常退出资源回收已验证。
- 下文关于内置规则、纯前端包及旧版本的内容均为历史记录，以本节和 `deploy/game-services.md` 为准。

---

## 最新更新：Docker 脚本与头像裁剪／删除

- 大厅版本 `0.3.3-go.1`。新增 `scripts/build-docker-windows.ps1` 和 `scripts/start-docker-windows.ps1`，用法见 `deploy/docker/README.md`。支持 Linux amd64 镜像构建／导出、自动生成稳定运行配置、命名卷或现有 data 目录、重建容器保留数据。
- 公共头像管理增加拖动裁剪框、缩放与位置滑块、实时圆形预览。客户端按选区输出 PNG，服务端继续校验图片内容。
- 超级管理员可删除上传头像及内置头像；`data/storage/avatars/.deleted.json` 持久保存停用状态，上传图片文件删除，资料旧引用改成 `/avatars/default.png`，原生会话视图也会解析旧引用。备份存储目录时包括该隐藏文件。
- 头像选择仍只有图片，无名称。图库可以删除至空，通用默认图是系统占位图，不是图库选项。

---

## 最新更新：公共头像上传

- 大厅 `0.3.2-go.1`：头像选择区仅显示图片，使用位置编号作为无障碍标签。
- 超级管理员入口「管理 → 公共头像」支持 PNG/JPEG/WebP 上传，服务端校验后居中裁剪为 192×192 PNG。用户和游客刷新「我的」中的头像列表即可使用。
- `GET /api/avatars` 和兼容地址 `/avatars/catalog.json` 动态合并内置及上传头像；新增 `POST /api/admin/avatars` 和 `/avatars/uploaded/{hash}.png`。
- 上传文件保存在配置的 `storage.local_path/avatars`，默认 `data/storage/avatars`，不写入源代码的 public 目录，不需要反复重新构建或数据库迁移。部署时保留存储目录。
- 实现与测试位于 `internal/avatar/`；前端 `AvatarManager.vue`、`AvatarPicker.vue` 及 `services/avatars.ts`；说明见 `deploy/avatar-library.md`。

---

## 最新更新：开发者须知

- 大厅版本 `0.3.1-go.1`，`/guide` 已按当前实现重写，支持中英文。
- 页面明确三款内置原生游戏与任意上传 zip 的区别，新游戏需要实现并注册 Go 引擎；修正了旧的房主广播、客户端上报战绩、任意格式脚本自动执行等误导说明。
- 文档涵盖逐玩家 state、actionId/ack、实际 iframe 转发边界、席位映射、头像私密信息、动画、构建同步、版本校验、Windows 更新和故障排查。
- TypeScript 和构建通过；Chromium/WebKit × 中英文 × 390/768/1440px 共 12 组页面检查通过，桥接代码示例已执行验证。游戏源码与游戏包未因本次文档更新而修改。
- 开发者须知随大厅前端嵌入 exe，Windows 更新大厅 exe 并重启后才会看到新页面，导入游戏包不会更新它。

---

## 最新发布：打包一致性修复

- 大厅仍为 `0.3.0-go.1`；本地已发布反转大陆 `0.7.3`、熵战 `0.5.2`、芝士之夜 `1.2.1`。
- 用户 Windows 只执行旧 `pack-lobby.py`，可能把旧 `dist/` 与新 manifest 合并。三个脚本现在自动 `npm run build`，构建失败终止，并生成 `build-info.json`（时间、客户端摘要及 JS/CSS 摘要）。实际打包内容和经 HTTP 发布的资源哈希均已核对。
- Windows 大厅目录名是 `game-lobby`，Mac 对应目录仍是 `upside-down-lobby`；一键脚本已从自身位置识别大厅目录。
- 同步源码后在 Windows 构建，不必同步 dist；也可以直接复制 Mac 已构建的三个游戏 zip 和 Windows 大厅 exe。导入游戏不等于更新正在运行的大厅程序。
- 不使用 `-force` 日常更新；用新版本号导入并新建房间。Windows 文件／exe／数据目录检查见 `deploy/windows/SYNC-CHECK.md`。

---

## 最新状态：头像、社交及芝士视图更新

- 当前大厅 `0.3.0-go.1`；反转大陆 `0.7.2`、熵战 `0.5.1`、芝士之夜 `1.2.0`。详情和逐项验收见 `deploy/social-update.md`，下方迁移阶段版本为历史记录。
- 12 张卡通头像由 Pinokio ComfyUI 生成，保存在 `web/public/avatars/` 并嵌入大厅；用户与游客可在「我的」选择，各原生游戏视图携带玩家头像。
- 好友管理 `/friends`、消息内申请处理／私信回复、私有备注、删除通知、多好友房间邀请与消息加入均已实现。消息有分类与筛选，含上架提交／通过通知。
- `009_social.sql` 已应用，升级前备份为 `data/lobby-before-social-20261008.db`。房间最多 24 小时无玩家操作会销毁，包括进行中房间；机器人和心跳不续期。
- 芝士结算使用名字和头像、小尺寸角色牌；规则弹窗可用；共犯信息、独醒提示、同醒当前点数与偷窃目击提示按私密视图显示。
- 前端降低 Safari 编译目标并补兼容、修正首页缓存；WebKit 手机／平板／桌面验证通过，但未在用户那台 iPad 复现原始白屏。不要称为真 iPad 实机验证。
- Go 全量及竞态检查、三游戏 Node／Playwright 测试、社交端到端与本地原生游戏冒烟通过。Pinokio 应用保持运行供复用。

---

## 当前状态：2026-10-08 原生 Go 迁移

- 三款游戏的大厅联机规则已接入 `internal/gameserver` 原生 Go 引擎，版本 `go-1`。Goja、包内 CJS adapters 和房主联机结算入口已移除。独立桌面／局域网模式仍使用游戏工程自身的实现。
- 当前大厅前端版本：反转大陆 `0.7.1`、熵战 `0.5.0`、芝士之夜 `1.1.0`。发布新版本目录，保留旧版本与战绩。
- 新增 `008_native_sessions.sql`；持久化完整状态、去重记录、修订号和动作日志，支持进程重启恢复。动作权限由已认证连接的固定席位决定；不信任客户端 uid／seat。
- 每连接只下发自己的 `state`；禁止给浏览器发送完整私密 `states` map。原生结果直接幂等落库，客户端 state／game-over 被拒绝。
- 反转大陆动作与撤回不等待房主动画。芝士之夜 20 秒时段由 Go 时钟推进，计时 UI 只更新文字节点，结算卷轴不被定时器重建。
- 已通过：Go 全量及竞态测试（SQLite）、19,208 条原引擎转换对照、三游戏 Node／Playwright 测试、Vue 类型检查、真实大厅三游戏冒烟、隔离进程 SIGKILL 重启恢复。详细数量与复现命令见 `deploy/server-authority.md`。
- 本地服务 `http://127.0.0.1:8080`，运行版本 `0.2.1-go.1`（健康检查已确认）；数据 `data/lobby.db`，资源 `data/storage`，日志 `data/server.log`，二进制 `release/lobby-server`。同版本 Windows／macOS／Linux 二进制已交叉编译到 `release/`。
- 攻击／技能动画已恢复：Go 原生视图发送成功结算的公开 `__action`，前端 `RemoteCombatQueue` 播放原有特效，不锁操作。守卫反应完成才播放，撤回取消旧动画，重连不重播。真实大厅三端特效与撤回冒烟通过；反转大陆当前 144 个 Playwright 测试通过。
- Windows 一键四项目打包入口 `scripts/build-release-windows.ps1`；完整命令见 `deploy/windows/RELEASE.md`。三款独立 Windows 桌面 zip、大厅 exe、`lobby-import-windows-amd64.exe` 已交叉构建。导入已有部署使用 `-skip-demo -uploader-email`，不创建测试账号或演示游戏。Windows 实机运行仍未验证。
- 发布前 SQLite 备份：`data/lobby-before-native-20261008.db`。使用非 `-force` 的 e2eseed 发布；重复版本会保留原目录。后续修改前端必须升 manifest 版本。
- 迁移前的浏览器权威对局没有 Go 快照；新建房间测试当前版本。
- 本轮没有进行真 MySQL 回归或 Windows 实机运行验证。不要把旧记录中的通过数量当作本轮结果。

以下内容是截至 2026-09-30 的历史背景；涉及 Goja、房主权威、旧版本号和历史测试结论时，以以上当前状态和 `deploy/server-authority.md` 为准。

---

## 项目总览

三款网页游戏 + 一个游戏大厅平台，全部部署在 macOS 开发机，发布目标为 Windows 10。

| 路径 | 说明 |
|---|---|
| ~/work/upside-down-lobby | 游戏大厅（Go 后端 + Vue3 前端），独立工程 |
| ~/work/upside-down-world | 反转大陆（Vite + 原生 JS，双面棋盘策略） |
| ~/work/entropy-war | 熵战（Vite + 原生 JS，双时序黑客策略） |
| ~/work/cheese-thief | 芝士之夜（Vite + 原生 JS，隐藏身份社交推理，新建网页版） |
| /Users/o-daniel.guan/GT_FileRecv/cheese-thief | 原版微信小程序（只读参考，不再修改） |

Windows 机器：H:\桌游设计\ 目录，花生壳域名 http://144ignr91843.vicp.fun（将来升 https）。
Go 1.27 / Node 26 / Docker Desktop（MySQL 8 容器端口 3307）/ ComfyUI（Pinokio，端口 8000，DreamShaper 8 模型）。

## 大厅架构

- **后端**：Go + Gin 风格 net/http + MySQL（生产）/ SQLite（测试夹具）+ Redis（可选）+ gorilla/websocket
- **前端**：Vue 3 + TypeScript + vue-i18n（中英）+ Pinia + Tailwind 风格自定义 CSS
- **部署**：`make build-all`（三平台二进制）+ `make docker-build`（运行时镜像，容器内零下载）
- **嵌入**：前端构建产物 go:embed 进二进制 → 单文件 exe
- **测试**：265 Go 测试（SQLite + 真 MySQL 双库全绿）+ 6 Playwright E2E + 竞态检测

### 核心模块（internal/）
- config/：yaml + env + flag 三级配置
- auth/：JWT、图片验证码、游客模式、四级鉴权（匿名→游客→用户→上传者→超管）
- store/：MySQL 迁移器（5+1 份 SQL）+ 双库测试夹具
- lobby/：房间 CRUD、席位（occupant_key 防重）、密码、游客房主、开始/重开/解散
- relay/：通用 WS 中继（单端口承载全部游戏全部房间）、断线重连、状态补发
- game/：manifest 校验、zip 安全解包、版本上架/回滚、四契约接口（图标/名/版本/战绩格式化）
- record/：服务端战绩落库、双端交叉校验、统计（胜率/最高最低分/分游戏）
- message/：站内消息（用户→超管→回复）
- developer/：开发者申请→超管审核→权限同步
- admin/：用户管理（列表/删除/改密/开发者授权）

### 关键设计决策
1. 游戏包 = 纯前端 zip（manifest.json + dist/），不用可执行文件（避免 RCE）
2. 单一 WS 中继（/ws/relay），不按房间分端口（微信 https 反代限制）
3. 战绩由服务端从中继结算写入（防客户端伪造），房主+客人双端交叉校验
4. 模式/人数由游戏 manifest 声明，大厅校验并锁定
5. 游戏通过 iframe + postMessage 桥接入大厅（src/lobby-bridge.js）

## 三款游戏的大厅适配

每款游戏包含 src/lobby-bridge.js（URL 上下文注入 + postMessage 桥 + game-over 上报）+ lobby/manifest.json + scripts/pack-lobby.py。

### upside-down-world（v0.6.2）
- 引擎 764 行，在线模式 = 房主权威 + sendState() 广播
- 修复：拖拽竞态（阈值 20px + 僵尸拖拽清除）、大厅模式 renderRoom、模式映射、动态人数

### entropy-war（v0.4.0）
- 引擎 407 行，在线模式 = 房主权威 + 按席位 states 私有视图
- 转权：TURN_COMMANDS 门控 + waitingTerminal（严格公共信息）+ fizzle 门控
- 单机热座模式修复：拖拽竞态（同 UDW）

### cheese-thief（v1.0.0）
- 引擎 291 行（从微信小程序云函数移植，Web Crypto 替代 node:crypto，28 测试全过）
- 餐桌 UI：table.jpg 背景 + 中心芝士 + 座位环绕 + 闹钟翻牌 + 身份卡翻牌 + 10 秒行动提示 + 卷轴结算
- 引擎改造：voteReady 全员门控、peek knownDice
- 局域网：server/online-server.js（从 entropy-war 移植，按席位状态个性化下发）+ desktop.cjs

## 大厅中继协议（postMessage 桥）

游戏→大厅：`{type:'action'|'state'|'chat'|'live'|'game-over', payload/state/states/meta}`
大厅→游戏：`{type:'welcome'|'members'|'state'|'action'|'resync'|'host-left'|'note'|'chat'|'live'|'error'|'recorded'|'closed', ...}`
- state 双形态：单 state（UDW）或按席位 states 映射（entropy-war/cheese-thief），中继透明转发
- 大厅 RoomView 每 2.5 秒同步花名册到 iframe（Vue Proxy 不可 structured clone，需 JSON.parse(JSON.stringify)）

## 已知遗留问题（下个会话优先处理）

> 2026-09-30 会话：P0-P4 全部处理完毕（见下方"已完成修复"），当前无已知遗留。

### P0 — cheese-thief 夜晚推进【已解决】
夜晚推进本身正常（120 秒 6 时段）。真正的问题是 UI 层三处未定义标识符 + 委托缺陷，导致讨论/投票/结算永远无法到达。修复后完整流程 E2E（tests/fullflow.spec.js）通过。

### P1 — cheese-thief 游戏内点击委托【已解决】
验证中发现并修复 5 个 bug（见下方）。

### P2 — entropy-war 单机热座【已解决】
棋子渲染数为 0 的根因：`dispatch()` 推进 game 后缺少 `render()`（transition 返回 clone，DOM 停留旧状态直到下一次点击）。修复后 11 个 Playwright 全绿。

### P3 — 非超管建房屋客变观战【已解决】
`relaySocket` 无条件传 `allowSpectator=true` 被证伪（repository 只在满员/已开局时降级观战）。真正 bug：观战者在 playing 时加入，restart 后永远卡在观战（Join 对已在房间的人直接返回不重新分配座位）。修复：`promoteSpectator`（repository.go）——房间回 waiting 且未满时自动转正入座，含测试。

### P4 — 首页"我的对局"【已解决】
loadActiveRooms 加载了数据但模板从未渲染，且手写 fetch 绕过 store。重写：computed 过滤（只显示 waiting/playing）+ store.loadMyRooms + 模板 panel 渲染，新增 E2E 验证（含解散后消失）。

## 2026-09-30 会话完成的修复清单

### 大厅（upside-down-lobby）
1. `internal/lobby/repository.go`：新增 `promoteSpectator`——观战者在房间 restart 后重新 Join 时自动转正（waiting 且未满）。新增测试 `TestSpectatorPromotesToPlayerWhenRoomReopens`、`TestNonAdminRoomKeepsJoinersSeatedBeforeFull`。
2. `web/src/views/LobbyView.vue`：首页"我的房间"panel 真正渲染（此前只有数据加载无 UI）。

### entropy-war
3. `src/main.js`：`dispatch()` 末尾补 `render()`——此前 transition 后不重绘，UI 停留旧 DOM（选点/确认/棋子渲染全部"看起来没反应"）。

### cheese-thief（5 处）
4. `src/main.js`：补未定义的 `clueLine`（讨论/投票阶段 render 崩，DOM 卡在夜晚）、`randomInt`（机器人投票/招募全崩，讨论永远凑不齐开票）、`accompliceToken`（结算卷轴崩）。
5. `src/main.js`：prompt 轮询在**新提示出现时立即 render()**——此前单人模式 prompt 永远不显示（无后续 render 触发）；单人模式也启用周期刷新（倒计时）。
6. `src/main.js`：clockHtml 的空 `data-act=""` 改为条件渲染——空属性会被 closest 拦截，导致投票点击命中闹钟而非座位的 selectVote（3/4 票永久卡死）。
7. `src/main.js`：4 人局大盗补 confirm 入口（此前 reveal 阶段"已确认 3/4"永久卡死）。
8. `src/main.js`：4 人局 wake prompt 补点数选择按钮（`data-act="chooseWake"`，从自己骰点中选）——此前真人只能等 10 秒超时自动选。
9. `src/main.js`：botsAutoplay 补 discussion 阶段 beginVote——真人+机器人组合此前在讨论阶段永久卡死。
10. 新增 `tests/fullflow.spec.js`（Playwright E2E，~2 分钟）：身份确认→夜晚 120s 推进→讨论→投票→卷轴结算→再来一局。新增 `playwright.config.js`（port 4188，testMatch *.spec.js 与 node 单测分离）。

## 测试命令

```bash
# 大厅
cd ~/work/upside-down-lobby && go test ./...
env TEST_MYSQL_DSN='root:rootpass@tcp(127.0.0.1:3307)/mysql?charset=utf8mb4&parseTime=true&loc=Local' go test -p 1 ./...
cd web && npx vue-tsc --noEmit && npx playwright test

# 各游戏
cd ~/work/upside-down-world && npm test && npx playwright test
cd ~/work/entropy-war && npm test && npx playwright test
cd ~/work/cheese-thief && npm test && npx playwright test   # fullflow.spec.js 约 2 分钟（真实 120s 夜晚）

# 本地启动大厅
cd ~/work/upside-down-lobby && make dev   # SQLite 零依赖
# 或 make dev-up && make run   # MySQL 模式
```

## 文件同步格式（Mac → Windows）

```bash
base64 < 文件路径 | pbcopy
```
Windows PowerShell 解码：
```powershell
[IO.File]::WriteAllBytes("目标路径", [Convert]::FromBase64String((Get-Content "来源.b64" -Raw).Trim()))
```

## 大厅关键接口速查

| 接口 | 说明 |
|---|---|
| POST /api/auth/guest | 游客登录 |
| POST /api/auth/register | 注册（需图片验证码） |
| POST /api/auth/login | 登录（需图片验证码） |
| GET /api/auth/captcha | 获取图片验证码 |
| GET /api/games | 游戏列表 |
| GET /api/games/:id | 游戏详情 |
| POST /api/rooms | 创建房间 |
| POST /api/rooms/:id/join | 加入房间 |
| POST /api/rooms/:id/start | 开始游戏 |
| GET /ws/relay?room=:id | WebSocket 中继 |
| GET /api/records/my | 我的战绩 |
| GET /api/records/my/stats | 战绩统计 |
| POST /api/messages | 发送站内消息 |
| POST /api/developer/apply | 申请开发者 |
| POST /api/admin/games/upload | 上传游戏包（zip） |
| POST /api/admin/games/:id/publish | 上架版本 |
| GET /api/admin/users | 用户管理（超管） |
| PUT /api/admin/users/:id/developer | 授予/撤销开发者 |
| DELETE /api/admin/users/:id | 删除用户 |

## 构建命令

```bash
# 大厅
make build-all          # 三平台二进制
make docker-build       # Docker 镜像（运行时，容器内零下载）
make dev                # SQLite 零依赖启动
make dev-up && make run # MySQL 模式

# 各游戏打包上传
cd <游戏目录> && npm run build && python3 scripts/pack-lobby.py
# → lobby-package.zip → 大厅管理页上传 → 超管上架
```

## 2026-09-30 晚间会话：服务器权威架构 P2 落地（cheese-thief）

### 架构（详见 deploy/server-authority.md）
- **决策**：不再房主权威。用 **goja（纯 Go JS 运行时）在服务器进程里跑游戏包自带的引擎**
  （`server/engine.cjs`，esbuild 把 src/engine.js 打成 CJS），零逻辑重写、零漂移。
- **P1 PoC** ✅：`internal/gameserver/session.go`（goja 运行时 + Web Crypto shim 注入），
  `session_test.go` 全流程 Go 测试（建房→发牌→夜晚→讨论→投票→结算）。
- **P2 已完成** ✅：
  - `internal/gameserver/manager.go`：SessionManager（房间→会话生命周期、机器人补位与
    自动行动——botDecision 只依赖席位视图）、EnginePath（游戏包引擎检测）。
  - `internal/relay/hub.go`：BroadcastStates（按席位 states map 广播）。
  - `internal/lobby/handler.go`：dispatchServerAction（WS action 分流到服务器会话；
    `__init` 动作创建会话——**必须在 session 为 nil 时也能触发**）、initServerSession
    （一键开局：真人+机器人自动 ready）、TickSessions（cmd/server 里 500ms 定时器驱动
    夜晚推进）、房间 destroy 时 Close 会话。注意：**会话/DB 操作不要挂在 WS request
    context 上**（连接生命周期会传染）。
  - 前端（cheese-thief）：`lobbyContext.serverAuthority`（stageUrl 的 `server=1`，
    由房间 present 的 `serverEngine` 字段驱动）→ 瘦客户端：所有 doAction 发服务器、
    视图全靠服务器 states 广播、不再跑 hostTick/bots/broadcast。
  - pack-lobby.py 自动打包 server/engine.cjs。
  - **集成测试**：`internal/lobby/server_session_test.go` 全流程（init→ready→start→
    confirm→夜晚 Tick 推进→discussion→voting→result→房间 finished）✅

### 遗留（下个会话）
- **P3/P4 迁移**：entropy-war、upside-down-world 的引擎 bundle + 瘦客户端改造
  （pack-lobby.py 加 esbuild 步骤即可；前端改造 udw 最重：perform/commitAction/undo
  全部改发服务器 + applyRemoteState 渲染）。
- **cheese-thief 服务器模式的战绩落库**：session result → 服务端直接写 record（当前
  依赖前端 reportLobbyResult 上报，仍走 relay game-over，可用但服务端直写更可信）。
- udw 动画锁排队已加（actionQueue）；迁移后此逻辑移除。
