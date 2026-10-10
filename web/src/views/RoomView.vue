<script setup lang="ts">
import UserAvatar from '../components/UserAvatar.vue'
import InviteFriends from '../components/InviteFriends.vue'
import RoomSettings from '../components/RoomSettings.vue'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useLobbyStore, friendsApi, type FriendRelation, type RoomPlayer, type RoomSummary } from '../stores/lobby'
import { useAuthStore } from '../stores/auth'
import { useUiStore } from '../stores/ui'
import { RelayClient, type RelayMember, type RelayMessage } from '../services/relay'
import { describeError } from '../i18n'
import { RequestFailed } from '../services/api'
import ConfirmDialog from '../components/ConfirmDialog.vue'

const lobby = useLobbyStore()
const auth = useAuthStore()
const inviting = ref(false)
const editingSettings = ref(false)
const ui = useUiStore()
const route = useRoute()
const router = useRouter()
const { t, locale } = useI18n()

const roomId = route.params.roomId as string
const room = ref<RoomSummary | null>(null)
const members = ref<RelayMember[]>([])
const chat = ref<{ who: string; text: string; mine: boolean }[]>([])
const chatDraft = ref('')
const connection = ref<'connecting' | 'online' | 'offline'>('connecting')
const hostOffline = ref(false)
const settled = ref(false)
const confirming = ref<'destroy' | 'leave' | null>(null)
const stage = ref<HTMLIFrameElement | null>(null)

const relay = new RelayClient()
let unsubscribe: (() => void) | null = null
let poller = 0
let rosterTimer: number | null = null

// The server resolves the caller's seat; matching on names client-side would
// break as soon as two players share a nickname.
const mySeat = computed(() => room.value?.viewer.seat ?? -1)

const isOwner = computed(() => room.value?.viewer.isOwner === true)
const playing = computed(() => room.value?.status === 'playing')
const finished = computed(() => room.value?.status === 'finished')
const currentMode = computed(() => room.value?.modes?.find(mode => mode.id === room.value?.mode))

// The game itself is loaded in an iframe: game packages are static front-end
// bundles, so the lobby never runs game code in its own context.
const stageUrl = computed(() => {
  if (!room.value?.entryUrl) return ''
  const parameters = new URLSearchParams({
    lobby: '1',
    room: room.value.id,
    roomName: room.value.name,
    seat: String(mySeat.value),
    mode: room.value.mode,
    locale: locale.value,
    name: auth.viewer?.nickname || '',
    config: JSON.stringify(room.value.config || {}),
  })
  // 游戏包含服务器引擎时启用服务器权威（前端瘦客户端模式）
  if (room.value.serverEngine) parameters.set('server', '1')
  return `${room.value.entryUrl}?${parameters.toString()}`
})

const missingPlayers = computed(() => {
  if (!room.value) return 0
  return Math.max(0, (currentMode.value?.minPlayers || 2) - room.value.currentPlayers)
})

async function refresh() {
  try {
    room.value = await lobby.loadRoom(roomId)
    if (room.value.status === 'destroyed') {
      ui.notify(t('errors.room_closed'))
      await router.push({ name: 'game', params: { gameId: room.value.gameId } })
    }
  } catch (error) {
    if (room.value && (!(error instanceof RequestFailed) || error.status >= 500)) return
    ui.notify(describeError(error))
    await router.push({ name: 'lobby' })
  }
}

function forwardToStage(message: RelayMessage) {
  // Look the frame up in the DOM every time: the Vue ref can lag behind a
  // re-created iframe element, and a stale contentWindow silently swallows
  // postMessage. The payload must also be a plain copy — Vue's reactive
  // proxies are not structured-cloneable and postMessage would throw.
  const el = document.getElementById('stage-iframe') as HTMLIFrameElement | null
  if (!el?.contentWindow) return
  const plain = JSON.parse(JSON.stringify(message)) as RelayMessage
  el.contentWindow.postMessage({ source: 'lobby', message: plain }, '*')
}

function sendRosterSnapshot() {
  if (!members.value.length) return
  forwardToStage({
    type: 'members',
    members: members.value,
    hostSeat: members.value.find((member) => member.isHost)?.seat ?? 0,
  })
}

