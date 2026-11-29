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
  resolve: {
    alias: { '@': path.resolve(import.meta.dirname, './src') },
  },
})
