import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// The build output is embedded into the Go binary, so keep it deterministic:
// no source maps (they would double the payload), hashed asset names for
// immutable caching, and one CSS file to keep the request count at three.
export default defineConfig({
  plugins: [vue()],
  base: '/',
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
    target: 'es2020',
    cssCodeSplit: false,
    assetsInlineLimit: 4096,
    reportCompressedSize: false,
  },
  server: {
    port: 5173,
    proxy: {
      '/api': 'http://127.0.0.1:8080',
    },
  },
})
