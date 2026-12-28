import { createApp } from 'vue'

import './assets/index.css'

import App from './App.vue'
import router from './router'

import { createPinia } from 'pinia'

import { client } from './client/client.gen'
client.setConfig({ baseUrl: '/api/v1' })

const app = createApp(App)
const pinia = createPinia()

app.use(pinia)
app.use(router)

app.mount('#app')
