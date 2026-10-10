<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { api } from '../services/api'
import { messageTypes, messageTypeLabel, type MessageRow } from '../services/social'
import { useAuthStore } from '../stores/auth'
import { useUiStore } from '../stores/ui'
import { describeError } from '../i18n'
import UserAvatar from '../components/UserAvatar.vue'
const auth = useAuthStore(), ui = useUiStore(), router = useRouter()
const { t, locale } = useI18n()
const tab = ref<'inbox' | 'outbox'>('inbox'), kind = ref(''), page = ref(1), total = ref(0)
const pageSize = ref(10)
try { const saved = Number(localStorage.getItem('lobby-message-page-size')); if ([10, 20, 50, 100].includes(saved)) pageSize.value = saved } catch {}
const rows = ref<MessageRow[]>([]), loading = ref(true), busy = ref(false)
const draft = ref({ subject: '', content: '' }), replyTo = ref<MessageRow | null>(null), reply = ref('')
const shown = computed(() => rows.value)
let timer: ReturnType<typeof setInterval> | undefined
let requestNumber = 0
async function reload() {
  const request = ++requestNumber
  try {
    const endpoint = `${tab.value === 'inbox' ? '/api/messages' : '/api/messages/outbox'}?status=all&type=${encodeURIComponent(kind.value)}&page=${page.value}&pageSize=${pageSize.value}`
    const response = await api.get<{ messages: MessageRow[]; total: number }>(endpoint)
    if (request === requestNumber) {
      total.value = response.total
      const lastPage = Math.max(1, Math.ceil(total.value / pageSize.value))
      if (page.value > lastPage) { page.value = lastPage; await reload(); return }
      rows.value = response.messages
    }
    await auth.refreshUnread()
  } catch (e) { ui.notify(describeError(e)) } finally { loading.value = false }
}
onMounted(() => { void reload(); timer = setInterval(() => { if (!busy.value) void reload() }, 5000) })
onBeforeUnmount(() => { clearInterval(timer); requestNumber++ })
watch([tab, kind, pageSize], () => { page.value = 1; try { localStorage.setItem('lobby-message-page-size', String(pageSize.value)) } catch {}; void reload() })
async function run(task: () => Promise<void>) { if (busy.value) return; busy.value = true; try { await task(); await reload() } catch (e) { ui.notify(describeError(e)); await reload() } finally { busy.value = false } }
async function send() { await run(async () => { await api.post('/api/messages', { type: 'general', ...draft.value }); draft.value = { subject: '', content: '' }; ui.notify(t('messages.sent')) }) }
async function respond(row: MessageRow, accept: boolean) { await run(async () => { await api.post(`/api/messages/${row.id}/friend-response`, { accept }) }) }
async function join(row: MessageRow) { await run(async () => { const room = await api.post<{ id: string }>(`/api/invitations/${row.data.invitationId}/accept`); await router.push({ name: 'room', params: { roomId: room.id } }) }) }
async function markRead(row: MessageRow) { await run(async () => { await api.post(`/api/messages/${row.id}/read`) }) }
async function sendReply() { await run(async () => { await api.post(`/api/friends/${replyTo.value!.senderId}/message`, { content: reply.value }); replyTo.value = null; reply.value = ''; ui.notify(t('social.sent')) }) }
function pending(row: MessageRow) { return !row.actionStatus || row.actionStatus === 'pending' }
</script>
<template>
  <section>
    <h1>{{ t('messages.title') }}</h1>
    <details class="panel"><summary>{{ t('social.composeAdmin') }}</summary>
      <form @submit.prevent="send"><label class="field"><span>{{ t('messages.subject') }}</span><input v-model="draft.subject" maxlength="200" required /></label><label class="field"><span>{{ t('messages.content') }}</span><textarea v-model="draft.content" maxlength="5000" required /></label><button class="primary" :disabled="busy">{{ t('messages.send') }}</button></form>
    </details>
    <div class="row message-toolbar">
      <button :class="tab === 'inbox' ? 'primary small' : 'small quiet'" @click="tab = 'inbox'">{{ t('messages.inbox') }}</button>
      <button :class="tab === 'outbox' ? 'primary small' : 'small quiet'" @click="tab = 'outbox'">{{ t('messages.outbox') }}</button>
      <label><span class="sr-only">{{ t('social.type') }}</span><select v-model="kind" :aria-label="t('social.type')"><option value="">{{ t('social.allTypes') }}</option><option v-for="type in messageTypes" :key="type[0]" :value="type[0]">{{ type[locale === 'en' ? 2 : 1] }}</option></select></label>
      <button class="small quiet" @click="reload">{{ t('common.refresh') }}</button>
    </div>
    <div v-if="loading" class="spinner" />
    <p v-else-if="!shown.length" class="muted center">{{ t('messages.empty') }}</p>
    <article v-for="row in shown" :key="row.id" class="panel panel-raised message-card" :data-message-id="row.id" :data-message-type="row.type">
      <div class="social-row"><UserAvatar :src="row.senderAvatar" :name="row.senderName" /><div class="social-name"><strong>{{ row.subject }}</strong><small>{{ row.senderName }} · {{ new Date(row.createdAt).toLocaleString() }}</small></div><span class="tag">{{ messageTypeLabel(row.type, locale) }}</span><span v-if="row.status === 'unread'" class="tag">{{ t('messages.unread') }}</span></div>
      <p class="message-content">{{ row.content }}</p>
      <div v-if="tab === 'inbox'" class="row message-toolbar">
        <template v-if="row.type === 'friend_request' && pending(row)"><button class="primary small" :disabled="busy" @click="respond(row, true)">{{ t('social.accept') }}</button><button class="small quiet" :disabled="busy" @click="respond(row, false)">{{ t('social.decline') }}</button></template>
        <button v-if="row.type === 'room_invitation' && row.data?.invitationId && pending(row)" class="primary small" :disabled="busy" @click="join(row)">{{ t('social.join') }}</button>
        <span v-if="row.actionStatus && !pending(row)" class="tag">{{ t(`social.${['accepted','declined','expired'].includes(row.actionStatus) ? row.actionStatus : 'processed'}`) }}</span>
        <button v-if="row.type === 'friend_message' && row.senderId" class="small" @click="replyTo = row; reply = ''">{{ t('social.reply') }}</button>
        <button v-if="row.status === 'unread'" class="small quiet" :disabled="busy" @click="markRead(row)">{{ t('messages.markRead') }}</button>
      </div>
    </article>
    <nav class="row message-toolbar" aria-label="Pagination"><label>{{ t('common.pageSize') }}<select v-model.number="pageSize"><option v-for="size in [10, 20, 50, 100]" :key="size" :value="size">{{ size }}</option></select></label><button :disabled="page <= 1" :aria-label="t('common.previousPage')" @click="page--; reload()">←</button><span>{{ page }} / {{ Math.max(1, Math.ceil(total / pageSize)) }} · {{ total }}</span><button :disabled="page * pageSize >= total" :aria-label="t('common.nextPage')" @click="page++; reload()">→</button></nav>
    <div v-if="replyTo" class="modal-backdrop" @click.self="replyTo = null"><section class="modal" role="dialog" aria-modal="true"><div class="row between"><h2>{{ replyTo.senderName }}</h2><button class="small quiet" @click="replyTo = null">{{ t('common.close') }}</button></div><label class="field"><span>{{ t('social.privateMessage') }}</span><textarea v-model="reply" maxlength="2000" /></label><button class="primary" :disabled="busy || !reply.trim()" @click="sendReply">{{ t('social.send') }}</button></section></div>
  </section>
</template>
