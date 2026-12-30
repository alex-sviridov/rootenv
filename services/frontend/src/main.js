import './assets/main.css'

import { createApp } from 'vue'
import { createPinia } from 'pinia'

import App from './App.vue'
import router from './router'

const app = createApp(App)

app.use(createPinia())
app.use(router)

// After an update of the site an open page asks for scripts that no longer exist.
window.addEventListener('vite:preloadError', () => window.location.reload())

app.mount('#app')
