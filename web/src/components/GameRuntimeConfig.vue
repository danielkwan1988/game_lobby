<script setup lang="ts">
import PasswordInput from './PasswordInput.vue'
import { onMounted, ref } from 'vue'
import { api } from '../services/api'
import { useUiStore } from '../stores/ui'
import { describeError } from '../i18n'
const props = defineProps<{ gameId: string; version: string }>()
const emit = defineEmits<{ close: [] }>()
const ui = useUiStore(), value = ref(''), token = ref(''), configured = ref(false), busy = ref(false)
const endpoint = `/api/admin/games/${props.gameId}/versions/${props.version}/runtime`
onMounted(async () => { try { const data = await api.get<{ runtime: unknown; configured: boolean }>(endpoint); configured.value = data.configured; value.value = JSON.stringify(data.runtime || { protocol: 'lobby-game/1', engineVersion: '1.0.0', kind: 'external', url: 'http://127.0.0.1:9000' }, null, 2) } catch(e) { ui.notify(describeError(e)) } })
async function deploy() { busy.value = true; try { if (configured.value) await api.post(`${endpoint}/deploy`); else await api.put(endpoint, { runtime: JSON.parse(value.value), token: token.value }); configured.value = true; token.value = ''; ui.notify('游戏服务已就绪，校验通过') } catch(e) { ui.notify(describeError(e)) } finally { busy.value = false } }
</script>
<template>
  <div class="modal-backdrop" @click.self="emit('close')"><section class="modal" role="dialog" aria-modal="true" aria-label="游戏运行服务">
    <div class="row between"><h2>游戏运行服务 · {{ version }}</h2><button class="small quiet" @click="emit('close')">关闭</button></div>
    <p>包内可执行文件或 Docker 镜像会在上架时自动部署；也可登记已部署的外部游戏服务。已就绪的版本配置固定，变更服务请发布新版本。</p>
    <label class="field"><span>运行清单</span><textarea v-model="value" :readonly="configured" rows="12" spellcheck="false" /></label>
    <label v-if="!configured" class="field"><span>外部服务密钥（包内服务留空）</span><PasswordInput v-model="token" autocomplete="off" /></label>
    <button class="primary" :disabled="busy" @click="deploy">{{ busy ? '正在部署 / 校验…' : configured ? '检查服务' : '部署并校验服务' }}</button>
  </section></div>
</template>
