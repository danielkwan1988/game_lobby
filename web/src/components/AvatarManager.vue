<script setup lang="ts">
import { onMounted, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../services/api'
import { loadAvatars, type AvatarOption } from '../services/avatars'
import { useUiStore } from '../stores/ui'
import { describeError } from '../i18n'
import UserAvatar from './UserAvatar.vue'
import AvatarCropper from './AvatarCropper.vue'
import ConfirmDialog from './ConfirmDialog.vue'

const { t } = useI18n()
const ui = useUiStore()
const avatars = ref<AvatarOption[]>([])
const file = ref<File | null>(null)
const input = ref<HTMLInputElement | null>(null)
const preview = ref('')
const uploading = ref(false)
const loading = ref(false)
const uploadedId = ref('')
const cropper = ref<InstanceType<typeof AvatarCropper> | null>(null)
const cropReady = ref(false)
const deleting = ref<AvatarOption | null>(null)
const removing = ref(false)

function clearFile() {
  if (preview.value) URL.revokeObjectURL(preview.value)
  preview.value = ''
  file.value = null
  cropReady.value = false
}
function pick(event: Event) {
  clearFile()
  const selected = (event.target as HTMLInputElement).files?.[0]
  if (!selected) return
  if (selected.size > 5 * 1024 * 1024) {
    ui.notify(t('errors.avatar_too_large'))
    if (input.value) input.value.value = ''
    return
  }
  file.value = selected
  preview.value = URL.createObjectURL(selected)
}
async function reload() {
  loading.value = true
  try { avatars.value = await loadAvatars() } catch (error) { ui.notify(describeError(error)) } finally { loading.value = false }
}
async function upload() {
  if (!file.value || !cropReady.value || !cropper.value || uploading.value) return
  uploading.value = true
  try {
    const form = new FormData()
    form.append('avatar', await cropper.value.cropBlob(), 'avatar.png')
    const result = await api.upload<{ avatar: AvatarOption }>('/api/admin/avatars', form)
    uploadedId.value = result.avatar.id
    clearFile()
    if (input.value) input.value.value = ''
    ui.notify(t('avatar.uploaded'))
    await reload()
  } catch (error) { ui.notify(describeError(error)) } finally { uploading.value = false }
}
function cropError(code: string) { ui.notify(t(`errors.${code}`)); clearFile(); if (input.value) input.value.value = '' }
async function remove() {
  if (!deleting.value || removing.value) return
  removing.value = true
  try {
    await api.del(`/api/admin/avatars/${encodeURIComponent(deleting.value.id)}`)
    deleting.value = null
    ui.notify(t('avatar.deleted'))
    await reload()
  } catch (error) { ui.notify(describeError(error)) } finally { removing.value = false }
}
onMounted(reload)
onBeforeUnmount(clearFile)
</script>

<template>
  <div class="avatar-manager">
    <section class="panel">
      <h2>{{ t('avatar.upload') }}</h2>
      <p class="muted">{{ t('avatar.uploadHint') }}</p>
      <label class="field"><span>{{ t('avatar.chooseFile') }}</span><input ref="input" type="file" accept="image/png,image/jpeg,image/webp,.png,.jpg,.jpeg,.webp" :disabled="uploading" @change="pick" /></label>
      <AvatarCropper v-if="preview" :key="preview" ref="cropper" :src="preview" :disabled="uploading" @ready="cropReady = $event" @error="cropError" />
      <div class="row avatar-upload-actions">
        <button class="primary" :disabled="uploading || !file || !cropReady" @click="upload">{{ uploading ? t('common.loading') : t('avatar.upload') }}</button>
      </div>
    </section>
    <section class="panel">
      <div class="row between"><h2>{{ t('avatar.available') }} · {{ avatars.length }}</h2><button class="small quiet" :disabled="loading" @click="reload">{{ t('common.refresh') }}</button></div>
      <div v-if="loading" class="spinner" />
      <div v-else class="avatar-catalog">
        <div v-for="(avatar, index) in avatars" :key="avatar.id" :data-avatar-id="avatar.id" class="avatar-tile" :class="{ uploaded: uploadedId === avatar.id }"><UserAvatar :src="avatar.url" :size="64" /><button class="small danger avatar-delete" :aria-label="t('avatar.deleteOption', { index: index + 1 })" :disabled="removing" @click="deleting = avatar">×</button></div>
      </div>
    </section>
    <ConfirmDialog :open="deleting !== null" :title="t('avatar.delete')" :body="t('avatar.deleteHint')" danger @cancel="deleting = null" @confirm="remove"><UserAvatar v-if="deleting" :src="deleting.url" :size="72" /></ConfirmDialog>
  </div>
</template>

<style scoped>
.avatar-upload-actions { flex-wrap: wrap; gap: 12px; }
.avatar-catalog { display: flex; flex-wrap: wrap; gap: 10px; }
.avatar-tile { position: relative; padding: 5px; border: 2px solid transparent; border-radius: 50%; margin: 8px; }
.avatar-tile.uploaded { border-color: var(--gold); }
.avatar-delete { position: absolute; right: -12px; top: -12px; min-width: 30px; height: 30px; padding: 0; border-radius: 50%; font-size: 20px; }
</style>
