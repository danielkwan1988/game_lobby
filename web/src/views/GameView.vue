<script setup lang="ts">
import PasswordInput from '../components/PasswordInput.vue'
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useLobbyStore, type GameMode, type RoomSummary } from '../stores/lobby'
import { useAuthStore } from '../stores/auth'
import { useUiStore } from '../stores/ui'
import { describeError } from '../i18n'

const lobby = useLobbyStore()
const auth = useAuthStore()
const ui = useUiStore()
const route = useRoute()
const router = useRouter()
const { locale, t } = useI18n()

const gameId = route.params.gameId as string
const loading = ref(true)
const creating = ref(false)
const joinCode = ref('')
const passwordPrompt = ref<RoomSummary | null>(null)
const promptPassword = ref('')
let poller = 0

const form = reactive({
  mode: '',
  name: '',
  password: '',
  maxPlayers: 0,
  config: {} as Record<string, unknown>,
})

const modes = computed<GameMode[]>(() => lobby.detail?.modes || [])
const activeMode = computed(() => modes.value.find((mode) => mode.id === form.mode) || null)

const seatChoices = computed(() => {
  const mode = activeMode.value
  if (!mode) return []
  const lowest = mode.minPlayers || mode.maxPlayers
  const options: number[] = []
  for (let seats = lowest; seats <= mode.maxPlayers; seats += 1) options.push(seats)
  return options
})

// The form is generated from the game's declared schema, so the lobby needs no
// knowledge of any specific game.
function resetConfig() {
  const mode = activeMode.value
  form.config = {}
  if (!mode?.configSchema) return
  for (const [key, field] of Object.entries(mode.configSchema)) {
    if (field.default !== undefined) form.config[key] = field.default
    else if (field.type === 'boolean') form.config[key] = false
    else if (field.type === 'enum' && field.values?.length) form.config[key] = field.values[0]
    else if (field.type === 'number') form.config[key] = field.min ?? 0
    else form.config[key] = ''
  }
}

watch(
  () => form.mode,
  () => {
    const mode = activeMode.value
    form.maxPlayers = mode?.maxPlayers || 0
    resetConfig()
  },
)

function fieldLabel(key: string): string {
  const field = activeMode.value?.configSchema?.[key]
  if (!field) return key
  if (locale.value === 'en' && field.labelEn) return field.labelEn
  return field.label || key
}

function modeLabel(mode: GameMode): string {
  if (locale.value === 'en' && mode.nameEn) return mode.nameEn
  return mode.name
}

async function reload() {
  try {
    await lobby.loadGame(gameId, locale.value)
    if (!form.mode && modes.value.length) form.mode = modes.value[0].id
    await lobby.loadRooms(gameId)
    if (auth.signedIn) await lobby.loadMyRooms()
  } catch (error) {
    ui.notify(describeError(error))
  } finally {
    loading.value = false
  }
}

onMounted(async () => {
  await reload()
  // Rooms change often, so refresh the list on a timer as well as on demand.
  poller = window.setInterval(() => lobby.loadRooms(gameId).catch(() => undefined), 10000)
})
onUnmounted(() => window.clearInterval(poller))
watch(locale, reload)

async function ensureIdentity(): Promise<boolean> {
  if (auth.signedIn) return true
  try {
    await auth.enterAsGuest()
    ui.notify(t('guest.banner'))
    return true
  } catch (error) {
    ui.notify(describeError(error))
    return false
  }
}

async function createRoom() {
  if (!(await ensureIdentity())) return
  creating.value = true
  try {
    const room = await lobby.createRoom({
      gameId,
      mode: form.mode,
      name: form.name || undefined,
      password: form.password || undefined,
      maxPlayers: form.maxPlayers || undefined,
      config: form.config,
    })
    await router.push({ name: 'room', params: { roomId: room.id } })
  } catch (error) {
    ui.notify(describeError(error))
  } finally {
    creating.value = false
  }
}

async function join(room: RoomSummary) {
  if (!(await ensureIdentity())) return
  if (room.hasPassword && !room.viewer.isSeated) {
    passwordPrompt.value = room
    promptPassword.value = ''
    return
  }
  await performJoin(room, '')
}

async function performJoin(room: RoomSummary, password: string) {
  try {
    await lobby.joinRoom(room.id, password)
    passwordPrompt.value = null
    await router.push({ name: 'room', params: { roomId: room.id } })
  } catch (error) {
    ui.notify(describeError(error))
  }
}

async function joinByCode() {
  const code = joinCode.value.trim()
  if (!code) return
  if (!(await ensureIdentity())) return
  try {
    const room = await lobby.findByCode(code)
    await join(room)
  } catch (error) {
    ui.notify(describeError(error))
  }
}

async function destroyRoom(room: RoomSummary) {
  try {
    await lobby.destroyRoom(room.id)
    ui.notify(t('game.destroy'))
    await reload()
  } catch (error) {
    ui.notify(describeError(error))
  }
}

function statusLabel(room: RoomSummary): string {
  if (room.status === 'playing') return t('game.playing')
  if (room.status === 'finished') return t('game.finished')
  return t('game.waiting')
}

function expiringSoon(room: RoomSummary): boolean {
  if (!room.expiresAt || room.status !== 'waiting') return false
  return new Date(room.expiresAt).getTime() - Date.now() < 2 * 3600 * 1000
}
</script>

