import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

const backend = process.env.LOBBY_BACKEND || 'http://127.0.0.1:8080'

export default defineConfig({
  plugins: [vue()],
  build: {
    target: ['es2020', 'safari14'],
    // The Go binary embeds this directory via internal/webui, so the build
    // output lands straight where go:embed can pick it up.
    outDir: '../internal/webui/dist',
    emptyOutDir: true,
  },
  server: {
    port: 5173,
    proxy: {
      '/api': { target: backend, changeOrigin: true },
      '/avatars': { target: backend, changeOrigin: true },
      '/games': { target: backend, changeOrigin: true },
      '/ws': { target: backend, ws: true, changeOrigin: true },
    },
  },
})
