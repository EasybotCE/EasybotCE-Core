import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
export default defineConfig({
  plugins: [react()],
  build: {
    rollupOptions: {
      output: {
        // Go 的 //go:embed dist 会跳过以 "_" 开头的分包（如 _commonjsHelpers）。
        chunkFileNames: 'assets/chunk-[name]-[hash].js',
        onlyExplicitManualChunks: true,
        manualChunks(path) {
          if (/node_modules\/(react|react-dom|scheduler)\//.test(path)) return 'react'
          if (/node_modules\/(i18next|react-i18next)\//.test(path)) return 'locale'
          if (/node_modules\/(@rc-component|@ant-design)\//.test(path)) return 'controls'
          if (/node_modules\/antd\//.test(path)) return 'design'
        },
      },
    },
  },
  server: { fs: { allow: ['.', '../assets'] }, proxy: { '/api': 'http://127.0.0.1:5001' } },
})
