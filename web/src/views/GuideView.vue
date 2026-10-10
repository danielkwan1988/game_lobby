<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
const { t, locale } = useI18n()
const text = (zh: string, en: string) => locale.value === 'en' ? en : zh
const layout = `my-game.zip
├── manifest.json
├── index.html
├── build-info.json
├── assets/…
└── runtime/
    ├── game-service-windows-amd64.exe
    ├── game-service-linux-amd64
    └── image.tar  (Docker mode)`
const manifest = `{
  "gameId": "my-game",
  "name": "我的游戏",
  "version": "1.0.0",
  "entry": "index.html",
  "modes": [{"id":"standard","name":"标准", "minPlayers":2,"maxPlayers":4}],
  "runtime": {
    "protocol": "lobby-game/1",
    "engineVersion": "rules-v1",
    "kind": "executable",
    "executables": {
      "windows-amd64": {"path":"runtime/game.exe", "sha256":"<actual SHA256>"},
      "linux-amd64": {"path":"runtime/game", "sha256":"<actual SHA256>"}
    }
  }
}`
const docker = `"runtime": {
  "protocol": "lobby-game/1",
  "engineVersion": "rules-v1",
  "kind": "docker",
  "docker": {
    "path": "runtime/image.tar",
    "sha256": "<archive SHA256>",
    "image": "sha256:<image ID>",
    "port": 8080
  }
}`
const bridge = `const relay = message => parent.postMessage({ source: 'game', message }, '*')
let seat = -1, revision = -1, matchSeq = null
window.addEventListener('message', event => {
  if (event.source !== parent || event.data?.source !== 'lobby') return
  const m = event.data.message
  if (m.type === 'state' && m.meta?.protocol === 'lobby-game/1') {
    if (m.meta.matchSeq === matchSeq && m.meta.revision <= revision) return
    seat = m.meta.seat
    revision = m.meta.revision
    matchSeq = m.meta.matchSeq
    renderState(m.state, m.meta)
  }
  if (m.type === 'action-ack') onActionAck(m)
  if (m.type === 'error') showError(m.error)
})
relay({ type: 'hello' })
function submit(action, actionId = crypto.randomUUID()) {
  if (seat >= 0) relay({ type: 'action', actionId, action })
  return actionId
}`
const request = `POST /v1/evaluate
Authorization: Bearer <GAME_SERVICE_TOKEN>

{
  "protocol":"lobby-game/1", "gameId":"my-game", "engineVersion":"rules-v1",
  "operation":"apply", "seat":0, "now":1790000000000,
  "options":{"id":"room-id","gameVersion":"1.0.0","capacity":2,"players":[],"config":{}},
  "state":{"turn":0}, "action":{"type":"your-command"}
}`
const response = `{
  "protocol":"lobby-game/1", "engineVersion":"rules-v1", "capacity":2,
  "state":{"turn":1}, "changed":true,
  "views":{"0":{"private":"only player 0"},"1":{"private":"only player 1"},"*":{"public":true}},
  "meta":{"phase":"playing","inGame":true},
  "result":null
}`
const faq = computed(() => [
  [text('上架新游戏需要修改大厅代码吗？','Does adding a game require lobby code changes?'),text('符合统一协议的游戏不需要。游戏规则放在自己的服务中，包内提供运行清单和程序／镜像，上架时部署并校验服务。','No, if the game implements the common protocol. Ship its own rules service and runtime manifest; publishing deploys and verifies the service.')],
  [text('普通桌面 exe 可以直接上传就玩吗？','Can any desktop executable be uploaded?'),text('运行文件必须提供上述 HTTP 游戏服务接口。仅有图形窗口的桌面 exe 不能替代服务端接口；玩家界面仍由包内网页提供。','The executable must expose the HTTP game-service API. A GUI-only desktop executable is not a game service; the package’s web frontend remains the player interface.')],
  [text('exe 与 Docker 包怎么选？','Executable or Docker package?'),text('可执行文件必须匹配服务器系统与架构；可在一个包中提供多个平台版本。Docker 包携带 docker save 生成的镜像归档，部署环境需支持 Docker。','Executables must match the server OS and architecture; one package may contain multiple builds. Docker mode includes a docker-save archive and requires a Docker-capable deployment.')],
  [text('上传成功，为什么上架失败？','Why can publishing fail after upload?'),text('检查运行文件 SHA256、平台是否匹配、服务端口、访问密钥，以及 /v1/info 返回的协议、gameId、engineVersion。上传只保存包，上架才启动并检查服务。','Check artifact hashes, platform, service port, token, and protocol/gameId/engineVersion from /v1/info. Upload stores a package; publishing starts and probes its service.')],
  [text('为什么版本号新，画面还是旧的？','Why is the page old despite a new version?'),text('先构建前端再打包，检查 build-info.json 的摘要。不要只修改 manifest。已有房间固定版本，更新后请新建房间测试。','Build before packaging and inspect build-info.json. Editing manifest alone does not rebuild assets. Existing rooms keep their version; test a new room.')],
  [text('私密信息、计时和动画由谁负责？','Who owns secrets, time and animations?'),text('游戏服务生成按玩家裁剪的视图，处理服务器时间与规则；前端只渲染自己的视图和动画。动画不能阻塞新动作，不能向浏览器发送完整私密视图集合。','The game service handles rules, server time and per-player views. Clients render their own view and animations. Do not block actions on animation or send every private view to clients.')],
  [text('失败、重试和恢复怎么处理？','How are retries and recovery handled?'),text('游戏服务根据输入快照计算下一状态，不直接写大厅数据库。失败返回 error；大厅不会提交失败状态。重试复用 actionId；服务应能从自己版本的 state 恢复。','Compute a new state from the supplied snapshot without writing the lobby database. Return error on rejection. Failed states are not committed. Retries reuse actionId; the service must restore its versioned state.')],
  [text('为什么规则按钮没有反应？','Why does a rules dialog not open?'),text('游戏位于 iframe 内，请使用页面内弹窗，不依赖 alert、confirm 或 prompt。','Use in-page dialogs in the iframe instead of alert, confirm or prompt.')],
])
</script>

