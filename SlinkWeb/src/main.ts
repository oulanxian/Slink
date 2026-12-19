import './assets/main.css'
import 'font-awesome/css/font-awesome.min.css'

import { createApp } from 'vue'
import { createPinia } from 'pinia'

import App from './App.vue'
import router from './router'
import { useUserStore } from './stores/user'
import messagePlugin from './plugins/message'

const app = createApp(App)
const pinia = createPinia()

app.use(pinia)
app.use(router)
app.use(messagePlugin)

// 在应用挂载前初始化token
const userStore = useUserStore()
userStore.initUserFromStorage()

app.mount('#app')

// PWA：生产环境注册 service worker（可安装到主屏幕，静态壳离线可用）
if (import.meta.env.PROD && 'serviceWorker' in navigator) {
  window.addEventListener('load', () => {
    navigator.serviceWorker.register('/sw.js').catch(() => {})
  })
}
