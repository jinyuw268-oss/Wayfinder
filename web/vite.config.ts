// 前端构建与开发服务配置(契约文件:改动需同步 contracts.lock)。
// 构建产物输出到 dist/app,由 web/embed.go 内嵌进面板二进制。
// 开发:npm run dev 起在 5190 端口,/api 与 /share 转发到 WAYFINDER_DEV_BACKEND(缺省本机 2200 端口的面板)。
import { fileURLToPath, URL } from 'node:url'
import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vite'

const backend = process.env.WAYFINDER_DEV_BACKEND ?? 'http://127.0.0.1:2200'

export default defineConfig({
  plugins: [vue()],
  resolve: {
    alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) },
  },
  build: {
    outDir: 'dist/app',
    emptyOutDir: true,
    target: 'es2022',
    sourcemap: false,
    chunkSizeWarningLimit: 600,
    // 打进产物的第三方依赖及其许可,随面板分发(/third-party-licenses.md)。
    license: { fileName: 'third-party-licenses.md' },
  },
  server: {
    port: 5190,
    strictPort: true,
    proxy: {
      '/api': { target: backend, changeOrigin: false, ws: true },
      '/share': { target: backend, changeOrigin: false },
    },
  },
})
