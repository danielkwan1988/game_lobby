import { defineStore } from 'pinia'
import { api } from '../services/api'

export interface GameSummary {
  id: string
  name: string
  nameZh: string
  nameEn: string
  category: string
  icon: string
  minPlayers: number
  maxPlayers: number
  playCount: number
  tags: string[]
  currentVersion: string
  updatedAt: string
}

export interface ConfigField {
  type: 'number' | 'boolean' | 'enum' | 'string'
  label: string
  labelEn?: string
  default?: unknown
  min?: number
  max?: number
  step?: number
  values?: unknown[]
  maxLength?: number
}

export interface GameMode {
  id: string
  name: string
  nameEn?: string
  minPlayers: number
  maxPlayers: number
  description?: string
  configSchema?: Record<string, ConfigField>
}

export interface GameDetail extends GameSummary {
  description: string
  descriptionEn: string
  status: string
  version?: string
  modes: GameMode[]
  entryUrl?: string
  changelog?: string
}

export interface RoomPlayer {
  seatIndex: number
  occupantKey: string
  userId?: number
  name: string
  avatar: string
  isGuest: boolean
  isSpectator: boolean
  status: string
  isOwner: boolean
}

export interface RoomSummary {
  modes?: GameMode[]
  gameName?: string
  gameNameEn?: string
  id: string
  code: string
  gameId: string
  gameVersion: string
  name: string
  ownerName: string
  ownerIsGuest: boolean
  status: 'waiting' | 'playing' | 'finished' | 'destroyed'
  mode: string
  hasPassword: boolean
  maxPlayers: number
  currentPlayers: number
  config: Record<string, unknown>
  players: RoomPlayer[]
  createdAt: string
  expiresAt?: string
  online: number
  entryUrl?: string
  serverEngine?: boolean
  viewer: {
    seat: number
    occupantKey: string
    isOwner: boolean
    isSeated: boolean
    isSpectating: boolean
    canStart: boolean
    canDestroy: boolean
    canRestart: boolean
  }
}

export const useLobbyStore = defineStore('lobby', {
  state: () => ({
    games: [] as GameSummary[],
    total: 0,
    search: '',
    category: 'all',
    loading: false,
    detail: null as GameDetail | null,
    rooms: [] as RoomSummary[],
    myRooms: [] as RoomSummary[],
    announcement: '',
  }),

  actions: {
    async loadGames(locale: string) {
      this.loading = true
      try {
        const query = new URLSearchParams({ locale, pageSize: '60' })
        if (this.search.trim()) query.set('search', this.search.trim())
        if (this.category !== 'all') query.set('category', this.category)
        const response = await api.get<{ total: number; games: GameSummary[] }>(`/api/games?${query}`)
        this.games = response.games
        this.total = response.total
      } finally {
        this.loading = false
      }
    },

    async loadGame(gameId: string, locale: string) {
      this.detail = await api.get<GameDetail>(`/api/games/${gameId}?locale=${locale}`)
      return this.detail
    },

    async loadRooms(gameId: string) {
      const response = await api.get<{ total: number; rooms: RoomSummary[] }>(
        `/api/rooms?gameId=${encodeURIComponent(gameId)}&status=all&pageSize=60`,
      )
      this.rooms = response.rooms
    },

    async loadMyRooms() {
      const response = await api.get<{ rooms: RoomSummary[] }>('/api/rooms/mine')
      this.myRooms = response.rooms
    },

    async createRoom(payload: {
      gameId: string
      mode: string
      name?: string
      password?: string
      maxPlayers?: number
      config?: Record<string, unknown>
    }) {
      return api.post<RoomSummary>('/api/rooms', payload)
    },

    async joinRoom(roomId: string, password?: string) {
      return api.post<RoomSummary>(`/api/rooms/${roomId}/join`, { password: password || '' })
    },

    async loadRoom(roomId: string) {
      return api.get<RoomSummary>(`/api/rooms/${roomId}`)
    },

    async findByCode(code: string) {
      return api.get<RoomSummary>(`/api/rooms/by-code/${encodeURIComponent(code)}`)
    },

    async startRoom(roomId: string) {
      return api.post<RoomSummary>(`/api/rooms/${roomId}/start`)
    },

    async restartRoom(roomId: string) {
      return api.post<RoomSummary>(`/api/rooms/${roomId}/restart`)
    },

    async leaveRoom(roomId: string) {
      return api.post<{ success: boolean }>(`/api/rooms/${roomId}/leave`)
    },

    async destroyRoom(roomId: string) {
      return api.del<{ success: boolean }>(`/api/rooms/${roomId}`)
    },
  },
})

// ---- 好友 ----
export type FriendRelation = 'none' | 'pending_in' | 'pending_out' | 'accepted'

export interface FriendEntry {
  id: number
  nickname: string
  username: string
  avatar: string
  since: string
}

export const friendsApi = {
  relation: (userId: number) =>
    api.get<{ relation: FriendRelation }>(`/api/friends/relation/${userId}`),
  request: (userId: number) =>
    api.post<{ relation: FriendRelation }>(`/api/friends/${userId}`),
  accept: (userId: number) => api.post(`/api/friends/${userId}/accept`),
  decline: (userId: number) => api.post(`/api/friends/${userId}/decline`),
  remove: (userId: number) => api.del(`/api/friends/${userId}`),
  message: (userId: number, content: string) =>
    api.post(`/api/friends/${userId}/message`, { content }),
  list: () => api.get<{ friends: FriendEntry[] }>('/api/friends'),
}