function handleRelay(message: RelayMessage) {
  switch (message.type) {
    case 'room-settings-updated':
      void refresh()
      return
    case 'relay-open':
      connection.value = 'online'
      relay.send({ type: 'hello' })
      return
    case 'relay-closed':
      connection.value = 'offline'
      return
    case 'welcome':
    case 'members':
      console.log('[lobby-debug] relay frame', message.type, 'members:', message.members?.length)
      if (message.members) {
        members.value = message.members
        void refresh()
        hostOffline.value = !room.value?.serverEngine && !message.members.some((member) => member.isHost)
        // The game inside the iframe needs the roster to enable its own
        // start button; the relay only broadcasts to the lobby socket.
        forwardToStage({
          type: 'members',
          members: message.members,
          hostSeat: message.members.find((member) => member.isHost)?.seat ?? 0,
        })
      }
      return
    case 'host-left':
      if (room.value?.serverEngine) return
      hostOffline.value = true
      ui.notify(message.note || t('room.hostOffline'))
      return
    case 'note':
      if (message.note) ui.notify(message.note)
      void refresh()
      return
    case 'chat': {
      const payload = message.payload as { text?: string } | undefined
      if (payload?.text) {
        chat.value.push({
          who: message.name || '',
          text: payload.text,
          mine: message.seat === mySeat.value,
        })
        if (chat.value.length > 80) chat.value.shift()
      }
      return
    }
    case 'error':
      ui.notify(describeError({ code: message.code, message: message.error }))
      forwardToStage(message)
      return
    case 'recorded':
      settled.value = true
      ui.notify(auth.isGuest ? t('room.guestNotRecorded') : t('room.settled'))
      void refresh()
      return
    case 'closed':
      ui.notify(message.note || t('errors.room_closed'))
      void router.push({ name: 'lobby' })
      return
    default:
      break
  }

  // Everything the lobby does not own is forwarded into the game frame.
  forwardToStage(message)
}

// The game frame talks to the relay through the lobby, so a game never needs
// its own credentials or socket.
function handleFrameMessage(event: MessageEvent) {
  const el = document.getElementById('stage-iframe') as HTMLIFrameElement | null
  if (event.source !== el?.contentWindow) return
  const data = event.data as { source?: string; message?: RelayMessage } | undefined
  if (!data || data.source !== 'game' || !data.message) return
  if (data.message.type === 'restart') { void restart(data.message.start === true); return }
  if (data.message.type === 'close-room') { void destroy(); return }
  if (data.message.type === 'leave') {
    void leave()
    return
  }
  relay.send(data.message)
}

onMounted(async () => {
  await refresh()
  unsubscribe = relay.on(handleRelay)
  relay.connect(roomId)
  window.addEventListener('message', handleFrameMessage)
  poller = window.setInterval(refresh, 15000)
  // The game inside the iframe needs the roster (seat, host, spectators) to
  // enable its own start flow. Deliver it continuously: a one-shot snapshot
  // races the iframe's module bootstrap and is easy to miss.
  rosterTimer = window.setInterval(sendRosterSnapshot, 2500)
})

onUnmounted(() => {
  unsubscribe?.()
  relay.disconnect()
  window.removeEventListener('message', handleFrameMessage)
  window.clearInterval(poller)
  if (rosterTimer !== null) window.clearInterval(rosterTimer)
})

function sendChat() {
  const text = chatDraft.value.trim()
  if (!text) return
  if (relay.send({ type: 'chat', payload: { text } })) chatDraft.value = ''
}

async function start() {
  try {
    room.value = await lobby.startRoom(roomId)
    settled.value = false
  } catch (error) {
    ui.notify(describeError(error))
  }
}

async function restart(autoStart = false) {
  try {
    room.value = await lobby.restartRoom(roomId)
    settled.value = false
    if (autoStart) await start()
  } catch (error) {
    ui.notify(describeError(error))
  }
}

async function leave() {
  try {
    await lobby.leaveRoom(roomId)
  } catch {
    // Leaving is best-effort; the relay drop already frees the seat.
  }
  await router.push({ name: 'game', params: { gameId: room.value?.gameId } })
}

async function destroy() {
  try {
    await lobby.destroyRoom(roomId)
    ui.notify(t('room.destroy'))
    await router.push({ name: 'game', params: { gameId: room.value?.gameId } })
  } catch (error) {
    ui.notify(describeError(error))
  }
}

async function copyCode() {
  if (!room.value) return
  try {
    await navigator.clipboard.writeText(room.value.code)
    ui.notify(t('common.copied'))
  } catch {
    ui.notify(room.value.code)
  }
}

// 沉浸式观战：对局中把舞台拉满视口高度，并提供一键全屏。
function toggleFullscreen() {
  const box = document.getElementById('stage-iframe')?.parentElement
  if (!box) return
  if (document.fullscreenElement) {
    void document.exitFullscreen()
  } else {
    void box.requestFullscreen?.()
  }
}

// ---- 好友：点击座位牌弹出玩家菜单 ----
interface PlayerMenuState {
  player: RoomPlayer
  relation: FriendRelation
  busy: boolean
  draft: string
}
const playerMenu = ref<PlayerMenuState | null>(null)

