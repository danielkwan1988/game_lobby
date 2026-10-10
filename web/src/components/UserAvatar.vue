<script setup lang="ts">
import { computed, ref, watch } from 'vue'
const props = withDefaults(defineProps<{ src?: string; name?: string; size?: number }>(), { src: '', name: '', size: 40 })
const failed = ref(false)
watch(() => props.src, () => { failed.value = false })
const source = computed(() => !failed.value && props.src ? props.src : '/avatars/default.png')
</script>
<template>
  <img class="user-avatar" :src="source" :alt="name" :width="size" :height="size" :style="{ width: `${size}px`, height: `${size}px` }" @error="failed = true" />
</template>
<style scoped>
.user-avatar { display: inline-block; flex: 0 0 auto; object-fit: cover; border-radius: 50%; vertical-align: middle; border: 1px solid #ffffff25; }
</style>
