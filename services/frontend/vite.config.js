import { fileURLToPath, URL } from 'node:url'
import process from 'node:process'

import { defineConfig } from 'vite'
import tailwindcss from '@tailwindcss/vite'
import vue from '@vitejs/plugin-vue'

// https://vite.dev/config/
export default defineConfig({
  plugins: [
    vue(),
    tailwindcss(),
  ],
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url))
    },
  },
  server: {
    allowedHosts: process.env.__VITE_ADDITIONAL_SERVER_ALLOWED_HOSTS === 'true' ? true : [],
    // Does the job of the Gateway: `make dev` forwards these ports from the cluster.
    // The Host header stays unchanged, the relays compare it with Origin.
    proxy: {
      '/api/': 'http://127.0.0.1:8090',
      '/_/': 'http://127.0.0.1:8090',
      '/relay/exec/': { target: 'http://127.0.0.1:8091', ws: true },
      '/relay/grade/': { target: 'http://127.0.0.1:8092', ws: true },
    },
  },
})
