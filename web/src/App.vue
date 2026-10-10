<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount } from 'vue'
import { RouterLink, RouterView, useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from './stores/auth'
import { useUiStore } from './stores/ui'
import LanguageSwitcher from './components/LanguageSwitcher.vue'
import UserAvatar from './components/UserAvatar.vue'

const auth = useAuthStore()
const ui = useUiStore()
const route = useRoute()
const router = useRouter()
const { t } = useI18n()

let inboxTimer: ReturnType<typeof setInterval> | undefined
onMounted(async () => {
  if (!auth.ready) await auth.restore()
  inboxTimer = setInterval(async () => {
    const before = auth.unreadMessages
    await auth.refreshUnread()
    if (auth.unreadMessages > before) ui.notify(t('social.newMessage'))
  }, 5000)
})
onBeforeUnmount(() => clearInterval(inboxTimer))

// The room view is immersive, so the tab bar gets out of the way.
const immersive = computed(() => route.name === 'room')

const tabs = computed(() => {
  const items = [
    { name: 'lobby', label: t('nav.home') },
    { name: 'guide', label: t('nav.developerGuide') },
  ]
  if (auth.signedIn) items.push({ name: 'mine', label: t('nav.mine') })
  if (auth.isRegistered) items.push({ name: 'friends', label: t('social.friends') })
  if (auth.canUpload) items.push({ name: 'admin', label: t('nav.admin') })
  return items
})

async function signOut() {
  auth.signOut()
  ui.notify(t('nav.signOut'))
  await router.push({ name: 'lobby' })
}
</script>

<template>
  <header class="app-header">
    <RouterLink :to="{ name: 'lobby' }" class="app-brand">
      <strong>{{ $t('brand.title') }}</strong>
      <span>{{ $t('brand.subtitle') }}</span>
    </RouterLink>
    <div class="header-actions">
      <LanguageSwitcher />
      <RouterLink v-if="auth.isRegistered" :to="{ name: 'messages' }" class="small">
        <button class="small quiet">
          {{ $t('nav.messages') }}<template v-if="auth.unreadMessages"> · {{ auth.unreadMessages }}</template>
        </button>
      </RouterLink>
      <template v-if="auth.signedIn">
        <RouterLink :to="{ name: 'mine' }">
          <button class="small quiet"><UserAvatar :src="auth.viewer?.avatar" :name="auth.viewer?.nickname" :size="28" /> {{ auth.viewer?.nickname }}</button>
        </RouterLink>
        <button class="small quiet" @click="signOut">{{ $t('nav.signOut') }}</button>
      </template>
      <template v-else>
        <RouterLink :to="{ name: 'sign-in' }"><button class="small quiet">{{ $t('nav.signIn') }}</button></RouterLink>
        <RouterLink :to="{ name: 'sign-up' }"><button class="small primary">{{ $t('nav.signUp') }}</button></RouterLink>
      </template>
    </div>
  </header>

  <nav v-if="!immersive" class="app-tabs">
    <RouterLink
      v-for="tab in tabs"
      :key="tab.name"
      :to="{ name: tab.name }"
      :class="{ active: route.name === tab.name }"
    >
      {{ tab.label }}
    </RouterLink>
  </nav>

  <main class="app-main">
    <div v-if="auth.isGuest && !immersive" class="banner">
      <span>⚠️ {{ $t('guest.banner') }}</span>
      <span class="row">
        <RouterLink :to="{ name: 'sign-up' }"><button class="small">{{ $t('nav.signUp') }}</button></RouterLink>
        <RouterLink :to="{ name: 'sign-in' }"><button class="small quiet">{{ $t('nav.signIn') }}</button></RouterLink>
      </span>
    </div>
    <RouterView v-if="auth.ready" />
    <div v-else class="spinner" />
  </main>

  <footer v-if="!immersive" class="app-footer">{{ $t('brand.title') }} · {{ $t('brand.subtitle') }}</footer>

  <div v-if="ui.toast" class="toast" @click="ui.clear()">{{ ui.toast }}</div>
</template>
