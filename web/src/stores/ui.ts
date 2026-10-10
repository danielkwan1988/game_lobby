import { defineStore } from 'pinia'

export const useUiStore = defineStore('ui', {
  state: () => ({
    toast: '',
    toastTimer: 0,
  }),
  actions: {
    notify(message: string) {
      this.toast = message
      if (this.toastTimer) window.clearTimeout(this.toastTimer)
      this.toastTimer = window.setTimeout(() => {
        this.toast = ''
      }, 3200)
    },
    clear() {
      this.toast = ''
    },
  },
})
