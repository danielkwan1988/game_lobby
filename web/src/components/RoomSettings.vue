<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../services/api'
import { useUiStore } from '../stores/ui'
import { describeError } from '../i18n'
import type { RoomSummary, ConfigField } from '../stores/lobby'

const props = defineProps<{ room: RoomSummary }>()
const emit = defineEmits<{ saved: [room: RoomSummary]; close: [] }>()
const { t, locale } = useI18n()
const ui = useUiStore()
const mode = ref(props.room.mode), capacity = ref(props.room.maxPlayers), busy = ref(false)
const config = ref<Record<string, unknown>>({ ...props.room.config })
const selected = computed(() => props.room.modes?.find(value => value.id === mode.value))
const choices = computed(() => selected.value ? Array.from({ length: selected.value.maxPlayers - selected.value.minPlayers + 1 }, (_, i) => selected.value!.minPlayers + i) : [])
const occupied = computed(() => props.room.players.filter(player => !player.isSpectator).length)
function defaultValue(field: ConfigField) { return field.default ?? (field.type === 'boolean' ? false : field.type === 'number' ? field.min ?? 0 : field.type === 'enum' ? field.values?.[0] : '') }
watch(mode, () => {
  capacity.value = selected.value ? Math.min(selected.value.maxPlayers, Math.max(selected.value.minPlayers, capacity.value)) : 0
  config.value = Object.fromEntries(Object.entries(selected.value?.configSchema || {}).map(([key, field]) => [key, defaultValue(field)]))
})
async function save() {
  if (busy.value) return
  busy.value = true
  try {
    const room = await api.put<RoomSummary>(`/api/rooms/${props.room.id}/settings`, { mode: mode.value, maxPlayers: capacity.value, config: config.value })
    emit('saved', room)
    ui.notify(t('room.settingsSaved'))
  } catch (error) { ui.notify(describeError(error)) } finally { busy.value = false }
}
</script>
<template>
  <div class="modal-backdrop" @click.self="!busy && emit('close')">
    <form class="modal room-settings-dialog" role="dialog" aria-modal="true" :aria-label="t('room.editSettings')" @submit.prevent="save">
      <h2>{{ t('room.editSettings') }}</h2>
      <p class="muted">{{ t('room.settingsHint') }}</p>
      <label class="field"><span>{{ t('game.modeLabel') }}</span><select v-model="mode" :disabled="busy"><option v-for="value in room.modes || []" :key="value.id" :value="value.id">{{ locale === 'en' ? value.nameEn || value.name : value.name }}</option></select></label>
      <p v-if="selected?.description" class="muted">{{ selected.description }}</p>
      <label class="field"><span>{{ t('game.seats') }}</span><select v-model.number="capacity" :disabled="busy"><option v-for="count in choices" :key="count" :value="count" :disabled="count < occupied">{{ count }} {{ t('common.players') }}</option></select></label>
      <p v-if="capacity < occupied" role="alert">{{ t('room.occupiedSeats', { count: occupied }) }}</p>
      <label v-for="(field, key) in selected?.configSchema || {}" :key="key" class="field">
        <span>{{ locale === 'en' ? field.labelEn || field.label || key : field.label || key }}</span>
        <select v-if="field.type === 'boolean'" v-model="config[key]" :disabled="busy"><option :value="false">{{ t('room.optionOff') }}</option><option :value="true">{{ t('room.optionOn') }}</option></select>
        <select v-else-if="field.type === 'enum'" v-model="config[key]" :disabled="busy"><option v-for="value in field.values" :key="String(value)" :value="value">{{ value }}</option></select>
        <input v-else-if="field.type === 'number'" v-model.number="config[key]" type="number" :min="field.min" :max="field.max" :step="field.step || 1" :disabled="busy" required />
        <input v-else v-model="config[key]" :maxlength="field.maxLength || 60" :disabled="busy" />
      </label>
      <div class="modal-actions"><button type="button" class="quiet" :disabled="busy" @click="emit('close')">{{ t('common.cancel') }}</button><button class="primary" :disabled="busy || !selected || capacity < occupied">{{ t('common.save') }}</button></div>
    </form>
  </div>
</template>
<style scoped>
.room-settings-dialog{max-height:90svh;overflow-y:auto}.modal-actions{position:sticky;bottom:0;background:var(--panel);padding:12px 0}
</style>
