import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import Components from 'unplugin-vue-components/vite'
import { ArcoResolver } from 'unplugin-vue-components/resolvers'

// The build output is embedded into the Go binary, so keep it deterministic:
// no source maps (they would double the payload), hashed asset names for
// immutable caching, and one CSS file to keep the request count at three.
//
// Arco is imported on demand: ArcoResolver turns every <a-*> tag into a named
// import plus that component's own stylesheet, so the bundle carries the table
// and the form but not the other ninety components. `dirs: []` keeps our own
// components out of the auto-import scan — they are imported by path so the
// source always says where a component comes from.
export default defineConfig({
  plugins: [
    vue(),
    Components({
      dirs: [],
      dts: false,
      resolvers: [ArcoResolver({ sideEffect: true, importStyle: 'css' })],
    }),
  ],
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
