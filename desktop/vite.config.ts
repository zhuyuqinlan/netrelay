import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// Vite 配置：输出到 dist，base 保持默认
export default defineConfig({
  plugins: [vue()],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
  },
  clearScreen: false,
  server: {
    port: 1420,
    strictPort: true,
  },
})
