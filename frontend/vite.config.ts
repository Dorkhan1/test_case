import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// Сборка кладётся в ../web/dist и вшивается в Go-бинарник (web/embed.go).
// В режиме разработки запросы /api проксируются на Go-сервер.
export default defineConfig({
  plugins: [react()],
  build: { outDir: '../web/dist', emptyOutDir: true },
  server: { proxy: { '/api': 'http://localhost:8080' } },
})
