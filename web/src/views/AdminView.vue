<script setup lang="ts">
import PasswordInput from '../components/PasswordInput.vue'
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../services/api'
import { useAuthStore } from '../stores/auth'
import { useUiStore } from '../stores/ui'
import { describeError } from '../i18n'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import AvatarManager from '../components/AvatarManager.vue'
import GameRuntimeConfig from '../components/GameRuntimeConfig.vue'

interface AdminGame {
  id: string
  name: string
  nameEn: string
  status: string
  currentVersion: string
  minPlayers: number
  maxPlayers: number
  playCount: number
}

interface VersionRow {
  version: string
  status: 'current' | 'previous' | 'archived'
  changelog: string
  fileSize: number
  createdAt: string
}

interface Application {
  id: number
  userId: number
  nickname: string
  reason: string
  experience: string
  status: string
  createdAt: string
}

interface AdminUser {
  id: number
  username: string
  email: string
  nickname: string
  role: string
  status: string
  isDeveloper: boolean
  wechatBound: boolean
  createdAt: string
}

interface AdminMessage {
  id: number
  senderName: string
  type: string
  subject: string
  content: string
  status: string
  createdAt: string
}

const auth = useAuthStore()
const ui = useUiStore()
const { t } = useI18n()

const tab = ref<'games' | 'applications' | 'messages' | 'users' | 'avatars'>('games')
const games = ref<AdminGame[]>([])
const versions = ref<Record<string, VersionRow[]>>({})
const applications = ref<Application[]>([])
const messages = ref<AdminMessage[]>([])
const messagePage = ref(1), messagePageSize = ref(10), messageTotal = ref(0)
const users = ref<AdminUser[]>([])
const loading = ref(true)
const uploading = ref(false)
const packageFile = ref<File | null>(null)
const expanded = ref<string | null>(null)
const rejecting = ref<Application | null>(null)
const rejectReason = ref('')
const replyTo = ref<AdminMessage | null>(null)
const replyBody = ref('')
const deleting = ref<AdminGame | null>(null)
const passwordFor = ref<AdminUser | null>(null)
const newPassword = ref('')
const deletingUser = ref<AdminUser | null>(null)
const runtimeFor = ref<{ gameId: string; version: string } | null>(null)

function sizeLabel(bytes: number): string {
  if (bytes > 1 << 20) return `${(bytes / (1 << 20)).toFixed(1)} MB`
  if (bytes > 1 << 10) return `${(bytes / (1 << 10)).toFixed(0)} KB`
  return `${bytes} B`
}

function statusLabel(status: string): string {
  if (status === 'current') return t('admin.statusCurrent')
  if (status === 'archived') return t('admin.statusArchived')
  return t('admin.statusPrevious')
}

async function loadGames() {
  const response = await api.get<{ games: AdminGame[] }>('/api/admin/games?status=all&pageSize=60')
  games.value = response.games
}

async function loadVersions(gameId: string) {
  const response = await api.get<{ versions: VersionRow[] }>(`/api/admin/games/${gameId}/versions`)
  versions.value = { ...versions.value, [gameId]: response.versions }
}

async function reload() {
  loading.value = true
  try {
    await loadGames()
    if (auth.isSuperAdmin) {
      const [apps, mail, userList] = await Promise.all([
        api.get<{ applications: Application[] }>('/api/admin/developer/applications?status=pending'),
        api.get<{ messages: AdminMessage[]; total: number }>(`/api/admin/messages?status=all&page=${messagePage.value}&pageSize=${messagePageSize.value}`),
        api.get<{ users: AdminUser[] }>('/api/admin/users'),
      ])
      applications.value = apps.applications
      messages.value = mail.messages
      messageTotal.value = mail.total
      users.value = userList.users
    }
  } catch (error) {
    ui.notify(describeError(error))
  } finally {
    loading.value = false
  }
}

async function loadUsers() { await reload() }

onMounted(reload)

function pickFile(event: Event) {
  const input = event.target as HTMLInputElement
  packageFile.value = input.files?.[0] || null
}

async function upload() {
  if (!packageFile.value) return
  uploading.value = true
  try {
    const form = new FormData()
    form.append('package', packageFile.value)
    const result = await api.upload<{ gameId: string; version: string; notice: string }>(
      '/api/admin/games/upload',
      form,
    )
    ui.notify(result.notice || t('admin.uploaded'))
    packageFile.value = null
    await loadGames()
    await loadVersions(result.gameId)
    expanded.value = result.gameId
  } catch (error) {
    ui.notify(describeError(error))
  } finally {
    uploading.value = false
  }
}

