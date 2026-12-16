import { fileURLToPath, URL } from 'node:url'
import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import tailwindcss from '@tailwindcss/vite'

const backend = process.env.MAHIRU_DEV_BACKEND ?? 'http://127.0.0.1:18081'

const NAIVE_RE =
  /[\\/]node_modules[\\/](naive-ui|css-render|@css-render|@emotion[\\/]hash|@juggle[\\/]resize-observer|vooks|seemly|vueuc|evtd|treemate|vdirs|date-fns|date-fns-tz|async-validator|lodash-es|lodash|highlight\.js)[\\/]/

export default defineConfig({
  base: '/',
  plugins: [vue(), tailwindcss()],
  resolve: {
    alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) },
  },
  define: {
    __VUE_OPTIONS_API__: 'false',
    __VUE_PROD_DEVTOOLS__: 'false',
    __VUE_PROD_HYDRATION_MISMATCH_DETAILS__: 'false',
    __VUE_I18N_FULL_INSTALL__: 'true',
    __VUE_I18N_LEGACY_API__: 'false',
    __INTLIFY_PROD_DEVTOOLS__: 'false',
    __INTLIFY_JIT_COMPILATION__: 'true',
    __INTLIFY_DROP_MESSAGE_COMPILER__: 'false',
  },
  server: {
    port: 5173,
    strictPort: false,
    proxy: {
      '/api': { target: backend, changeOrigin: false, ws: false },
      '/sub': { target: backend, changeOrigin: false },
      '/healthz': { target: backend, changeOrigin: false },
      '/branding': { target: backend, changeOrigin: false },
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    target: 'es2022',
    chunkSizeWarningLimit: 1200,
    sourcemap: false,
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            {
              name: 'vendor-vue',
              test: /[\\/]node_modules[\\/](vue|@vue|vue-router|pinia|vue-i18n|@intlify)[\\/]/,
              priority: 40,
              includeDependenciesRecursively: false,
            },
            {
              name: 'vendor-echarts',
              test: /[\\/]node_modules[\\/](echarts|zrender|vue-echarts|resize-detector|tslib)[\\/]/,
              priority: 35,
              includeDependenciesRecursively: false,
            },
            {
              name: 'vendor-flow',
              test: /[\\/]node_modules[\\/]@vue-flow[\\/]/,
              priority: 35,
              includeDependenciesRecursively: false,
            },
            {
              name: 'vendor-icons',
              test: /[\\/]node_modules[\\/]@lucide[\\/]vue[\\/]/,
              priority: 35,
              includeDependenciesRecursively: false,
            },
            {
              name: 'naive-dark',
              test: /[\\/]node_modules[\\/]naive-ui[\\/]es[\\/](themes[\\/]dark|_styles[\\/]common[\\/]dark|[^\\/]+[\\/]styles[\\/]dark|_internal[\\/][^\\/]+[\\/]styles[\\/]dark)/,
              priority: 32,
              includeDependenciesRecursively: false,
            },
            {
              name: 'naive-locale-zh',
              test: /[\\/]node_modules[\\/](naive-ui[\\/]es[\\/]locales[\\/](common|date)[\\/]zhCN|date-fns[\\/]locale[\\/]zh-CN)/,
              priority: 32,
              includeDependenciesRecursively: false,
            },
            {
              // Only Naive UI modules statically imported by the initial entry (App.vue providers).
              name: 'vendor-naive-core',
              test: NAIVE_RE,
              tags: ['$initial'],
              priority: 25,
              includeDependenciesRecursively: false,
            },
            {
              // Remaining Naive UI components used by lazy pages (never preloaded by index.html).
              name: 'vendor-naive',
              test: NAIVE_RE,
              priority: 20,
              includeDependenciesRecursively: false,
            },
            {
              // Coalesce small initial app modules (api/client, i18n, stores, utils) into one boot chunk.
              name: 'app-core',
              test: /[\\/]src[\\/]/,
              tags: ['$initial'],
              priority: 18,
              includeDependenciesRecursively: false,
            },
          ],
        },
      },
    },
  },
})