async function openPlayerMenu(player: RoomPlayer) {
  if (player.occupantKey === (room.value?.viewer.occupantKey ?? '')) return
  if (auth.isGuest) {
    ui.notify(t('room.friendsGuestOnly'))
    return
  }
  if (player.isGuest || !player.userId) {
    ui.notify(t('room.friendsGuestOnly'))
    return
  }
  try {
    const { relation } = await friendsApi.relation(player.userId)
    playerMenu.value = { player, relation, busy: false, draft: '' }
  } catch (error) {
    ui.notify(describeError(error))
  }
}

function menuTargetID(): number {
  return playerMenu.value?.player.userId ?? 0
}

async function runFriendAction(action: (id: number) => Promise<unknown>, next?: FriendRelation) {
  const menu = playerMenu.value
  if (!menu) return
  menu.busy = true
  try {
    await action(menuTargetID())
    if (next) menu.relation = next
    ui.notify(t('room.friendsDone'))
  } catch (error) {
    ui.notify(describeError(error))
  } finally {
    menu.busy = false
  }
}

async function sendPrivateMessage() {
  const menu = playerMenu.value
  if (!menu || !menu.draft.trim()) return
  menu.busy = true
  try {
    await friendsApi.message(menuTargetID(), menu.draft.trim())
    menu.draft = ''
    ui.notify(t('room.messageSent'))
  } catch (error) {
    ui.notify(describeError(error))
  } finally {
    menu.busy = false
  }
}
</script>

