<script setup lang="ts">
import PasswordInput from '../components/PasswordInput.vue'
import { computed, onMounted, ref } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '../stores/auth'
import { useUiStore } from '../stores/ui'
import { describeError } from '../i18n'

const auth = useAuthStore()
const ui = useUiStore()
const route = useRoute()
const router = useRouter()
const { t } = useI18n()

const email = ref('')
const username = ref('')
const nickname = ref('')
const password = ref('')
const confirmPassword = ref('')
const captchaAnswer = ref('')
const error = ref('')
const busy = ref(false)

const minLength = 8
const localMismatch = computed(
  () => confirmPassword.value.length > 0 && password.value !== confirmPassword.value,
)

onMounted(() => auth.refreshCaptcha())

async function submit() {
  error.value = ''
  if (password.value.length < minLength) {
    error.value = t('auth.passwordTooShort', { min: minLength })
    return
  }
  if (localMismatch.value) {
    error.value = t('auth.passwordMismatch')
    return
  }
  busy.value = true
  try {
    await auth.register({
      email: email.value,
      username: username.value || undefined,
      nickname: nickname.value || undefined,
      password: password.value,
      confirmPassword: confirmPassword.value,
      captchaAnswer: captchaAnswer.value,
    })
    ui.notify(t('auth.signUpAction'))
    await router.push((route.query.next as string) || '/')
  } catch (failure) {
    error.value = describeError(failure)
    captchaAnswer.value = ''
    await auth.refreshCaptcha()
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="panel" style="max-width: 460px; margin: 0 auto">
    <h1>{{ t('auth.signUpTitle') }}</h1>

    <label class="field">
      <span>{{ t('auth.emailLabel') }}</span>
      <input v-model="email" type="email" autocomplete="email" inputmode="email" />
    </label>
    <div class="field-row">
      <label class="field">
        <span>{{ t('auth.usernameLabel') }} ({{ t('common.optional') }})</span>
        <input v-model="username" autocomplete="username" />
      </label>
      <label class="field">
        <span>{{ t('auth.nicknameLabel') }} ({{ t('common.optional') }})</span>
        <input v-model="nickname" autocomplete="nickname" />
      </label>
    </div>
    <div class="field-row">
      <label class="field">
        <span>{{ t('auth.passwordLabel') }}</span>
        <PasswordInput v-model="password" autocomplete="new-password" />
      </label>
      <label class="field">
        <span>{{ t('auth.confirmPasswordLabel') }}</span>
        <PasswordInput v-model="confirmPassword" autocomplete="new-password" />
      </label>
    </div>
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
      <span class="muted">{{ t('auth.captchaRefresh') }}</span>
    </label>

    <p v-if="localMismatch" class="form-error">{{ t('auth.passwordMismatch') }}</p>
    <p v-else-if="error" class="form-error">{{ error }}</p>

    <button class="primary wide" :disabled="busy" @click="submit">{{ t('auth.signUpAction') }}</button>
    <p style="margin-top: 12px">
      <RouterLink :to="{ name: 'sign-in' }" class="muted">{{ t('auth.toSignIn') }}</RouterLink>
    </p>
  </section>
</template>