async function publish(gameId: string, version: string) {
  try {
    await api.post(`/api/admin/games/${gameId}/publish`, { version })
    ui.notify(t('admin.publish'))
    await loadGames()
    await loadVersions(gameId)
  } catch (error) {
    ui.notify(describeError(error))
  }
}

async function archive(gameId: string, version: string) {
  try {
    await api.post(`/api/admin/games/${gameId}/versions/${version}/archive`)
    await loadVersions(gameId)
  } catch (error) {
    ui.notify(describeError(error))
  }
}

async function setStatus(gameId: string, status: string) {
  try {
    await api.put(`/api/admin/games/${gameId}/status`, { status })
    await loadGames()
  } catch (error) {
    ui.notify(describeError(error))
  }
}

async function removeGame() {
  if (!deleting.value) return
  const gameId = deleting.value.id
  deleting.value = null
  try {
    await api.del(`/api/admin/games/${gameId}`)
    ui.notify(t('admin.deleteGame'))
    await loadGames()
  } catch (error) {
    ui.notify(describeError(error))
  }
}

async function toggleVersions(gameId: string) {
  if (expanded.value === gameId) {
    expanded.value = null
    return
  }
  expanded.value = gameId
  if (!versions.value[gameId]) await loadVersions(gameId)
}

async function review(application: Application, status: 'approved' | 'rejected', reason = '') {
  try {
    await api.put(`/api/admin/developer/applications/${application.id}`, {
      status,
      rejectReason: reason,
    })
    ui.notify(status === 'approved' ? t('admin.approve') : t('admin.reject'))
    rejecting.value = null
    rejectReason.value = ''
    await reload()
  } catch (error) {
    ui.notify(describeError(error))
  }
}

async function setUserPassword() {
  if (!passwordFor.value || !newPassword.value) return
  try {
    await api.put(`/api/admin/users/${passwordFor.value.id}/password`, { newPassword: newPassword.value })
    ui.notify(t('admin.passwordSet'))
    passwordFor.value = null
    newPassword.value = ''
  } catch (error) {
    ui.notify(describeError(error))
  }
}

async function toggleDeveloper(user: AdminUser) {
  try {
    await api.put(`/api/admin/users/${user.id}/developer`, { developer: !user.isDeveloper })
    ui.notify(user.isDeveloper ? t('admin.developerRevoked') : t('admin.developerGranted'))
    await loadUsers()
  } catch (error) {
    ui.notify(describeError(error))
  }
}

async function removeUser() {
  if (!deletingUser.value) return
  const id = deletingUser.value.id
  deletingUser.value = null
  try {
    await api.del(`/api/admin/users/${id}`)
    ui.notify(t('admin.userDeleted'))
    await loadUsers()
  } catch (error) {
    ui.notify(describeError(error))
  }
}

async function sendReply() {
  if (!replyTo.value || !replyBody.value.trim()) return
  try {
    await api.post(`/api/admin/messages/${replyTo.value.id}/reply`, { content: replyBody.value })
    ui.notify(t('admin.replySent'))
    replyTo.value = null
    replyBody.value = ''
    await reload()
  } catch (error) {
    ui.notify(describeError(error))
  }
}
</script>

