import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// Vite 配置：输出到 dist，开发端口与 Wails Taskfile 默认值保持一致。
export default defineConfig({
  plugins: [vue()],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    // Element Plus 全量引入后单个 chunk 体积较大，桌面端内嵌无需拆包。
    chunkSizeWarningLimit: 1400,
  },
  clearScreen: false,
  server: {
    host: '127.0.0.1',
    port: 9245,
    strictPort: true,
  },
})
