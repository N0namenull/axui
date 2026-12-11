import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import { fileURLToPath } from 'node:url'

// Proxy development API requests to keenProxy (default: keenproxy -ui-demo on :8086).
const target = process.env.KEENPROXY_URL ?? 'http://127.0.0.1:8086'

export default defineConfig(({ mode }) => {
  // The micro build selects its own entry and output directory so it cannot race
  // with or overwrite the full/demo bundles in a combined CI build.
  const outDir = mode === 'demo' ? 'dist-demo' : mode === 'micro' ? 'dist-micro' : 'dist'
  const entry = mode === 'micro' ? './src/main.micro.ts' : './src/main.full.ts'
  return {
    plugins: [vue()],
    base: mode === 'demo' ? './' : '/',
    resolve: {
      alias: [
        // main.ts imports 'keenproxy-entry'; the alias resolves the variant entry.
        { find: /^keenproxy-entry$/, replacement: fileURLToPath(new URL(entry, import.meta.url)) },
        ...(mode === 'demo' ? [{ find: /^\.{1,2}\/api$/, replacement: fileURLToPath(new URL('./src/demo/api.ts', import.meta.url)) }] : []),
      ],
    },
    server: { proxy: { '/api': { target, changeOrigin: true } } },
    build: { outDir, emptyOutDir: true, chunkSizeWarningLimit: 1500 },
  }
})