<template>
  <section class="guide-view">
    <h1>{{ t('developer.guideTitle') }}</h1>
    <article class="panel"><h2>{{ text('独立游戏接入','Independent game integration') }}</h2><p>{{ text('每个游戏独立维护前端和规则服务。大厅通过 lobby-game/1 协议调用服务；符合协议的新游戏上架，不需要改大厅代码或重新编译大厅。','Each game owns its frontend and rules service. The lobby calls it through lobby-game/1; adding a compatible game does not require changing or rebuilding the lobby.') }}</p><p>{{ text('开发者交付一个 zip：网页资源、manifest 和独立可执行文件或 Docker 镜像归档。只上传前端属于旧中继兼容方式，不具备这里描述的服务端规则能力。','Deliver a zip containing web assets, manifest and an executable or Docker archive. Frontend-only packages use the legacy relay path, not the service-authoritative integration described here.') }}</p></article>
    <article class="panel"><h2>{{ text('游戏包与运行清单','Package and runtime manifest') }}</h2><pre>{{ layout }}</pre><p>{{ text('入口和 manifest 放在 zip 根目录；网页使用相对资源路径。runtime/ 用于服务端运行文件，不会作为公开网页资源提供。以下摘要是占位值，实际打包时必须计算真实 SHA256。','Place entry and manifest at the zip root and use relative asset URLs. runtime/ contains private server files, not public web assets. Replace the digest placeholders below with actual SHA256 values.') }}</p><pre>{{ manifest }}</pre><p>{{ text('Docker 模式的 runtime 写法：','Docker runtime declaration:') }}</p><pre>{{ docker }}</pre><p>{{ text('可选 runtime.files 声明服务所需的附加文件，每项包含 path 和 sha256。已部署服务可使用 kind: external，由管理员配置 URL 和密钥。密钥不要写入网页或游戏 manifest。','Optional runtime.files declares additional service files with path and sha256. An already-deployed service may use kind: external with an administrator-configured URL and token. Keep tokens out of web assets and manifest.') }}</p></article>
    <article class="panel"><h2>{{ text('游戏服务接口','Game service API') }}</h2><p>{{ text('启动环境提供 GAME_SERVICE_HOST、GAME_SERVICE_PORT、GAME_SERVICE_TOKEN。监听指定地址，所有接口校验 Bearer 密钥。GET /v1/info 返回 protocol、gameId、engineVersion。','The launcher supplies GAME_SERVICE_HOST, GAME_SERVICE_PORT and GAME_SERVICE_TOKEN. Bind the supplied address and require the bearer token. GET /v1/info returns protocol, gameId and engineVersion.') }}</p><pre>{{ request }}</pre><pre>{{ response }}</pre><ul><li>{{ text('operation 支持 create、apply、tick、view。state 是游戏自己的 JSON 快照；大厅只负责保存和传回，不理解其中规则。','Operations are create, apply, tick and view. State is the game’s own JSON snapshot; the lobby stores and returns it without interpreting game rules.') }}</li><li>{{ text('views 使用引擎席位下标作为键，* 是公共观战视图，每个值必须为 JSON 对象。大厅只向各连接发送对应的一个视图。','Views are JSON objects keyed by engine seat index, with * for spectators. Each connection receives only its own view.') }}</li><li>{{ text('结束时在 result 返回 winnerSeat、winnerName、turnCount 和 players 等结果，玩家行包含 seat、nickname、outcome、finalScore。由大厅统一记录战绩，前端不发送 game-over。','On completion return result fields such as winnerSeat, winnerName, turnCount and players; player rows contain seat, nickname, outcome and finalScore. The lobby records results; clients do not submit game-over.') }}</li><li>{{ text('错误返回 error 字符串；changed 表示计时是否推进。engineVersion 必须与清单一致，变更不兼容快照格式时使用新的引擎版本。','Return an error string for rejection and changed for timer progress. Engine version must match the manifest; change it when snapshot compatibility changes.') }}</li></ul><p>{{ text('提供 Go SDK 与 counter 示例供参考；现有三个游戏的 service/ 含独立 Go 模块和固定 vendor 依赖，可作为模板。部署只需要构建好的服务，不需要大厅源码。','A Go SDK and counter example are provided. The three game projects include independent service/ modules with vendored dependencies as templates. Deployment needs the compiled service, not lobby source code.') }}</p></article>
    <article class="panel"><h2>{{ text('网页通信','Frontend bridge') }}</h2><pre>{{ bridge }}</pre><p>{{ text('renderState、onActionAck、showError 由游戏实现。使用 meta.seat，勿根据姓名或 URL 参数决定权限。action 结构由自己的游戏服务定义；新动作生成新 ID，重试复用原 ID。旧浏览器需提供 crypto.randomUUID 等 API 的兼容。','Implement renderState, onActionAck and showError. Use meta.seat; do not authorize actions from names or URL parameters. Your service defines action payloads. Generate IDs for new actions and reuse them for retries; provide browser API compatibility where needed.') }}</p><p>{{ text('使用服务器提供的玩家显示名与头像 URL，正确支持观战、重连和重复帧。','Use server-provided names and avatar URLs and support spectators, reconnects and duplicate frames.') }}</p></article>
    <article class="panel"><h2>{{ text('打包与上架','Build and publish') }}</h2><pre>npm ci