<template>
  <section>
    <h1>{{ t('admin.title') }}</h1>

    <div class="row" style="margin-bottom: 12px; flex-wrap: wrap; gap: 8px">
      <button :class="tab === 'games' ? 'primary small' : 'small quiet'" @click="tab = 'games'">
        {{ t('admin.games') }}
      </button>
                  <template v-if="auth.isSuperAdmin">
        <button :class="tab === 'avatars' ? 'primary small' : 'small quiet'" @click="tab = 'avatars'">{{ t('avatar.manage') }}</button>
        <button :class="tab === 'users' ? 'primary small' : 'small quiet'" @click="tab = 'users'; loadUsers()">
          {{ t('admin.users') }}
        </button>
        <button :class="tab === 'applications' ? 'primary small' : 'small quiet'" @click="tab = 'applications'">
          {{ t('admin.applications') }}<template v-if="applications.length"> · {{ applications.length }}</template>
        </button>
        <button :class="tab === 'messages' ? 'primary small' : 'small quiet'" @click="tab = 'messages'">
          {{ t('admin.messages') }}
        </button>
      </template>
      <span class="spacer" />
      <button class="small quiet" @click="reload">{{ t('common.refresh') }}</button>
    </div>

    <div v-if="loading" class="spinner" />

    <template v-else-if="tab === 'games'">
      <div class="panel">
        <h2>{{ t('admin.upload') }}</h2>
        <p class="muted">{{ t('admin.uploadHint') }}</p>
        <label class="field">
          <input type="file" accept=".zip" @change="pickFile" />
        </label>
        <button class="primary" :disabled="uploading || !packageFile" @click="upload">
          {{ t('admin.uploadAction') }}
        </button>
      </div>

      <article v-for="game in games" :key="game.id" class="panel panel-raised">
        <div class="row between">
          <div>
            <strong>{{ game.name }}</strong>
            <p class="muted">
              {{ game.id }} · {{ t('admin.statusCurrent') }}: {{ game.currentVersion || '-' }} ·
              {{ game.minPlayers }}-{{ game.maxPlayers }} {{ t('common.players') }}
            </p>
          </div>
          <span class="tag">{{ game.status }}</span>
        </div>

        <div class="row" style="gap: 6px; margin-top: 8px">
          <button class="small quiet" @click="toggleVersions(game.id)">{{ t('admin.versions') }}</button>
          <template v-if="auth.isSuperAdmin">
            <button class="small" @click="setStatus(game.id, 'published')">{{ t('admin.setPublished') }}</button>
            <button class="small" @click="setStatus(game.id, 'unpublished')">{{ t('admin.setUnpublished') }}</button>
            <button class="small" @click="setStatus(game.id, 'maintenance')">{{ t('admin.setMaintenance') }}</button>
            <button class="small danger" @click="deleting = game">{{ t('admin.deleteGame') }}</button>
          </template>
        </div>

        <table v-if="expanded === game.id && versions[game.id]" style="margin-top: 12px">
          <thead>
            <tr>
              <th>{{ t('admin.version') }}</th>
              <th>{{ t('admin.uploadedAt') }}</th>
              <th>{{ t('admin.size') }}</th>
              <th>{{ t('admin.status') }}</th>
              <th>{{ t('admin.actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in versions[game.id]" :key="row.version">
              <td>{{ row.version }}</td>
              <td>{{ new Date(row.createdAt).toLocaleDateString() }}</td>
              <td>{{ sizeLabel(row.fileSize) }}</td>
              <td>{{ statusLabel(row.status) }}</td>
              <td>
                <div class="row" style="gap: 4px">
                  <button v-if="auth.isSuperAdmin" class="small quiet" @click="runtimeFor = { gameId: game.id, version: row.version }">运行服务</button>
                  <button
                    v-if="auth.isSuperAdmin && row.status !== 'current'"
                    class="small"
                    @click="publish(game.id, row.version)"
                  >
                    {{ t('admin.publish') }}
                  </button>
                  <button
                    v-if="auth.isSuperAdmin && row.status === 'previous'"
                    class="small quiet"
                    @click="archive(game.id, row.version)"
                  >
                    {{ t('admin.archive') }}
                  </button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </article>
    </template>

    <AvatarManager v-else-if="tab === 'avatars' && auth.isSuperAdmin" />

    <template v-else-if="tab === 'users'">
      <p class="muted">{{ t('admin.usersHint') }}</p>
      <article v-for="user in users" :key="user.id" class="panel panel-raised">
        <div class="row between">
          <div>
            <strong>{{ user.nickname || user.username }}</strong>
            <span class="tag" v-if="user.role !== 'user'">{{ user.role }}</span>
            <span class="tag" v-if="user.isDeveloper">{{ t('developer.statusApproved') }}</span>
          </div>
          <span class="muted">#{{ user.id }} · {{ new Date(user.createdAt).toLocaleDateString() }}</span>
        </div>
        <p class="muted">{{ user.username }}<template v-if="user.email"> · {{ user.email }}</template><template v-if="user.wechatBound"> · {{ t('auth.wechatBound') }}</template></p>
        <div class="row" style="gap: 6px">
          <button class="small" @click="passwordFor = user">{{ t('admin.userSetPassword') }}</button>
          <button class="small" :disabled="user.role === 'super_admin'" @click="toggleDeveloper(user)">
            {{ user.isDeveloper ? t('admin.revokeDeveloper') : t('admin.grantDeveloper') }}
          </button>
          <button class="small danger" :disabled="user.role === 'super_admin'" @click="deletingUser = user">
            {{ t('admin.userDelete') }}
          </button>
        </div>
      </article>

      <div v-if="passwordFor" class="modal-backdrop" @click.self="passwordFor = null">
        <div class="modal">
          <h2>{{ t('admin.userSetPassword') }}</h2>
          <p class="muted">{{ passwordFor.nickname || passwordFor.username }}</p>
          <label class="field">
            <span>{{ t('auth.newPassword') }}</span>
            <PasswordInput v-model="newPassword" autocomplete="new-password" />
          </label>
          <div class="modal-actions">
            <button class="quiet" @click="passwordFor = null">{{ t('common.cancel') }}</button>
            <button class="primary" :disabled="!newPassword" @click="setUserPassword">{{ t('common.save') }}</button>
          </div>
        </div>
      </div>

      <ConfirmDialog
        :open="deletingUser !== null"
        :title="t('admin.userDelete')"
        :body="t('admin.userDeleteConfirm')"
        danger
        @cancel="deletingUser = null"
        @confirm="removeUser"
      />
    </template>

    <template v-else-if="tab === 'applications'">
      <p v-if="!applications.length" class="muted center">{{ t('common.empty') }}</p>
      <article v-for="application in applications" :key="application.id" class="panel panel-raised">
        <div class="row between">
          <strong>{{ application.nickname }}</strong>
          <span class="muted">{{ new Date(application.createdAt).toLocaleString() }}</span>
        </div>
        <p style="white-space: pre-wrap">{{ application.reason }}</p>
        <p v-if="application.experience" class="muted" style="white-space: pre-wrap">
          {{ application.experience }}
        </p>
        <div class="row" style="gap: 8px">
          <button class="primary small" @click="review(application, 'approved')">{{ t('admin.approve') }}</button>
          <button class="small danger" @click="rejecting = application">{{ t('admin.reject') }}</button>
        </div>
      </article>
    </template>

    <template v-else>
      <p v-if="!messages.length" class="muted center">{{ t('messages.empty') }}</p>
      <article v-for="row in messages" :key="row.id" class="panel panel-raised">
        <div class="row between">
          <strong>{{ row.subject }}</strong>
          <span class="tag">{{ row.status }}</span>
        </div>
        <p class="muted">{{ row.senderName }} · {{ new Date(row.createdAt).toLocaleString() }}</p>
        <p style="white-space: pre-wrap">{{ row.content }}</p>
        <button class="small" @click="replyTo = row">{{ t('admin.reply') }}</button>
      </article>
      <nav class="row message-toolbar" aria-label="Pagination"><label>{{ t('common.pageSize') }}<select v-model.number="messagePageSize" @change="messagePage = 1; reload()"><option v-for="size in [10, 20, 50, 100]" :key="size" :value="size">{{ size }}</option></select></label><button :disabled="messagePage <= 1" :aria-label="t('common.previousPage')" @click="messagePage--; reload()">←</button><span>{{ messagePage }} / {{ Math.max(1, Math.ceil(messageTotal / messagePageSize)) }}</span><button :disabled="messagePage * messagePageSize >= messageTotal" :aria-label="t('common.nextPage')" @click="messagePage++; reload()">→</button></nav>
    </template>

    <GameRuntimeConfig v-if="runtimeFor" :game-id="runtimeFor.gameId" :version="runtimeFor.version" @close="runtimeFor = null" />
    <div v-if="rejecting" class="modal-backdrop" @click.self="rejecting = null">
      <div class="modal">
        <h2>{{ t('admin.reject') }}</h2>
        <label class="field">
          <span>{{ t('developer.rejectReason') }}</span>
          <textarea v-model="rejectReason" />
        </label>
        <p v-if="!rejectReason.trim()" class="muted">{{ t('admin.rejectReasonRequired') }}</p>
        <div class="modal-actions">
          <button class="quiet" @click="rejecting = null">{{ t('common.cancel') }}</button>
          <button
            class="danger"
            :disabled="!rejectReason.trim()"
            @click="review(rejecting, 'rejected', rejectReason)"
          >
            {{ t('admin.reject') }}
          </button>
        </div>
      </div>
    </div>

    <div v-if="replyTo" class="modal-backdrop" @click.self="replyTo = null">
      <div class="modal">
        <h2>{{ t('admin.reply') }}</h2>
        <p class="muted">{{ replyTo.subject }}</p>
        <label class="field">
          <span>{{ t('messages.content') }}</span>
          <textarea v-model="replyBody" />
        </label>
        <div class="modal-actions">
          <button class="quiet" @click="replyTo = null">{{ t('common.cancel') }}</button>
          <button class="primary" :disabled="!replyBody.trim()" @click="sendReply">{{ t('messages.send') }}</button>
        </div>
      </div>
    </div>

    <ConfirmDialog
      :open="deleting !== null"
      :title="t('admin.deleteGame')"
      :body="t('admin.deleteConfirm')"
      danger
      @cancel="deleting = null"
      @confirm="removeGame"
    />
  </section>
</template>
