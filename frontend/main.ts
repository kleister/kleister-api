import { createApp } from 'vue'

import './assets/index.css'

import App from './App.vue'
import router from './router'
import { i18n } from './i18n'

import { createPinia } from 'pinia'
import { useAuthStore } from './feature/auth/store/auth'
import { handleUnauthorized } from './feature/auth/unauthorized'

import { client } from './client/client.gen'
client.setConfig({ baseUrl: '/api/v1' })

const app = createApp(App)
const pinia = createPinia()

app.use(pinia)
app.use(router)
app.use(i18n)

app.runWithContext(() => handleUnauthorized(useAuthStore()))

app.mount('#app')