<template>
  <section v-if="loading" class="spinner" />
  <section v-else-if="lobby.detail">
    <div class="row between">
      <h1>{{ lobby.detail.name }}</h1>
      <RouterLink :to="{ name: 'lobby' }"><button class="small quiet">{{ t('common.back') }}</button></RouterLink>
    </div>
    <p class="muted">
      {{ t('game.version') }} {{ lobby.detail.version || '-' }} ·
      {{ lobby.detail.minPlayers }}-{{ lobby.detail.maxPlayers }} {{ t('common.players') }} ·
      {{ t('lobby.playCount', { count: lobby.detail.playCount }) }}
    </p>
    <p v-if="lobby.detail.description">{{ lobby.detail.description }}</p>

    <div class="panel">
      <h2>{{ t('game.createRoom') }}</h2>
      <label class="field">
        <span>{{ t('game.modeLabel') }}</span>
        <select v-model="form.mode">
          <option v-for="mode in modes" :key="mode.id" :value="mode.id">
            {{ modeLabel(mode) }} · {{ mode.minPlayers }}-{{ mode.maxPlayers }} {{ t('common.players') }}
          </option>
        </select>
      </label>

      <div class="field-row">
        <label class="field">
          <span>{{ t('game.seats') }}</span>
          <select v-model.number="form.maxPlayers">
            <option v-for="seats in seatChoices" :key="seats" :value="seats">
              {{ seats }} {{ t('common.players') }}
            </option>
          </select>
        </label>
        <label class="field">
          <span>{{ t('game.roomName') }} ({{ t('common.optional') }})</span>
          <input v-model="form.name" maxlength="40" />
        </label>
      </div>

      <template v-for="(field, key) in activeMode?.configSchema || {}" :key="key">
        <label class="field">
          <span>{{ fieldLabel(key as string) }}</span>
          <select v-if="field.type === 'enum'" v-model="form.config[key as string]">
            <option v-for="option in field.values" :key="String(option)" :value="option">{{ option }}</option>
          </select>
          <select v-else-if="field.type === 'boolean'" v-model="form.config[key as string]">
            <option :value="false">{{ t('common.cancel') }}</option>
            <option :value="true">{{ t('common.confirm') }}</option>
          </select>
          <input
            v-else-if="field.type === 'number'"
            v-model.number="form.config[key as string]"
            type="number"
            :min="field.min"
            :max="field.max"
            :step="field.step || 1"
          />
          <input v-else v-model="form.config[key as string]" :maxlength="field.maxLength || 60" />
        </label>
      </template>

      <label class="field">
        <span>{{ t('game.roomPassword') }} ({{ t('common.optional') }})</span>
        <PasswordInput v-model="form.password" autocomplete="off" />
        <span class="muted">{{ t('game.passwordHint') }}</span>
      </label>

      <button class="primary wide" :disabled="creating || !form.mode" @click="createRoom">
        {{ t('game.createAction') }}
      </button>
    </div>

    <div class="panel">
      <h2>{{ t('game.joinByCode') }}</h2>
      <div class="chat-row">
        <input v-model="joinCode" :placeholder="t('game.codePlaceholder')" maxlength="6" @keyup.enter="joinByCode" />
        <button @click="joinByCode">{{ t('game.join') }}</button>
      </div>
    </div>

    <div class="row between">
      <h2>{{ t('game.roomList') }}</h2>
      <button class="small quiet" @click="reload">{{ t('common.refresh') }}</button>
    </div>

    <p v-if="!lobby.rooms.length" class="muted center">{{ t('game.noRooms') }}</p>
    <div v-else class="room-grid">
      <article v-for="room in lobby.rooms" :key="room.id" class="room-card">
        <header>
          <span class="room-code">{{ room.code }}</span>
          <span class="row" style="gap: 4px">
            <span class="tag" :class="room.status">{{ statusLabel(room) }}</span>
            <span v-if="room.hasPassword" class="tag locked">{{ t('game.locked') }}</span>
            <span v-if="expiringSoon(room)" class="tag expiring">{{ t('game.expiringSoon') }}</span>
          </span>
        </header>
        <strong>{{ room.name }}</strong>
        <p class="muted">
          {{ t('room.owner') }}: {{ room.ownerName }}<template v-if="room.ownerIsGuest"> ({{ t('guest.nickname') }})</template>
        </p>
        <div class="seat-list">
          <span
            v-for="player in room.players.filter((entry) => !entry.isSpectator)"
            :key="player.seatIndex"
            class="seat-chip"
            :class="{ host: player.isOwner, offline: player.status === 'disconnected' }"
          >
            P{{ player.seatIndex + 1 }} {{ player.name }}
          </span>
        </div>
        <div class="row between">
          <span class="muted">{{ room.currentPlayers }}/{{ room.maxPlayers }}</span>
          <span class="row" style="gap: 6px">
            <button
              class="small"
              :disabled="room.status === 'destroyed'"
              @click="join(room)"
            >
              {{ room.viewer.isOwner ? t('game.rejoin') : room.viewer.isSeated ? t('game.rejoin') : room.currentPlayers >= room.maxPlayers ? t('game.spectate') : t('game.join') }}
            </button>
            <button v-if="room.viewer.canDestroy" class="small danger" @click="destroyRoom(room)">
              {{ t('game.destroy') }}
            </button>
          </span>
        </div>
      </article>
    </div>

    <div v-if="passwordPrompt" class="modal-backdrop" @click.self="passwordPrompt = null">
      <div class="modal">
        <h2>{{ t('game.passwordPrompt') }}</h2>
        <label class="field">
          <span>{{ t('game.roomPassword') }}</span>
          <PasswordInput
            v-model="promptPassword"
            autocomplete="off"
            @keyup.enter="performJoin(passwordPrompt, promptPassword)"
          />
        </label>
        <div class="modal-actions">
          <button class="quiet" @click="passwordPrompt = null">{{ t('common.cancel') }}</button>
          <button class="primary" @click="performJoin(passwordPrompt, promptPassword)">{{ t('game.join') }}</button>
        </div>
      </div>
    </div>
  </section>
</template>
