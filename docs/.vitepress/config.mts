import { defineConfig } from 'vitepress'

const repo = 'https://github.com/fadewalk/drrehearsal'
const site = 'https://fadewalk.github.io/drrehearsal/'

const zhTheme = {
  logo: '/logo.svg',
  siteTitle: 'drrehearsal',
  search: { provider: 'local' as const },
  editLink: {
    pattern: `${repo}/edit/main/docs/:path`,
    text: '在 GitHub 编辑此页'
  },
  label: '简体中文',
  selectText: '选择语言',
  nav: [
    { text: '指南', link: '/getting-started', activeMatch: '^/(getting-started|walkthrough|drill-spec)' },
    { text: '架构', link: '/architecture', activeMatch: '^/(architecture|transports|evidence|design)' },
    { text: '路线图', link: '/roadmap' },
    { text: 'English', link: '/en/' },
    { text: 'GitHub', link: repo }
  ],
  sidebar: [
    {
      text: '开始',
      items: [
        { text: '概览', link: '/' },
        { text: '快速开始', link: '/getting-started' },
        { text: '完整走一遍', link: '/walkthrough' }
      ]
    },
    {
      text: '理解',
      items: [
        { text: '架构', link: '/architecture' },
        { text: '接入矩阵', link: '/transports' },
        { text: '证据链', link: '/evidence' },
        { text: '索引与对比', link: '/store' },
        { text: '签名与审批', link: '/trust' },
        { text: '控制台与导出', link: '/console' },
        { text: 'YAML 可视化', link: '/visualize' }
      ]
    },
    {
      text: '参考',
      items: [
        { text: '剧本规范', link: '/drill-spec' },
        { text: '设计取舍', link: '/design' }
      ]
    },
    {
      text: '项目',
      items: [
        { text: '路线图与对比', link: '/roadmap' },
        { text: '更新日志', link: `${repo}/releases` }
      ]
    }
  ],
  outline: { level: [2, 3], label: '本页目录' },
  docFooter: { prev: '上一页', next: '下一页' },
  lastUpdated: { text: '最后更新' },
  sidebarMenuLabel: '菜单',
  returnToTopLabel: '回到顶部',
  darkModeSwitchLabel: '外观',
  lightModeSwitchTitle: '切换到浅色',
  darkModeSwitchTitle: '切换到深色',
  footer: {
    message: '以 Apache-2.0 许可证开源。',
    copyright: 'Copyright © 2026 drrehearsal contributors'
  }
}

const enTheme = {
  logo: '/logo.svg',
  siteTitle: 'drrehearsal',
  search: { provider: 'local' as const },
  editLink: {
    pattern: `${repo}/edit/main/docs/:path`,
    text: 'Edit this page on GitHub'
  },
  label: 'English',
  selectText: 'Languages',
  nav: [
    { text: 'Guide', link: '/en/getting-started', activeMatch: '^/en/(getting-started|walkthrough|drill-spec)' },
    { text: 'Architecture', link: '/en/architecture', activeMatch: '^/en/(architecture|transports|evidence|design)' },
    { text: 'Roadmap', link: '/en/roadmap' },
    { text: '简体中文', link: '/' },
    { text: 'GitHub', link: repo }
  ],
  sidebar: [
    {
      text: 'Start',
      items: [
        { text: 'Overview', link: '/en/' },
        { text: 'Getting started', link: '/en/getting-started' },
        { text: 'A full drill', link: '/en/walkthrough' }
      ]
    },
    {
      text: 'Understand',
      items: [
        { text: 'Architecture', link: '/en/architecture' },
        { text: 'Transports', link: '/en/transports' },
        { text: 'Evidence', link: '/en/evidence' },
        { text: 'Index and comparison', link: '/en/store' },
        { text: 'Signatures and approvals', link: '/en/trust' },
        { text: 'Console and bundles', link: '/en/console' },
        { text: 'YAML as a diagram', link: '/en/visualize' }
      ]
    },
    {
      text: 'Reference',
      items: [
        { text: 'Drill spec', link: '/en/drill-spec' },
        { text: 'Design notes', link: '/en/design' }
      ]
    },
    {
      text: 'Project',
      items: [
        { text: 'Roadmap and comparison', link: '/en/roadmap' },
        { text: 'Releases', link: `${repo}/releases` }
      ]
    }
  ],
  outline: { level: [2, 3], label: 'On this page' },
  docFooter: { prev: 'Previous', next: 'Next' },
  lastUpdated: { text: 'Last updated' },
  sidebarMenuLabel: 'Menu',
  returnToTopLabel: 'Return to top',
  darkModeSwitchLabel: 'Appearance',
  lightModeSwitchTitle: 'Switch to light',
  darkModeSwitchTitle: 'Switch to dark',
  footer: {
    message: 'Released under the Apache-2.0 License.',
    copyright: 'Copyright © 2026 drrehearsal contributors'
  }
}

export default defineConfig({
  base: '/drrehearsal/',
  title: 'drrehearsal',
  description: 'Disaster recovery drills as code, with evidence you can audit.',
  cleanUrls: true,
  lastUpdated: true,
  head: [
    ['link', { rel: 'icon', type: 'image/svg+xml', href: '/drrehearsal/logo.svg' }],
    ['meta', { name: 'theme-color', content: '#0f172a' }],
    ['meta', { property: 'og:type', content: 'website' }],
    ['meta', { property: 'og:title', content: 'drrehearsal — 容灾演练即代码' }],
    [
      'meta',
      {
        property: 'og:description',
        content: '把容灾切换写成版本化的 YAML，跑出可测量的 RTO/RPO 和可审计的哈希证据链。单个 Go 二进制。'
      }
    ],
    ['meta', { property: 'og:url', content: site }],
    ['meta', { name: 'twitter:card', content: 'summary_large_image' }]
  ],
  themeConfig: {
    logo: '/logo.svg',
    siteTitle: 'drrehearsal',
    socialLinks: [{ icon: 'github', link: repo }]
  },
  locales: {
    root: {
      label: '简体中文',
      lang: 'zh-CN',
      themeConfig: zhTheme
    },
    en: {
      label: 'English',
      lang: 'en-US',
      link: '/en/',
      themeConfig: enTheme
    }
  }
})
