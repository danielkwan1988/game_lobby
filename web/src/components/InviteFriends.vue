<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../services/api'
import { type Friend } from '../services/social'
import { useUiStore } from '../stores/ui'
import { describeError } from '../i18n'
import UserAvatar from './UserAvatar.vue'
const props = defineProps<{ roomId: string }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n(), ui = useUiStore()
const friends = ref<Friend[]>([]), selected = ref<number[]>([]), busy = ref(false), loading = ref(true)
onMounted(async () => { try { friends.value = (await api.get<{ friends: Friend[] }>('/api/friends')).friends } catch (e) { ui.notify(describeError(e)) } finally { loading.value = false } })
async function invite() { busy.value = true; try { await api.post(`/api/rooms/${props.roomId}/invitations`, { userIds: selected.value }); ui.notify(t('social.inviteSent')); emit('close') } catch (e) { ui.notify(describeError(e)) } finally { busy.value = false } }
</script>
<template>
  <div class="modal-backdrop" @click.self="emit('close')"><section class="modal invite-dialog" role="dialog" aria-modal="true" :aria-label="t('social.invite')">
    <div class="row between"><h2>{{ t('social.invite') }}</h2><button class="small quiet" @click="emit('close')">{{ t('common.close') }}</button></div>
    <p>{{ t('social.inviteSelect') }}</p><div v-if="loading" class="spinner" /><p v-else-if="!friends.length">{{ t('social.noFriends') }}</p>
    <label v-for="friend in friends" :key="friend.id" class="social-row invite-choice"><input v-model="selected" type="checkbox" :value="friend.id" :aria-label="friend.remark || friend.nickname" /><UserAvatar :src="friend.avatar" :name="friend.nickname" /><span>{{ friend.remark || friend.nickname }}</span></label>
    <button class="primary" :disabled="busy || !selected.length" @click="invite">{{ t('social.invite') }} · {{ selected.length }}</button>
  </section></div>
</template>
