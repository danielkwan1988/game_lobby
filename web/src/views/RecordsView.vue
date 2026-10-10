<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../services/api'
import { useUiStore } from '../stores/ui'
import { describeError } from '../i18n'

interface RecordRow {
  id: number
  gameId: string
  gameName: string
  mode: string
  outcome: 'win' | 'loss' | 'draw' | 'unknown'
  playerScore: number | null
  playerRank: number | null
  durationSeconds: number
  turnCount: number
  resultText: string
  verified: boolean
  disputed: boolean
  createdAt: string
}

interface PerGame {
  gameId: string
  gameName: string
  gamesPlayed: number
  wins: number
  losses: number
  draws: number
  winRate: number
  highestScore: number | null
  lowestScore: number | null
}

interface Stats {
  totalGames: number
  wins: number
  losses: number
  draws: number
  winRate: number
  mostPlayedGame: string
  scores: {
    highestScore: number | null
    lowestScore: number | null
    averageScore: number | null
    totalScore: number
  }
  gameStats: PerGame[]
}

const ui = useUiStore()
const { t } = useI18n()
const loading = ref(true)
const records = ref<RecordRow[]>([])
const stats = ref<Stats | null>(null)
const expanded = ref<number | null>(null)

function outcomeLabel(outcome: RecordRow['outcome']): string {
  if (outcome === 'win') return t('records.outcomeWin')
  if (outcome === 'loss') return t('records.outcomeLoss')
  if (outcome === 'draw') return t('records.outcomeDraw')
  return t('records.outcomeUnknown')
}

function duration(seconds: number): string {
  if (seconds <= 0) return '-'
  const minutes = Math.floor(seconds / 60)
  return minutes > 0 ? `${minutes}m${seconds % 60}s` : `${seconds}s`
}

onMounted(async () => {
  try {
    const [page, summary] = await Promise.all([
      api.get<{ records: RecordRow[] }>('/api/records/my?pageSize=50'),
      api.get<Stats>('/api/records/my/stats'),
    ])
    records.value = page.records
    stats.value = summary
  } catch (error) {
    ui.notify(describeError(error))
  } finally {
    loading.value = false
  }
})
</script>

<template>
  <section>
    <h1>{{ t('records.title') }}</h1>
    <div v-if="loading" class="spinner" />
    <template v-else>
      <div v-if="stats" class="panel">
        <h2>{{ t('records.stats') }}</h2>
        <div class="stat-grid">
          <div class="stat-cell"><span>{{ t('records.totalGames') }}</span><strong>{{ stats.totalGames }}</strong></div>
          <div class="stat-cell"><span>{{ t('records.wins') }}</span><strong>{{ stats.wins }}</strong></div>
          <div class="stat-cell"><span>{{ t('records.losses') }}</span><strong>{{ stats.losses }}</strong></div>
          <div class="stat-cell"><span>{{ t('records.draws') }}</span><strong>{{ stats.draws }}</strong></div>
          <div class="stat-cell">
            <span>{{ t('records.winRate') }}</span><strong>{{ Math.round(stats.winRate * 100) }}%</strong>
          </div>
          <div class="stat-cell">
            <span>{{ t('records.highestScore') }}</span><strong>{{ stats.scores.highestScore ?? '-' }}</strong>
          </div>
          <div class="stat-cell">
            <span>{{ t('records.lowestScore') }}</span><strong>{{ stats.scores.lowestScore ?? '-' }}</strong>
          </div>
          <div class="stat-cell">
            <span>{{ t('records.averageScore') }}</span><strong>{{ stats.scores.averageScore ?? '-' }}</strong>
          </div>
        </div>

        <template v-if="stats.gameStats.length">
          <h3 style="margin-top: 18px">{{ t('records.perGame') }}</h3>
          <table>
            <thead>
              <tr>
                <th>{{ t('lobby.title') }}</th>
                <th>{{ t('records.totalGames') }}</th>
                <th>{{ t('records.wins') }}</th>
                <th>{{ t('records.winRate') }}</th>
                <th>{{ t('records.highestScore') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="entry in stats.gameStats" :key="entry.gameId">
                <td>{{ entry.gameName }}</td>
                <td>{{ entry.gamesPlayed }}</td>
                <td>{{ entry.wins }}</td>
                <td>{{ Math.round(entry.winRate * 100) }}%</td>
                <td>{{ entry.highestScore ?? '-' }}</td>
              </tr>
            </tbody>
          </table>
        </template>
      </div>

      <p v-if="!records.length" class="muted center">{{ t('records.empty') }}</p>
      <div v-else class="panel">
        <table>
          <thead>
            <tr>
              <th>{{ t('lobby.title') }}</th>
              <th>{{ t('records.outcomeWin') }}/{{ t('records.outcomeLoss') }}</th>
              <th>{{ t('records.score') }}</th>
              <th>{{ t('records.duration') }}</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            <template v-for="row in records" :key="row.id">
              <tr>
                <td>{{ row.gameName }}</td>
                <td>
                  {{ outcomeLabel(row.outcome) }}
                </td>
                <td>{{ row.playerScore ?? '-' }}</td>
                <td>{{ duration(row.durationSeconds) }}</td>
                <td>
                  <button class="small quiet" @click="expanded = expanded === row.id ? null : row.id">
                    {{ t('records.detail') }}
                  </button>
                </td>
              </tr>
              <tr v-if="expanded === row.id">
                <td colspan="5">
                  <pre style="white-space: pre-wrap; font-size: 12px; margin: 0">{{ row.resultText || '-' }}</pre>
                </td>
              </tr>
            </template>
          </tbody>
        </table>
      </div>
    </template>
  </section>
</template>
