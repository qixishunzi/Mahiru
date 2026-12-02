// 网站类型 for 流量监听: a small built-in table of well-known site suffixes.
// Unknown domains are "other"; bare IP addresses are "ip".

export type SiteCategory =
  | 'google'
  | 'ai'
  | 'social'
  | 'video'
  | 'microsoft'
  | 'apple'
  | 'cdn'
  | 'dev'
  | 'game'
  | 'ads'
  | 'cn'
  | 'other'
  | 'ip'

const TABLE: [SiteCategory, string[]][] = [
  [
    'ai',
    [
      'openai.com', 'chatgpt.com', 'oaistatic.com', 'oaiusercontent.com', 'anthropic.com', 'claude.ai', 'claude.com',
      'gemini.google.com', 'perplexity.ai', 'x.ai', 'grok.com', 'deepseek.com', 'mistral.ai', 'poe.com', 'cursor.sh',
      'cursor.com', 'huggingface.co', 'midjourney.com',
    ],
  ],
  [
    'google',
    [
      'google.com', 'googleapis.com', 'gstatic.com', 'googleusercontent.com', 'googlevideo.com', 'ggpht.com', 'gvt1.com',
      'gvt2.com', 'google.com.hk', 'googlesyndication.com', 'android.com', 'withgoogle.com', 'xn--ngstr-lra8j.com',
    ],
  ],
  [
    'video',
    [
      'youtube.com', 'ytimg.com', 'youtu.be', 'netflix.com', 'nflxvideo.net', 'nflximg.net', 'disneyplus.com',
      'hulu.com', 'twitch.tv', 'ttvnw.net', 'spotify.com', 'scdn.co', 'primevideo.com', 'hbomax.com', 'max.com',
      'bilibili.com', 'bilivideo.com', 'hdslb.com', 'iqiyi.com', 'youku.com', 'tiktok.com', 'tiktokcdn.com',
      'byteoversea.com', 'douyin.com',
    ],
  ],
  [
    'social',
    [
      'telegram.org', 't.me', 'telegram.me', 'twitter.com', 'x.com', 'twimg.com', 'facebook.com', 'fbcdn.net',
      'instagram.com', 'cdninstagram.com', 'whatsapp.com', 'whatsapp.net', 'discord.com', 'discord.gg',
      'discordapp.com', 'discordapp.net', 'reddit.com', 'redd.it', 'redditmedia.com', 'line.me', 'signal.org',
      'threads.net', 'linkedin.com', 'weibo.com', 'qq.com', 'weixin.qq.com',
    ],
  ],
  [
    'microsoft',
    [
      'microsoft.com', 'live.com', 'office.com', 'office.net', 'outlook.com', 'windows.com', 'windowsupdate.com',
      'msftconnecttest.com', 'bing.com', 'msn.com', 'azure.com', 'azureedge.net', 'sharepoint.com', 'skype.com',
      'xbox.com', 'microsoftonline.com',
    ],
  ],
  ['apple', ['apple.com', 'icloud.com', 'mzstatic.com', 'apple-cloudkit.com', 'cdn-apple.com', 'aaplimg.com', 'itunes.com']],
  [
    'dev',
    [
      'github.com', 'githubusercontent.com', 'githubassets.com', 'github.io', 'gitlab.com', 'npmjs.org', 'npmjs.com',
      'pypi.org', 'pythonhosted.org', 'docker.com', 'docker.io', 'golang.org', 'go.dev', 'stackoverflow.com',
      'jsdelivr.net', 'unpkg.com', 'cdnjs.com',
    ],
  ],
  [
    'cdn',
    [
      'cloudflare.com', 'cloudflare.net', 'cloudfront.net', 'akamai.net', 'akamaihd.net', 'akamaized.net',
      'fastly.net', 'fastly.com', 'edgecastcdn.net', 'cdn77.org', 'bunnycdn.com', 'b-cdn.net',
    ],
  ],
  [
    'game',
    ['steampowered.com', 'steamcommunity.com', 'steamstatic.com', 'epicgames.com', 'playstation.com', 'playstation.net',
      'nintendo.com', 'nintendo.net', 'riotgames.com', 'blizzard.com', 'battle.net', 'ea.com', 'roblox.com', 'mihoyo.com', 'hoyoverse.com'],
  ],
  [
    'ads',
    ['doubleclick.net', 'googleadservices.com', 'adnxs.com', 'adsrvr.org', 'criteo.com', 'taboola.com', 'outbrain.com',
      'scorecardresearch.com', 'appsflyer.com', 'adjust.com'],
  ],
  [
    'cn',
    ['baidu.com', 'bdstatic.com', 'taobao.com', 'tmall.com', 'alicdn.com', 'aliyun.com', 'alipay.com', 'jd.com',
      '163.com', '126.net', 'sina.com.cn', 'zhihu.com', 'xiaohongshu.com', 'dbankcloud.cn', 'huawei.com', 'mi.com', 'xiaomi.com',
      'meituan.com', 'pinduoduo.com', 'csdn.net'],
  ],
]

const bySuffix = new Map<string, SiteCategory>()
for (const [cat, list] of TABLE) for (const d of list) bySuffix.set(d, cat)

const IPV4 = /^\d{1,3}(\.\d{1,3}){3}$/

/** The category of a destination host. */
export function siteCategory(host: string): SiteCategory {
  const h = host.toLowerCase().replace(/\.$/, '')
  if (IPV4.test(h) || h.includes(':')) return 'ip'
  const parts = h.split('.')
  for (let i = 0; i < parts.length - 1; i++) {
    const c = bySuffix.get(parts.slice(i).join('.'))
    if (c) return c
  }
  if (h.endsWith('.cn')) return 'cn'
  return 'other'
}

export const SITE_CATEGORIES: SiteCategory[] = [
  'google', 'ai', 'social', 'video', 'microsoft', 'apple', 'cdn', 'dev', 'game', 'ads', 'cn', 'other', 'ip',
]
