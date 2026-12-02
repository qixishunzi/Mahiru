<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { NTabPane, NTabs } from 'naive-ui'
import CodeBlock from '@/components/common/CodeBlock.vue'

// Ready-to-copy configs for a node whose TLS is terminated in front of Xray:
// the front (nginx, Caddy, Cloudflare Tunnel, Lucky) takes TLS on the domain
// and hands the plain stream to Xray on 127.0.0.1:<port>.
const props = defineProps<{
  domain: string
  /** Xray's local port. */
  port: number
  /** ws | httpupgrade | xhttp | grpc */
  transport: string
  /** ws / httpupgrade / xhttp path, or the gRPC service name. */
  path: string
}>()
const { t } = useI18n()
const tab = ref('nginx')

const d = computed(() => props.domain || 'node.example.com')
const up = computed(() => `127.0.0.1:${props.port || 10000}`)
const loc = computed(() => {
  if (props.transport === 'grpc') return `/${(props.path || 'grpc').replace(/^\//, '')}`
  const p = props.path || '/'
  return p.startsWith('/') ? p : `/${p}`
})

const nginx = computed(() => {
  const head = `server {
    listen 443 ssl;
    http2 on;
    server_name ${d.value};

    ssl_certificate     /path/to/fullchain.pem;
    ssl_certificate_key /path/to/privkey.pem;
`
  if (props.transport === 'grpc')
    return `${head}
    location ${loc.value} {
        grpc_pass grpc://${up.value};
        grpc_read_timeout 1d;
        grpc_send_timeout 1d;
        grpc_set_header Host $host;
    }
}`
  if (props.transport === 'xhttp')
    return `${head}
    location ${loc.value} {
        proxy_pass http://${up.value};
        proxy_http_version 1.1;
        proxy_request_buffering off;
        proxy_buffering off;
        proxy_set_header Host $host;
        proxy_read_timeout 1d;
        client_max_body_size 0;
    }
}`
  return `${head}
    location = ${loc.value} {
        if ($http_upgrade != "websocket") { return 404; }
        proxy_pass http://${up.value};
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_read_timeout 1d;
    }
}`
})

const caddy = computed(() => {
  const target = props.transport === 'grpc' ? `h2c://${up.value}` : up.value
  const match = props.transport === 'grpc' ? `${loc.value}/*` : props.transport === 'xhttp' ? `${loc.value}*` : loc.value
  return `${d.value} {
    @node path ${match}
    handle @node {
        reverse_proxy ${target}
    }
    handle {
        respond 404
    }
}`
})

const tunnel = computed(() =>
  [
    `${t('front.tpl.hostname')}: ${d.value}`,
    `${t('front.tpl.path')}: ${t('front.tpl.empty')}`,
    `${t('front.tpl.service')}: ${props.transport === 'grpc' ? 'h2c' : 'http'}://${up.value}`,
  ].join('\n'),
)
const lucky = computed(() =>
  [`${t('front.tpl.front')}: ${d.value}`, `${t('front.tpl.back')}: http://${up.value}`, `TLS: ${t('front.tpl.on')}`].join('\n'),
)
</script>

<template>
  <NTabs v-model:value="tab" type="segment" size="small">
    <NTabPane name="nginx" tab="Nginx"><CodeBlock :code="nginx" copyable class="mt-2" /></NTabPane>
    <NTabPane name="caddy" tab="Caddy"><CodeBlock :code="caddy" copyable class="mt-2" /></NTabPane>
    <NTabPane name="tunnel" tab="Cloudflare Tunnel"><CodeBlock :code="tunnel" copyable class="mt-2" /></NTabPane>
    <NTabPane name="lucky" tab="Lucky"><CodeBlock :code="lucky" copyable class="mt-2" /></NTabPane>
  </NTabs>
</template>
