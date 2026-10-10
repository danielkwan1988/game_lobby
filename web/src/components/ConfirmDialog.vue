<script setup lang="ts">
const props = defineProps<{
  open: boolean
  title: string
  body?: string
  confirmLabel?: string
  danger?: boolean
}>()
const emit = defineEmits<{ confirm: []; cancel: [] }>()
</script>

<template>
  <div v-if="props.open" class="modal-backdrop" @click.self="emit('cancel')">
    <div class="modal">
      <h2>{{ props.title }}</h2>
      <p v-if="props.body" class="muted">{{ props.body }}</p>
      <slot />
      <div class="modal-actions">
        <button class="quiet" @click="emit('cancel')">{{ $t('common.cancel') }}</button>
        <button :class="props.danger ? 'danger' : 'primary'" @click="emit('confirm')">
          {{ props.confirmLabel || $t('common.confirm') }}
        </button>
      </div>
    </div>
  </div>
</template>
