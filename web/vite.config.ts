import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// The portal only talks to its BFF. In development Vite forwards /api to the
// BFF (default http://localhost:8080, override with BFF_URL).
export default defineConfig({
  plugins: [react()],
  server: {
    proxy: {
      '/api': { target: process.env.BFF_URL ?? 'http://localhost:8080', changeOrigin: true },
    },
  },
})
