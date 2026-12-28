import { fileURLToPath, URL } from 'node:url'
import { defineConfig } from 'vitest/config'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
  plugins: [vue()],
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./frontend', import.meta.url)),
    },
  },
  test: {
    environment: 'happy-dom',
    include: ['frontend/**/*.test.ts'],
    setupFiles: ['frontend/test/setup.ts'],
  },
})
