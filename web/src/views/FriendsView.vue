<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../services/api'
import { type Friend } from '../services/social'
import { useUiStore } from '../stores/ui'
import { describeError } from '../i18n'
import UserAvatar from '../components/UserAvatar.vue'
const { t } = useI18n()
const ui = useUiStore()
const friends = ref<Friend[]>([]), users = ref<Friend[]>([])
const query = ref(''), busy = ref(false)
const editor = ref<Friend | null>(null), draft = ref(''), remark = ref(''), removing = ref<Friend | null>(null)
async function load() { friends.value = (await api.get<{ friends: Friend[] }>('/api/friends')).friends }
async function run(task: () => Promise<void>) { if (busy.value) return; busy.value = true; try { await task() } catch (e) { ui.notify(describeError(e)) } finally { busy.value = false } }
onMounted(() => run(load))
async function search() { await run(async () => { users.value = (await api.get<{ users: Friend[] }>(`/api/friends/search?q=${encodeURIComponent(query.value)}`)).users }) }
async function add(user: Friend) { await run(async () => { await api.post(`/api/friends/${user.id}`); ui.notify(t('social.requestSent')) }) }
function edit(friend: Friend) { editor.value = friend; remark.value = friend.remark || ''; draft.value = '' }
async function saveRemark() { await run(async () => { await api.put(`/api/friends/${editor.value!.id}/remark`, { remark: remark.value }); await load(); ui.notify(t('social.saved')) }) }
async function send() { await run(async () => { await api.post(`/api/friends/${editor.value!.id}/message`, { content: draft.value }); draft.value = ''; ui.notify(t('social.sent')) }) }
async function remove() { await run(async () => { await api.del(`/api/friends/${removing.value!.id}`); removing.value = null; editor.value = null; await load() }) }
</script>
<template>
  <section>
    <h1>{{ t('social.friends') }}</h1>
    <form class="panel row" style="flex-wrap: wrap" @submit.prevent="search">
      <label class="field" style="flex: 1; min-width: 180px"><span>{{ t('social.search') }}</span><input v-model="query" maxlength="80" :placeholder="t('social.searchHint')" /></label>
      <button :disabled="busy || query.trim().length < 2">{{ t('common.searchAction') }}</button>
    </form>
    <div v-if="users.length" class="panel">
      <div v-for="user in users" :key="user.id" class="social-row"><UserAvatar :src="user.avatar" :name="user.nickname" /><div class="social-name"><strong>{{ user.nickname }}</strong><small>{{ user.username }}</small></div><button class="small" :disabled="busy" @click="add(user)">{{ t('social.add') }}</button></div>
    </div>
    <div class="row between"><h2>{{ t('social.friends') }} · {{ friends.length }}</h2><button class="small quiet" @click="run(load)">{{ t('common.refresh') }}</button></div>
    <p v-if="!friends.length" class="muted">{{ t('social.empty') }}</p>
    <article v-for="friend in friends" :key="friend.id" class="panel social-row">
      <UserAvatar :src="friend.avatar" :name="friend.nickname" :size="48" />
      <div class="social-name"><strong>{{ friend.remark || friend.nickname }}</strong><small>{{ friend.nickname }} · {{ friend.username }}</small></div>
      <button class="small" @click="edit(friend)">{{ t('social.privateMessage') }} / {{ t('social.remark') }}</button>
      <button class="small danger" @click="removing = friend">{{ t('social.remove') }}</button>
    </article>
    <div v-if="editor" class="modal-backdrop" @click.self="editor = null"><section class="modal" role="dialog" aria-modal="true" :aria-label="editor.nickname">
      <div class="row between"><UserAvatar :src="editor.avatar" :name="editor.nickname" /><h2>{{ editor.nickname }}</h2><button class="small quiet" @click="editor = null">{{ t('common.close') }}</button></div>
      <label class="field"><span>{{ t('social.remark') }}</span><input v-model="remark" maxlength="80" /></label><button :disabled="busy" @click="saveRemark">{{ t('common.save') }}</button>
      <label class="field"><span>{{ t('social.privateMessage') }}</span><textarea v-model="draft" maxlength="2000" /></label><button class="primary" :disabled="busy || !draft.trim()" @click="send">{{ t('social.send') }}</button>
    </section></div>
    <div v-if="removing" class="modal-backdrop" @click.self="removing = null"><section class="modal" role="dialog" aria-modal="true"><h2>{{ t('social.removeConfirm') }}</h2><p>{{ removing.nickname }}</p><div class="row"><button class="danger" :disabled="busy" @click="remove">{{ t('common.confirm') }}</button><button @click="removing = null">{{ t('common.cancel') }}</button></div></section></div>
  </section>
</template>
