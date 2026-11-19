import { readFileSync } from 'node:fs'
import { Agent } from 'node:https'
import { fileURLToPath } from 'node:url'
import { defineConfig } from 'vite'
import { devtools } from '@tanstack/devtools-vite'

import { tanstackRouter } from '@tanstack/router-plugin/vite'

import viteReact from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

const cert = process.env.APP_TLS_CERT
const key = process.env.APP_TLS_KEY
const ca = process.env.APP_CA_CERT
const config = defineConfig(({ command }) => ({
  server:
    command === 'serve'
      ? {
          host: '127.0.0.1',
          strictPort: true,
          https:
            cert && key
              ? { cert: readFileSync(cert), key: readFileSync(key) }
              : undefined,
          // 保留浏览器的 Host 与 Origin，App 使用相同的同源校验处理 HTTP 和 WebSocket。
          proxy: {
            '/api': {
              target: process.env.VITE_APP_ORIGIN ?? 'https://127.0.0.1:8443',
              ws: true,
              agent: ca ? new Agent({ ca: readFileSync(ca) }) : undefined,
            },
          },
        }
      : undefined,
  resolve: {
    alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) },
  },
  plugins: [
    devtools(),
    tailwindcss(),
    tanstackRouter({ target: 'react', autoCodeSplitting: true }),
    viteReact(),
  ],
}))

export default config
