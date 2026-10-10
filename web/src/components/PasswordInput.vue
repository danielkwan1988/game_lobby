<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
defineOptions({ inheritAttrs: false })
const value = defineModel<string>({ default: '' })
const visible = ref(false)
const { t } = useI18n()
</script>
<template>
  <span class="password-input">
    <input v-bind="$attrs" v-model="value" :type="visible ? 'text' : 'password'" />
    <button type="button" class="password-toggle quiet" :aria-label="t(visible ? 'auth.hidePassword' : 'auth.showPassword')" :title="t(visible ? 'auth.hidePassword' : 'auth.showPassword')" :aria-pressed="visible" @click="visible = !visible">
      <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true"><path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12Z"/><circle cx="12" cy="12" r="3"/><path v-if="visible" d="m3 3 18 18"/></svg>
    </button>
  </span>
</template>
<style scoped>
.password-input{display:flex;align-items:center;position:relative;width:100%;min-width:0}.password-input input{width:100%;padding-right:44px}.password-toggle{position:absolute;right:3px;display:grid;place-items:center;padding:8px;border:0;background:transparent}
</style>
