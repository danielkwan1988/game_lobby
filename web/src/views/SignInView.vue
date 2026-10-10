<script setup lang="ts">
import PasswordInput from '../components/PasswordInput.vue'
import { onMounted, ref } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '../stores/auth'
import { useUiStore } from '../stores/ui'
import { describeError } from '../i18n'
import { api } from '../services/api'

const auth = useAuthStore()
const ui = useUiStore()
const route = useRoute()
const router = useRouter()
const { t } = useI18n()

const email = ref('')
const password = ref('')
const captchaAnswer = ref('')
const error = ref('')
const busy = ref(false)
const wechatBusy = ref(false)

onMounted(() => {
  auth.refreshCaptcha()
  // 微信回跳把错误放进 URL fragment（不进服务器日志）。
  const hashError = window.location.hash.match(/wx-error=([^&]+)/)
  if (hashError) {
    error.value = decodeURIComponent(hashError[1])
    history.replaceState(null, '', window.location.pathname + window.location.search)
  }
})

// 微信登录：先取授权跳转地址（未登录即登录模式），再整页跳到微信。
async function wechatSignIn() {
  wechatBusy.value = true
  try {
    const target = route.query.next ? `?next=${encodeURIComponent(route.query.next as string)}` : ''
    const response = await api.get<{ url: string }>(`/api/auth/wechat/redirect${target}`)
    window.location.href = response.url
  } catch (failure) {
    error.value = describeError(failure)
    wechatBusy.value = false
  }
}

async function submit() {
  error.value = ''
  busy.value = true
  try {
    await auth.login({ email: email.value, password: password.value, captchaAnswer: captchaAnswer.value })
    ui.notify(t('auth.signInAction'))
    await router.push((route.query.next as string) || '/')
  } catch (failure) {
    error.value = describeError(failure)
    captchaAnswer.value = ''
    await auth.refreshCaptcha()
  } finally {
    busy.value = false
  }
}

async function guest() {
  busy.value = true
  try {
    await auth.enterAsGuest()
    await router.push((route.query.next as string) || '/')
  } catch (failure) {
    error.value = describeError(failure)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="panel" style="max-width: 420px; margin: 0 auto">
    <h1>{{ t('auth.signInTitle') }}</h1>
    <p v-if="route.query.upgrade" class="muted">{{ t('guest.upgrade') }}</p>

    <label class="field">
      <span>{{ t('auth.emailLabel') }}</span>
      <input v-model="email" type="email" autocomplete="email" inputmode="email" />
    </label>
    <label class="field">
      <span>{{ t('auth.passwordLabel') }}</span>
      <PasswordInput v-model="password" autocomplete="current-password" @keyup.enter="submit" />
    </label>
    <label class="field">
      <span>{{ t('auth.captchaLabel') }}</span>
      <div class="captcha-row">
        <input v-model="captchaAnswer" autocomplete="off" @keyup.enter="submit" />
        <img
          v-if="auth.captcha"
          :src="auth.captcha.image"
          :alt="t('auth.captchaLabel')"
          @click="auth.refreshCaptcha()"
        />
      </div>
    </label>

    <p v-if="error" class="form-error">{{ error }}</p>

    <button class="primary wide" :disabled="busy" @click="submit">{{ t('auth.signInAction') }}</button>
    <button class="wechat wide" :disabled="wechatBusy" @click="wechatSignIn">{{ t('auth.wechatAction') }}</button>
    <div class="row between" style="margin-top: 12px">
      <RouterLink :to="{ name: 'sign-up' }" class="muted">{{ t('auth.toSignUp') }}</RouterLink>
      <button class="small quiet" :disabled="busy" @click="guest">{{ t('auth.guestAction') }}</button>
    </div>
  </section>
</template>
