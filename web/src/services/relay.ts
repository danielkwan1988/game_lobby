import { relayUrl } from './api'

export interface RelayMessage {
  start?: boolean
  type: string
  actionId?: string
  expectedRevision?: number
  revision?: number
  seat?: number
  to?: number
  room?: string
  name?: string
  payload?: unknown
  action?: unknown
  state?: unknown
  states?: unknown
  meta?: unknown
  error?: string
  code?: string
  note?: string
  members?: RelayMember[]
  hostSeat?: number
  time?: number
}

export interface RelayMember {
  seat: number
  name: string
  avatar?: string
  isGuest: boolean
  isSpectator: boolean
  isHost: boolean
  online: boolean
}

type Listener = (message: RelayMessage) => void

/**
 * RelayClient keeps one socket per room and reconnects with backoff. Reconnects
 * matter because the server restores cached state on rejoin, so a dropped
 * player lands back in the live match instead of an empty board.
 */
export class RelayClient {
  private socket: WebSocket | null = null
  private listeners = new Set<Listener>()
  private roomId = ''
  private attempts = 0
  private closedByUs = false
  private heartbeat: number | null = null

  connect(roomId: string): void {
    this.roomId = roomId
    this.closedByUs = false
    this.open()
  }

  private open(): void {
    if (!this.roomId) return
    this.socket = new WebSocket(relayUrl(this.roomId))

    this.socket.onopen = () => {
      this.attempts = 0
      this.emit({ type: 'relay-open' })
      this.heartbeat = window.setInterval(() => this.send({ type: 'ping' }), 25000)
    }

    this.socket.onmessage = (event) => {
      try {
        this.emit(JSON.parse(event.data) as RelayMessage)
      } catch {
        // Ignore frames the server should never send.
      }
    }

    this.socket.onclose = () => {
      this.stopHeartbeat()
      this.emit({ type: 'relay-closed' })
      if (this.closedByUs) return
      this.attempts += 1
      const delay = Math.min(1000 * 2 ** (this.attempts - 1), 15000)
      window.setTimeout(() => this.open(), delay)
    }

    this.socket.onerror = () => {
      this.emit({ type: 'relay-error' })
    }
  }

  private stopHeartbeat(): void {
    if (this.heartbeat !== null) {
      window.clearInterval(this.heartbeat)
      this.heartbeat = null
    }
  }

  send(message: RelayMessage): boolean {
    if (!this.socket || this.socket.readyState !== WebSocket.OPEN) return false
    this.socket.send(JSON.stringify(message))
    return true
  }

  on(listener: Listener): () => void {
    this.listeners.add(listener)
    return () => this.listeners.delete(listener)
  }

  private emit(message: RelayMessage): void {
    this.listeners.forEach((listener) => listener(message))
  }

  disconnect(): void {
    this.closedByUs = true
    this.stopHeartbeat()
    this.socket?.close()
    this.socket = null
    this.listeners.clear()
  }

  get connected(): boolean {
    return this.socket?.readyState === WebSocket.OPEN
  }
}