python scripts/pack-lobby.py --runtime executable

# Docker archive package
python scripts/pack-lobby.py --runtime docker</pre><p>{{ text('以上为现有游戏模板的命令，会先构建前端，再构建服务，并写入运行清单和摘要。自行实现项目也可使用自己的构建工具，只要产物符合协议与包格式。','These template commands build the frontend and service, then write runtime metadata and hashes. Other projects may use any build tools that produce the same protocol and package format.') }}</p><ol><li>{{ text('确认 gameId 唯一，填写版本、模式、人数和配置范围，测试规则、私密视图与恢复。','Choose a unique gameId and declare version, modes, players and configuration; test rules, privacy and recovery.') }}</li><li>{{ text('以开发者身份在管理页上传 zip，等待超级管理员上架。运行清单完整时，上架自动部署并校验；外部服务可在版本的“运行服务”中配置。','Upload the zip with developer privileges for super-admin publishing. Complete packages deploy and validate on publish; external services can be configured under the version’s runtime settings.') }}</li><li>{{ text('上架后新建房间进行多人验证。更新使用新版本号；已有对局固定前端和引擎版本，不覆盖其运行包。','Create a new room and validate multiplayer. Updates use new version numbers; existing matches keep their frontend and engine version.') }}</li></ol></article>
    <article class="panel"><h2>Q&amp;A</h2><details v-for="[q,a] in faq" :key="q"><summary>{{ q }}</summary><p>{{ a }}</p></details></article>
  </section>
</template>
<style scoped>
.guide-view { min-width:0; overflow-wrap:anywhere; }.guide-view p,.guide-view li { line-height:1.8; }.guide-view pre { white-space:pre-wrap; overflow-wrap:anywhere; font-size:12px; line-height:1.65; }.guide-view details { padding:12px 0; border-top:1px solid var(--line); }.guide-view summary { cursor:pointer; font-weight:600; }
</style>
