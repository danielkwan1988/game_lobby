<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useLobbyStore } from '../stores/lobby'
import { useUiStore } from '../stores/ui'
import { useAuthStore } from '../stores/auth'
import { describeError } from '../i18n'

const lobby = useLobbyStore()
const auth = useAuthStore()
const ui = useUiStore()
const { locale, t } = useI18n()
const debounce = ref(0)

// 首页"我的对局"：只展示进行中的房间（waiting/playing），已结束与已解散的不再打扰
const activeRooms = computed(() =>
  lobby.myRooms.filter((room) => room.status === 'waiting' || room.status === 'playing'),
)

async function loadActiveRooms() {
  if (!auth.signedIn) return
  try {
    await lobby.loadMyRooms()
  } catch {
    // 首页的进行中对局是附加信息，加载失败不打扰用户
  }
}

async function reload() {
  try {
    await lobby.loadGames(locale.value)
  } catch (error) {
    ui.notify(describeError(error))
  }
}

onMounted(async () => { await reload(); await loadActiveRooms() })
watch(locale, reload)
watch(
  () => lobby.search,
  () => {
    if (debounce.value) window.clearTimeout(debounce.value)
    debounce.value = window.setTimeout(reload, 260)
  },
)
</script>

<template>
  <section>
    <div class="row between">
      <h1>{{ t('lobby.title') }}</h1>
      <button class="small quiet" @click="reload">{{ t('common.refresh') }}</button>
    </div>

    <label class="field">
      <input v-model="lobby.search" :placeholder="t('common.search')" autocomplete="off" />
    </label>

    <div v-if="lobby.loading" class="spinner" />
    <p v-else-if="!lobby.games.length" class="muted center">{{ t('lobby.noGames') }}</p>

    <div v-else class="game-grid">
      <RouterLink
        v-for="game in lobby.games"
        :key="game.id"
        :to="{ name: 'game', params: { gameId: game.id } }"
      >
        <article class="game-card">
          <img class="art" :src="game.icon" :alt="game.name" loading="lazy" />
          <div class="body">
            <strong>{{ game.name }}</strong>
            <p class="muted">{{ game.minPlayers }}-{{ game.maxPlayers }} {{ t('common.players') }}</p>
            <p class="muted">{{ t('lobby.playCount', { count: game.playCount }) }}</p>
          </div>
        </article>
      </RouterLink>
    </div>

    <div v-if="activeRooms.length" class="panel" style="margin-top: 24px">
      <h2 style="margin: 0 0 10px">{{ t('game.myRooms') }}</h2>
      <div class="room-grid">
        <RouterLink
          v-for="room in activeRooms"
          :key="room.id"
          :to="{ name: 'room', params: { roomId: room.id } }"
          class="room-card"
        >
          <header>
            <span class="room-code">{{ room.code }}</span>
            <span class="tag" :class="room.status">{{ room.status }}</span>
          </header>
          <strong>{{ room.name }}</strong>
          <p class="room-game-name">{{ locale === 'en' ? room.gameNameEn || room.gameName || room.gameId : room.gameName || room.gameId }}</p>
          <p class="muted">{{ room.currentPlayers }}/{{ room.maxPlayers }}</p>
        </RouterLink>
      </div>
    </div>
  </section>
</template>
