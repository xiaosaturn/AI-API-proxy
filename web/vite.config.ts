import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      '/config.js': 'http://localhost:12568',
      '/api': 'http://localhost:12568',
      '/v1': 'http://localhost:12568',
      '/healthz': 'http://localhost:12568',
    },
  },
})
