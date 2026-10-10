<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps<{ src: string; disabled?: boolean }>()
const emit = defineEmits<{ ready: [boolean]; error: [string] }>()
const { t } = useI18n()
const image = ref<HTMLImageElement | null>(null), canvas = ref<HTMLCanvasElement | null>(null)
const width = ref(0), height = ref(0), x = ref(0), y = ref(0), side = ref(0), zoom = ref(1)
const ready = computed(() => width.value > 0 && height.value > 0 && side.value > 0)
const maxX = computed(() => Math.max(0, width.value - side.value)), maxY = computed(() => Math.max(0, height.value - side.value))
const frameStyle = computed(() => ({ left: `${x.value / width.value * 100}%`, top: `${y.value / height.value * 100}%`, width: `${side.value / width.value * 100}%`, height: `${side.value / height.value * 100}%` }))
const areaStyle = computed(() => ({ maxWidth: `${ready.value ? Math.min(420, 360 * width.value / height.value) : 420}px` }))
const clamp = (n: number, max: number) => Math.min(max, Math.max(0, Math.round(n)))
let dragging: { id: number; startX: number; startY: number; x: number; y: number } | null = null

function loaded(event: Event) {
  const img = event.target as HTMLImageElement
  if (img.naturalWidth > 8192 || img.naturalHeight > 8192 || img.naturalWidth * img.naturalHeight > 16000000) { emit('error', 'avatar_dimensions'); return }
  width.value = img.naturalWidth; height.value = img.naturalHeight
  reset(); emit('ready', true)
}
function reset() {
  zoom.value = 1; side.value = Math.min(width.value, height.value)
  x.value = Math.round((width.value - side.value) / 2); y.value = Math.round((height.value - side.value) / 2)
}
watch(zoom, value => {
  if (!ready.value) return
  const centerX = x.value + side.value / 2, centerY = y.value + side.value / 2
  side.value = Math.max(1, Math.round(Math.min(width.value, height.value) / value))
  x.value = clamp(centerX - side.value / 2, maxX.value); y.value = clamp(centerY - side.value / 2, maxY.value)
})
function draw() {
  if (!ready.value || !image.value || !canvas.value) return
  const ctx = canvas.value.getContext('2d')
  if (!ctx) return
  ctx.clearRect(0, 0, 192, 192)
  ctx.drawImage(image.value, x.value, y.value, side.value, side.value, 0, 0, 192, 192)
}
watch([x, y, side, canvas], draw, { flush: 'post' })
function point(event: PointerEvent) {
  const rect = (event.currentTarget as HTMLElement).getBoundingClientRect()
  return { x: (event.clientX - rect.left) * width.value / rect.width, y: (event.clientY - rect.top) * height.value / rect.height }
}
function pointerDown(event: PointerEvent) {
  if (!ready.value || props.disabled || event.button !== 0) return
  event.preventDefault()
  const p = point(event)
  if (p.x < x.value || p.x > x.value + side.value || p.y < y.value || p.y > y.value + side.value) {
    x.value = clamp(p.x - side.value / 2, maxX.value); y.value = clamp(p.y - side.value / 2, maxY.value)
  }
  dragging = { id: event.pointerId, startX: p.x, startY: p.y, x: x.value, y: y.value }
  ;(event.currentTarget as HTMLElement).setPointerCapture(event.pointerId)
}
function pointerMove(event: PointerEvent) {
  if (!dragging || dragging.id !== event.pointerId || props.disabled) return
  const p = point(event)
  x.value = clamp(dragging.x + p.x - dragging.startX, maxX.value); y.value = clamp(dragging.y + p.y - dragging.startY, maxY.value)
}
function pointerUp(event: PointerEvent) {
  if (dragging?.id !== event.pointerId) return
  dragging = null
  const area = event.currentTarget as HTMLElement
  if (area.hasPointerCapture(event.pointerId)) area.releasePointerCapture(event.pointerId)
}
async function cropBlob(): Promise<Blob> {
  if (!ready.value || !canvas.value) throw new Error(t('avatar.cropLoading'))
  draw()
  return new Promise((resolve, reject) => canvas.value!.toBlob(blob => blob ? resolve(blob) : reject(new Error(t('errors.avatar_invalid_image'))), 'image/png'))
}
defineExpose({ cropBlob })
</script>

<template>
  <section class="avatar-cropper" :aria-label="t('avatar.crop')">
    <p>{{ t('avatar.cropHint') }}</p>
    <div class="crop-area" :style="areaStyle" @pointerdown="pointerDown" @pointermove="pointerMove" @pointerup="pointerUp" @pointercancel="pointerUp">
      <img ref="image" :src="src" :alt="t('avatar.crop')" draggable="false" @load="loaded" @error="emit('error', 'avatar_invalid_image')" />
      <div v-if="ready" class="crop-frame" :style="frameStyle" />
    </div>
    <div v-if="ready" class="crop-controls">
      <label class="field"><span>{{ t('avatar.zoom') }}</span><input v-model.number="zoom" type="range" min="1" max="8" step="0.05" :disabled="disabled" /></label>
      <label class="field"><span>{{ t('avatar.horizontal') }}</span><input v-model.number="x" type="range" min="0" :max="maxX" step="1" :disabled="disabled || maxX === 0" /></label>
      <label class="field"><span>{{ t('avatar.vertical') }}</span><input v-model.number="y" type="range" min="0" :max="maxY" step="1" :disabled="disabled || maxY === 0" /></label>
      <div class="row"><canvas ref="canvas" width="192" height="192" class="crop-preview" :aria-label="t('avatar.preview')" /><button type="button" class="small quiet" :disabled="disabled" @click="reset">{{ t('avatar.resetCrop') }}</button></div>
    </div>
    <p v-else>{{ t('avatar.cropLoading') }}</p>
  </section>
</template>

<style scoped>
.crop-area { position: relative; overflow: hidden; width: 100%; margin: 0 auto; touch-action: none; user-select: none; cursor: move; }
.crop-area > img { display: block; width: 100%; height: auto; pointer-events: none; }
.crop-frame { position: absolute; box-sizing: border-box; border: 2px solid white; box-shadow: 0 0 0 100vmax #0008; pointer-events: none; }
.crop-controls { max-width: 500px; margin: 16px auto; }.crop-controls input { width: 100%; }.crop-controls .row { gap: 12px; }
.crop-preview { display: block; width: 72px; height: 72px; border-radius: 50%; background: #ddd; }
</style>
