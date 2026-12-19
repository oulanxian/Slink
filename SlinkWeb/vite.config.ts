import { fileURLToPath, URL } from 'node:url'
import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import vueDevTools from 'vite-plugin-vue-devtools'
import type { PluginOption } from 'vite'

// https://vite.dev/config/
export default defineConfig(({ command }) => ({
  plugins: [
    vue(),
    // devtools 只在开发服务器启用，生产构建不带
    ...(command === 'serve' ? [vueDevTools()] : []),
  ] as PluginOption[],
  resolve: {
    alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) },
  },
  esbuild: {
    // 生产构建兜底去掉 console，避免 token/密码等被调试日志带到控制台
    drop: command === 'build' ? ['console', 'debugger'] : [],
  },
  server: {
    proxy: {
      '/api': {
        target: process.env.SLINK_API_TARGET ?? 'http://127.0.0.1:8080',
        changeOrigin: true,
      },
    },
  },
}))