<template>
  <section v-if="!room" class="spinner" />
  <section v-else>
    <div class="row between">
      <div>
        <h1 style="margin-bottom: 4px">{{ room.name }}</h1>
        <p class="room-game-name">{{ locale === 'en' ? room.gameNameEn || room.gameName || room.gameId : room.gameName || room.gameId }}</p>
        <p class="muted">
          {{ t('room.code') }}
          <button class="small quiet room-code" @click="copyCode">{{ room.code }}</button>
          · {{ room.currentPlayers }}/{{ room.maxPlayers }}
          · <span :class="connection === 'online' ? '' : 'muted'">{{
            connection === 'online' ? t('room.connected') : t('room.reconnecting')
          }}</span>
        </p>
      </div>
      <button class="small quiet" @click="leave">{{ t('room.leave') }}</button>
    </div>

    <div v-if="hostOffline && playing" class="banner">{{ t('room.hostOffline') }}</div>
    <div v-if="auth.isGuest" class="banner">{{ t('room.guestNotRecorded') }}</div>

    <div class="panel room-settings-summary">
      <div class="row between"><div><strong>{{ t('room.settings') }}</strong><p>{{ locale === 'en' ? currentMode?.nameEn || currentMode?.name || room.mode : currentMode?.name || room.mode }} · {{ room.maxPlayers }} {{ t('common.players') }}</p></div><button v-if="isOwner && (room.status === 'waiting' || finished)" class="small" @click="editingSettings = true">{{ t('room.editSettings') }}</button></div>
      <details v-if="Object.keys(currentMode?.configSchema || {}).length"><summary>{{ t('room.ruleOptions') }}</summary><p v-for="(field,key) in currentMode?.configSchema || {}" :key="key" class="muted">{{ locale === 'en' ? field.labelEn || field.label || key : field.label || key }}：{{ typeof room.config[key] === 'boolean' ? t(room.config[key] ? 'room.optionOn' : 'room.optionOff') : room.config[key] }}</p></details>
      <p v-if="playing" class="muted">{{ t('room.settingsAfterMatch') }}</p>
    </div>
    <RoomSettings v-if="editingSettings" :room="room" @close="editingSettings = false" @saved="value => { room = value; editingSettings = false }" />

    <div class="room-layout" :class="{ immersive: playing || finished }">
      <div>
        <div class="stage">
          <iframe
            v-if="playing || finished"
            ref="stage"
            :src="stageUrl"
            :title="room.name"
            allow="autoplay; fullscreen"
            sandbox="allow-scripts allow-same-origin allow-forms allow-popups allow-downloads"
            id="stage-iframe"
            @load="sendRosterSnapshot"
          />
          <button v-if="playing || finished" class="fullscreen-toggle" :title="t('room.fullscreen')" @click="toggleFullscreen">⛶</button>
          <div v-if="!playing && !finished" class="stage-overlay">
            <p>{{ isOwner ? t('room.start') : t('room.waitingForOwner') }}</p>
            <p v-if="missingPlayers > 0" class="muted">
              {{ t('room.needMorePlayers', { count: missingPlayers }) }}
            </p>
            <button v-if="room.viewer.canStart" class="primary" :disabled="missingPlayers > 0" @click="start">
              {{ t('room.start') }}
            </button>
          </div>
        </div>

        <div class="row" style="margin-top: 12px">
          <button v-if="finished && room.viewer.canRestart" class="primary" @click="restart()">
            {{ t('room.restart') }}
          </button>
          <button v-if="room.viewer.canStart && !playing && !finished" class="primary" :disabled="missingPlayers > 0" @click="start">
            {{ t('room.start') }}
          </button>
          <button v-if="auth.isRegistered && room.status === 'waiting' && room.players.some(p => p.occupantKey === room!.viewer.occupantKey && !p.isSpectator)" @click="inviting = true">{{ t('social.invite') }}</button>
          <button class="quiet" @click="confirming = 'leave'">{{ t('room.leave') }}</button>
          <button v-if="room.viewer.canDestroy" class="danger" @click="confirming = 'destroy'">
            {{ t('room.destroy') }}
          </button>
        </div>
      </div>

      <aside>
        <div class="panel panel-raised">
          <span class="eyebrow">{{ t('room.seat') }}</span>
          <div class="seat-list">
            <span
              v-for="player in room.players"
              :key="player.seatIndex"
              class="seat-chip"
              :class="{
                host: player.isOwner,
                spectator: player.isSpectator,
                offline: player.status === 'disconnected',
                clickable: player.occupantKey !== room.viewer.occupantKey && !player.isGuest,
              }"
              @click="openPlayerMenu(player)"
            >
              <UserAvatar :src="player.avatar" :name="player.name" :size="32" />
              <template v-if="player.isSpectator">{{ t('room.spectator') }}</template>
              <template v-else>P{{ player.seatIndex + 1 }}</template>
              {{ player.name }}
              <template v-if="player.isOwner"> · {{ t('room.owner') }}</template>
            </span>
          </div>
          <p v-if="!auth.isGuest" class="muted" style="font-size: 11px; margin-top: 8px">{{ t('room.seatHint') }}</p>
        </div>

        <div class="panel panel-raised">
          <span class="eyebrow">{{ t('room.chat') }}</span>
          <div class="chat-log">
            <p v-if="!chat.length" class="muted">{{ t('common.empty') }}</p>
            <p v-for="(line, index) in chat" :key="index" class="chat-line" :class="{ mine: line.mine }">
              <span class="who">{{ line.who }}：</span><span class="chat-text">{{ line.text }}</span>
            </p>
          </div>
          <div class="chat-row">
            <input v-model="chatDraft" :placeholder="t('room.chatPlaceholder')" maxlength="160" @keyup.enter="sendChat" />
            <button class="small" @click="sendChat">{{ t('room.send') }}</button>
          </div>
        </div>
      </aside>
    </div>

    <InviteFriends v-if="inviting && room.status === 'waiting'" :room-id="roomId" @close="inviting = false" />
    <div v-if="playerMenu" class="modal-backdrop" @click.self="playerMenu = null">
      <section class="modal player-menu">
        <div class="modal-toolbar">
          <strong>{{ playerMenu.player.name }}</strong>
          <button class="small quiet" @click="playerMenu = null">{{ t('common.close') }}</button>
        </div>
        <div class="player-menu-actions">
          <template v-if="playerMenu.relation === 'none'">
            <button class="primary" :disabled="playerMenu.busy" @click="runFriendAction(friendsApi.request, 'pending_out')">
              {{ t('room.addFriend') }}
            </button>
          </template>
          <template v-else-if="playerMenu.relation === 'pending_out'">
            <p class="muted">{{ t('room.friendPendingOut') }}</p>
          </template>
          <template v-else-if="playerMenu.relation === 'pending_in'">
            <button class="primary" :disabled="playerMenu.busy" @click="runFriendAction(friendsApi.accept, 'accepted')">
              {{ t('room.friendAccept') }}
            </button>
            <button class="quiet" :disabled="playerMenu.busy" @click="runFriendAction(friendsApi.decline, 'none')">
              {{ t('room.friendDecline') }}
            </button>
          </template>
          <template v-else>
            <p class="muted">{{ t('room.alreadyFriends') }}</p>
            <button class="danger small" :disabled="playerMenu.busy" @click="runFriendAction(friendsApi.remove, 'none')">
              {{ t('room.removeFriend') }}
            </button>
          </template>
        </div>
        <div v-if="playerMenu.relation === 'accepted'" class="player-menu-message">
          <textarea v-model="playerMenu.draft" rows="3" maxlength="2000" :placeholder="t('room.messagePlaceholder')" />
          <button class="primary" :disabled="playerMenu.busy || !playerMenu.draft.trim()" @click="sendPrivateMessage">
            {{ t('room.sendMessage') }}
          </button>
        </div>
      </section>
    </div>

    <ConfirmDialog
      :open="confirming !== null"
      :title="confirming === 'destroy' ? t('room.destroy') : t('room.leave')"
      :danger="confirming === 'destroy'"
      @cancel="confirming = null"
      @confirm="
        () => {
          const action = confirming
          confirming = null
          if (action === 'destroy') destroy()
          else leave()
        }
      "
    />
  </section>
</template>
