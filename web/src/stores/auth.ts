import { defineStore } from 'pinia'
import { api, readToken, writeToken } from '../services/api'

export interface Viewer {
  id: number
  username?: string
  email?: string
  nickname: string
  avatar: string
  role: string
  isGuest: boolean
  isDeveloper?: boolean
  developerStatus?: string
  wechatBound?: boolean
  wechatNickname?: string
  sessionId?: string
}

interface LoginResponse {
  token: string
  user: Viewer
}

interface Captcha {
  captchaId: string
  image: string
  expiresIn: number
}

export const useAuthStore = defineStore('auth', {
  state: () => ({
    viewer: null as Viewer | null,
    ready: false,
    captcha: null as Captcha | null,
    unreadMessages: 0,
  }),

  getters: {
    signedIn: (state) => state.viewer !== null,
    isGuest: (state) => state.viewer?.isGuest === true,
    isRegistered: (state) => state.viewer !== null && !state.viewer.isGuest,
    isSuperAdmin: (state) => state.viewer?.role === 'super_admin',
    canUpload: (state) =>
      state.viewer !== null &&
      !state.viewer.isGuest &&
      (state.viewer.role === 'super_admin' || state.viewer.role === 'admin' || state.viewer.isDeveloper === true),
  },

  actions: {
    async restore() {
      this.consumeWeChatFragment()
      if (!readToken()) {
        this.ready = true
        return
      }
      try {
        this.viewer = await api.get<Viewer>('/api/auth/me')
      } catch {
        writeToken('')
        this.viewer = null
      }
      this.ready = true
      if (this.isRegistered) await this.refreshUnread()
    },

    // 微信回跳：JWT 走 URL fragment（#token=…），读取后立即清除，避免留在
    // 浏览器历史里。绑定成功的提示由 MineView 自己处理。
    consumeWeChatFragment() {
      if (typeof window === 'undefined' || !window.location.hash) return
      const token = window.location.hash.match(/#token=([^&]+)/)
      if (!token) return
      writeToken(decodeURIComponent(token[1]))
      history.replaceState(null, '', window.location.pathname + window.location.search)
    },

    async refreshCaptcha() {
      this.captcha = await api.get<Captcha>('/api/auth/captcha')
    },

    async enterAsGuest(nickname?: string) {
      const response = await api.post<LoginResponse>('/api/auth/guest', { nickname: nickname || '' })
      writeToken(response.token)
      this.viewer = response.user
    },

    async register(payload: {
      email: string
      username?: string
      password: string
      confirmPassword: string
      nickname?: string
      captchaAnswer: string
    }) {
      const response = await api.post<LoginResponse>('/api/auth/register', {
        ...payload,
        captchaId: this.captcha?.captchaId || '',
      })
      writeToken(response.token)
      this.viewer = response.user
      this.captcha = null
      await this.refreshUnread()
    },

    async login(payload: { email: string; password: string; captchaAnswer: string }) {
      const response = await api.post<LoginResponse>('/api/auth/login', {
        ...payload,
        captchaId: this.captcha?.captchaId || '',
      })
      writeToken(response.token)
      this.viewer = response.user
      this.captcha = null
      await this.refreshUnread()
    },

    async renameGuest(nickname: string) {
      const response = await api.put<{ token: string; nickname: string }>('/api/auth/guest/nickname', { nickname })
      writeToken(response.token)
      if (this.viewer) this.viewer.nickname = response.nickname
    },

    async updateProfile(payload: { nickname?: string; avatarUrl?: string }) {
      this.viewer = await api.put<Viewer>('/api/auth/profile', payload)
    },

    async changePassword(currentPassword: string, newPassword: string) {
      await api.put('/api/auth/password', { currentPassword, newPassword })
    },

    async refreshUnread() {
      if (!this.isRegistered) {
        this.unreadMessages = 0
        return
      }
      try {
        const response = await api.get<{ count: number }>('/api/messages/unread-count')
        this.unreadMessages = response.count
      } catch {
        this.unreadMessages = 0
      }
    },

    signOut() {
      writeToken('')
      this.viewer = null
      this.unreadMessages = 0
    },
  },
})
