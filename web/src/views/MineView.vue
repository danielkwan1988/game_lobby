<script setup lang="ts">
import PasswordInput from '../components/PasswordInput.vue'
import { onMounted, ref } from 'vue'
import { RouterLink } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '../stores/auth'
import { useLobbyStore } from '../stores/lobby'
import { useUiStore } from '../stores/ui'
import { describeError } from '../i18n'
import { api } from '../services/api'
import AvatarPicker from '../components/AvatarPicker.vue'
import UserAvatar from '../components/UserAvatar.vue'

const auth = useAuthStore()
const lobby = useLobbyStore()
const ui = useUiStore()
const { t, locale } = useI18n()

const nickname = ref(auth.viewer?.nickname || '')
const avatar = ref(auth.viewer?.avatar || '')
const currentPassword = ref('')
const newPassword = ref('')
const busy = ref(false)
const wechatBusy = ref(false)

onMounted(async () => {
  if (window.location.hash.includes('wx-bound=1')) {
    ui.notify(t('auth.wechatBoundDone'))
    history.replaceState(null, '', window.location.pathname + window.location.search)
  }
  try {
    await lobby.loadMyRooms()
  } catch (error) {
    ui.notify(describeError(error))
  }
})

async function saveNickname() {
  busy.value = true
  try {
    await auth.updateProfile({ nickname: nickname.value, avatarUrl: avatar.value })
    ui.notify(t('common.save'))
  } catch (error) {
    ui.notify(describeError(error))
  } finally {
    busy.value = false
  }
}

async function savePassword() {
  busy.value = true
  try {
    await auth.changePassword(currentPassword.value, newPassword.value)
    currentPassword.value = ''
    newPassword.value = ''
    ui.notify(t('auth.passwordChanged'))
  } catch (error) {
    ui.notify(describeError(error))
  } finally {
    busy.value = false
  }
}

async function destroyRoom(roomId: string) {
  try {
    await lobby.destroyRoom(roomId)
    await lobby.loadMyRooms()
  } catch (error) {
    ui.notify(describeError(error))
  }
}

// 绑定微信：请求授权跳转地址后整页跳微信（已登录即绑定模式）。
async function bindWeChat() {
  wechatBusy.value = true
  try {
    const response = await api.get<{ url: string }>('/api/auth/wechat/redirect')
    window.location.href = response.url
  } catch (error) {
    ui.notify(describeError(error))
    wechatBusy.value = false
  }
}

async function unbindWeChat() {
  wechatBusy.value = true
  try {
    await api.post('/api/auth/unbind-wechat')
    await auth.restore()
    ui.notify(t('auth.wechatUnbound'))
  } catch (error) {
    ui.notify(describeError(error))
  } finally {
    wechatBusy.value = false
  }
}
</script>

<template>
  <section>
    <h1>{{ t('nav.mine') }}</h1>

    <div class="panel">
      <div class="row between">
        <UserAvatar :src="auth.viewer?.avatar" :name="auth.viewer?.nickname" :size="56" />
        <strong>{{ auth.viewer?.nickname }}</strong>
        <span class="tag">{{ auth.isGuest ? t('guest.nickname') : auth.viewer?.role }}</span>
      </div>
      <p v-if="auth.viewer?.email" class="muted">{{ auth.viewer.email }}</p>
      <div v-if="auth.isRegistered" class="row between" style="margin-top: 10px">
        <span class="muted">{{ t('auth.wechatBindLabel') }}</span>
        <template v-if="auth.viewer?.wechatBound">
          <span class="tag">{{ t('auth.wechatBoundAs', { name: auth.viewer?.wechatNickname || '' }) }}</span>
          <button class="small quiet" :disabled="wechatBusy" @click="unbindWeChat">{{ t('auth.wechatUnbind') }}</button>
        </template>
        <button v-else class="small wechat" :disabled="wechatBusy" @click="bindWeChat">{{ t('auth.wechatBind') }}</button>
      </div>
      <label class="field" style="margin-top: 10px">
        <span>{{ t('auth.nicknameLabel') }}</span>
        <input v-model="nickname" maxlength="24" />
        <span v-if="auth.isGuest" class="muted">{{ t('guest.renameHint') }}</span>
      </label>
      <AvatarPicker v-model="avatar" />
      <button class="small" :disabled="busy" @click="saveNickname">{{ t('common.save') }}</button>
    </div>

    <div class="panel">
      <div class="row" style="gap: 8px; flex-wrap: wrap">
        <RouterLink v-if="auth.isRegistered" :to="{ name: 'records' }"><button class="small">{{ t('nav.records') }}</button></RouterLink>
        <RouterLink v-if="auth.isRegistered" :to="{ name: 'developer' }"><button class="small">{{ t('developer.title') }}</button></RouterLink>
      </div>
      <p v-if="auth.isGuest" class="muted" style="margin-top: 10px">{{ t('guest.blocked') }}</p>
    </div>

    <div v-if="auth.isRegistered" class="panel">
      <h2>{{ t('auth.changePassword') }}</h2>
      <div class="field-row">
        <label class="field">
          <span>{{ t('auth.currentPassword') }}</span>
          <PasswordInput v-model="currentPassword" autocomplete="current-password" />
        </label>
        <label class="field">
          <span>{{ t('auth.newPassword') }}</span>
          <PasswordInput v-model="newPassword" autocomplete="new-password" />
        </label>
      </div>
      <button class="small" :disabled="busy" @click="savePassword">{{ t('common.save') }}</button>
    </div>

    <div class="panel">
      <div class="row between">
        <h2 style="margin: 0">{{ t('game.myRooms') }}</h2>
        <button class="small quiet" @click="lobby.loadMyRooms()">{{ t('common.refresh') }}</button>
      </div>
      <p v-if="!lobby.myRooms.length" class="muted">{{ t('game.noRooms') }}</p>
      <div v-else class="room-grid" style="margin-top: 10px">
        <article v-for="room in lobby.myRooms" :key="room.id" class="room-card">
          <header>
            <span class="room-code">{{ room.code }}</span>
            <span class="tag" :class="room.status">{{ room.status }}</span>
          </header>
          <strong>{{ room.name }}</strong>
          <p class="room-game-name">{{ locale === 'en' ? room.gameNameEn || room.gameName || room.gameId : room.gameName || room.gameId }}</p>
          <p class="muted">{{ room.currentPlayers }}/{{ room.maxPlayers }}</p>
          <div class="row" style="gap: 6px">
            <RouterLink :to="{ name: 'room', params: { roomId: room.id } }">
              <button class="small">{{ t('game.rejoin') }}</button>
            </RouterLink>
            <button class="small danger" @click="destroyRoom(room.id)">{{ t('game.destroy') }}</button>
          </div>
        </article>
      </div>
    </div>
  </section>
</template>
