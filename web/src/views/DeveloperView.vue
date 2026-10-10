<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../services/api'
import { useAuthStore } from '../stores/auth'
import { useUiStore } from '../stores/ui'
import { describeError } from '../i18n'

interface DeveloperState {
  status: 'none' | 'pending' | 'approved' | 'rejected'
  isDeveloper: boolean
  reason: string
  rejectReason: string
  applicationId: number
  canApply: boolean
}

const auth = useAuthStore()
const ui = useUiStore()
const { t } = useI18n()

const state = ref<DeveloperState | null>(null)
const loading = ref(true)
const busy = ref(false)
const form = ref({ reason: '', experience: '' })

function statusLabel(status: string): string {
  if (status === 'pending') return t('developer.statusPending')
  if (status === 'approved') return t('developer.statusApproved')
  if (status === 'rejected') return t('developer.statusRejected')
  return t('developer.statusNone')
}

async function reload() {
  loading.value = true
  try {
    state.value = await api.get<DeveloperState>('/api/developer/status')
  } catch (error) {
    ui.notify(describeError(error))
  } finally {
    loading.value = false
  }
}

onMounted(reload)

async function apply() {
  if (!form.value.reason.trim()) return
  busy.value = true
  try {
    await api.post('/api/developer/apply', form.value)
    ui.notify(t('developer.applied'))
    form.value = { reason: '', experience: '' }
    await reload()
    await auth.restore()
  } catch (error) {
    ui.notify(describeError(error))
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section>
    <h1>{{ t('developer.title') }}</h1>
    <div v-if="loading" class="spinner" />
    <template v-else-if="state">
      <div class="panel">
        <div class="row between">
          <strong>{{ statusLabel(state.status) }}</strong>
          <button class="small quiet" @click="reload">{{ t('common.refresh') }}</button>
        </div>
        <p v-if="state.isDeveloper" class="form-success">{{ t('developer.alreadyDeveloper') }}</p>
        <p v-if="state.status === 'rejected' && state.rejectReason" class="form-error">
          {{ t('developer.rejectReason') }}: {{ state.rejectReason }}
        </p>
      </div>

      <div v-if="state.canApply" class="panel">
        <label class="field">
          <span>{{ t('developer.reason') }}</span>
          <textarea v-model="form.reason" maxlength="2000" />
        </label>
        <label class="field">
          <span>{{ t('developer.experience') }} ({{ t('common.optional') }})</span>
          <textarea v-model="form.experience" maxlength="4000" />
        </label>
        <button class="primary" :disabled="busy" @click="apply">
          {{ state.status === 'rejected' ? t('developer.reapply') : t('developer.apply') }}
        </button>
      </div>
    </template>
  </section>
</template>
