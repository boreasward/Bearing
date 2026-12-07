import { fileURLToPath, URL } from 'node:url'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vitest/config'

// In development the Go gateway answers the API; in production it also hosts dist/.
const GATEWAY = 'http://127.0.0.1:8790'

export default defineConfig({
  plugins: [tailwindcss(), react()],
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  server: { proxy: { '/api': GATEWAY, '/healthz': GATEWAY } },
  // third-party code in its own chunks: it changes rarely and keeps every file under the size warning
  build: {
    rollupOptions: {
      output: {
        manualChunks: (id) => {
          if (!id.includes('/node_modules/') || !id.endsWith('js')) return undefined
          // Radix only imports from the rest, never the other way round, so the two chunks have no cycle
          return /\/node_modules\/(radix-ui|@radix-ui|@floating-ui)\//.test(id) ? 'radix' : 'vendor'
        },
      },
    },
  },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./src/test/setup.ts'],
    // Node >= 25 has its own experimental localStorage global that shadows jsdom's and warns on every worker.
    execArgv: process.allowedNodeEnvironmentFlags.has('--no-experimental-webstorage') ? ['--no-experimental-webstorage'] : [],
    // vitest blanks every .css by default; tokens.test.ts reads the sources with ?raw
    css: { include: [/\.css\?raw$/] },
  },
})
