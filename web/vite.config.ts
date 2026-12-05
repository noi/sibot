import path from 'node:path'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// base './' keeps asset URLs relative so the build works under any path
// (go:embed, artifact hosting).
export default defineConfig({
  base: './',
  plugins: [react(), tailwindcss()],
  // One bundle is fine for an admin SPA embedded in the Go binary.
  build: { chunkSizeWarningLimit: 1500 },
  // `npm run dev` against a running `sibot run`, at SIBOT_ADMIN_ADDR as sibot
  // reads it. The proxy keeps the Host header (localhost), which sibot
  // requires to be loopback.
  server: {
    proxy: {
      '/api': `http://${process.env.SIBOT_ADMIN_ADDR || '127.0.0.1:8484'}`,
    },
  },
  resolve: {
    alias: { '@': path.resolve(import.meta.dirname, './src') },
  },
})
