import './compat'
import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import { router } from './router'
import { i18n, setLocale, currentLocale } from './i18n'
import './styles/app.css'

// Inside the WeChat browser the app is embedded, so the layout drops its chrome.
if (/micromessenger/i.test(navigator.userAgent)) {
  document.body.classList.add('wechat')
}
setLocale(currentLocale())

createApp(App).use(createPinia()).use(router).use(i18n).mount('#app')
