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
              test: /[\\/]node_modules[\\/](echarts|zrender|vue-echarts|resize-detector)[\\/]/,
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
              name: 'naive-locale-en',
              test: /[\\/]node_modules[\\/](naive-ui[\\/]es[\\/]locales[\\/](common|date)[\\/]enUS|date-fns[\\/]locale[\\/]en-US)/,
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
            {
              // Shared UI primitives, composables, and non-initial API/util helpers across lazy pages.
              name: 'app-shared',
              test: (id) =>
                (/[\\/]src[\\/](components[\\/]common|composables|api|utils)[\\/]/.test(id) ||
                  /[\\/]src[\\/](layouts[\\/]hub|router[\\/]links)\.ts/.test(id)) &&
                !/[\\/]src[\\/](utils[\\/]chainGraph|api[\\/]subconfig)/.test(id),
              priority: 15,
              includeDependenciesRecursively: false,
            },
            {
              // Generic CRUD ResourcePage + form/field/ref helpers loaded together by admin CRUD pages.
              name: 'admin-resource',
              test: /[\\/]src[\\/]components[\\/]resource[\\/]/,
              priority: 15,
              includeDependenciesRecursively: false,
            },
            {
              // Lightweight ops + dashboard helpers (keeps heavy drawers and @vue-flow strictly out).
              name: 'admin-ops',
              test: (id) =>
                (/[\\/]src[\\/]components[\\/]ops[\\/]/.test(id) && !/TopologyNodeCard/.test(id)) ||
                /[\\/]src[\\/]components[\\/]users[\\/](OnlinePopover|userDisplay)/.test(id),
              priority: 14,
              includeDependenciesRecursively: false,
            },
            {
              name: 'admin-servers',
              test: /[\\/]src[\\/]components[\\/]servers[\\/]/,
              priority: 12,
              includeDependenciesRecursively: false,
            },
            {
              name: 'admin-config',
              test: /[\\/]src[\\/]components[\\/](system|config|templates)[\\/]/,
              priority: 12,
              includeDependenciesRecursively: false,
            },
            {
              name: 'admin-network',
              test: /[\\/]src[\\/]components[\\/](network|routing)[\\/]/,
              priority: 12,
              includeDependenciesRecursively: false,
            },
            {
              name: 'admin-users',
              test: /[\\/]src[\\/]components[\\/](users|billing)[\\/]/,
              priority: 12,
              includeDependenciesRecursively: false,
            },
            {
              // User center pages + helpers grouped into one lightweight lazy bundle.
              name: 'user-pages',
              test: /[\\/]src[\\/](pages[\\/]user|components[\\/]user)[\\/]/,
              priority: 10,
              includeDependenciesRecursively: false,
            },
            {
              // Small hub section pages grouped by admin sidebar section.
              name: 'admin-system',
              test: /[\\/]src[\\/]pages[\\/]admin[\\/](settings|updates|admins|api-tokens|alerts|backups|tasks|rule-sets|logs|announcements|profile)[\\/]/,
              priority: 10,
              includeDependenciesRecursively: false,
            },
            {
              name: 'admin-certs',
              test: /[\\/]src[\\/]pages[\\/]admin[\\/](certificates|domains|dns|nginx)[\\/]/,
              priority: 10,
              includeDependenciesRecursively: false,
            },
            {
              name: 'admin-nodes-extra',
              test: /[\\/]src[\\/]pages[\\/]admin[\\/](node-groups|outbounds|external|ip|speedtests)[\\/]/,
              priority: 10,
              includeDependenciesRecursively: false,
            },
            {
              name: 'admin-forward',
              test: (id) =>
                /[\\/]src[\\/]pages[\\/]admin[\\/](private-links|lb|forward)[\\/]/.test(id) ||
                /[\\/]src[\\/]pages[\\/]admin[\\/]chains[\\/](ForwardChainsPage|ProxyChainsPage)/.test(id) ||
                /[\\/]src[\\/]components[\\/]chains[\\/]ChainDeploymentCard/.test(id),
              priority: 10,
              includeDependenciesRecursively: false,
            },
            {
              name: 'admin-subs',
              test: /[\\/]src[\\/](pages[\\/]admin[\\/](subscriptions|sub-templates)|components[\\/]subscription|api[\\/]subconfig)[\\/]/,
              priority: 10,
              includeDependenciesRecursively: false,
            },
          ],
        },
      },
    },
  },
})
