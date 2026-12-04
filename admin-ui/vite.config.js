import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// 产物直接嵌进 Go 二进制，挂在 /__admin__/ 下。
export default defineConfig({
  base: '/__admin__/ui/',
  plugins: [vue()],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 2000
  }
})
