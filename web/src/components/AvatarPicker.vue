<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import UserAvatar from './UserAvatar.vue'
import { loadAvatars, type AvatarOption } from '../services/avatars'
defineProps<{ modelValue: string }>()
const emit = defineEmits<{ 'update:modelValue': [string] }>()
const { t } = useI18n()
const avatars = ref<AvatarOption[]>([])
const error = ref(false)
const loading = ref(false)
async function reload() {
  loading.value = true
  error.value = false
  try { avatars.value = await loadAvatars() } catch { error.value = true } finally { loading.value = false }
}
onMounted(reload)
</script>
<template>
  <fieldset class="avatar-picker">
    <legend>{{ t('social.chooseAvatar') }} <button type="button" class="small quiet avatar-refresh" :disabled="loading" :aria-label="t('avatar.refresh')" @click="reload">↻</button></legend>
    <p v-if="error" role="status">{{ t('social.avatarUnavailable') }}</p>
    <button v-for="(avatar, index) in avatars" :key="avatar.id" type="button" :data-avatar-id="avatar.id" :aria-label="t('avatar.option', { index: index + 1 })" :aria-pressed="modelValue === avatar.url" :class="{ selected: modelValue === avatar.url }" @click="emit('update:modelValue', avatar.url)">
      <UserAvatar :src="avatar.url" :size="48" />
    </button>
  </fieldset>
</template>
<style scoped>
.avatar-picker { border: 0; padding: 8px 0; margin: 12px 0; display: flex; flex-wrap: wrap; gap: 8px; }
.avatar-picker legend { margin-bottom: 8px; }.avatar-picker > button { display: flex; align-items: center; justify-content: center; padding: 6px; min-width: 60px; }
.avatar-refresh { vertical-align: middle; margin-left: 6px; }
.avatar-picker .selected { outline: 2px solid var(--accent, #8bd9c7); }
</style>
