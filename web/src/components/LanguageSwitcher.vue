<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { setLocale } from '../i18n'

const { locale } = useI18n()
const other = computed(() => (locale.value === 'zh' ? 'en' : 'zh'))
const label = computed(() => (locale.value === 'zh' ? 'EN' : '中文'))
</script>

<template>
  <button class="small quiet" @click="setLocale(other as unknown as 'zh' | 'en')">{{ label }}</button>
</template>
