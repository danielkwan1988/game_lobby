import { createI18n } from 'vue-i18n'
import zh from './zh'
import en from './en'

const LOCALE_KEY = 'lobby-locale-v1'

function detectLocale(): 'zh' | 'en' {
  try {
    const saved = localStorage.getItem(LOCALE_KEY)
    if (saved === 'zh' || saved === 'en') return saved
  } catch {
    // Ignore storage failures and fall back to the browser language.
  }
  return navigator.language.toLowerCase().startsWith('zh') ? 'zh' : 'en'
}

export const i18n = createI18n({
  legacy: false,
  locale: detectLocale(),
  fallbackLocale: 'zh',
  messages: { zh, en },
})

export function setLocale(locale: 'zh' | 'en'): void {
  i18n.global.locale.value = locale
  document.documentElement.lang = locale === 'zh' ? 'zh-CN' : 'en'
  try {
    localStorage.setItem(LOCALE_KEY, locale)
  } catch {
    // Non-persistent locale is acceptable.
  }
}

export function currentLocale(): 'zh' | 'en' {
  return i18n.global.locale.value as 'zh' | 'en'
}

/** Maps a backend error code onto a localised message, falling back to its text. */
export function describeError(error: unknown): string {
  const anyError = error as { code?: string; message?: string }
  const code = anyError?.code
  if (code) {
    const key = `errors.${code}`
    if (i18n.global.te(key)) return i18n.global.t(key)
  }
  return anyError?.message || i18n.global.t('common.unknownError')
}
