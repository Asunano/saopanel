// The Docker page's in-page tabs. Keeping the list in one module (rather than
// inside index.vue) lets the router and the source-level contract tests agree on
// the exact key/title pairs, and gives later features one place to append a tab
// without editing the page shell.

export interface DockerTab {
  key: string
  title: string
}

export const DOCKER_TABS: DockerTab[] = [
  { key: 'overview', title: '总览' },
  { key: 'containers', title: '容器' },
  { key: 'online-images', title: '线上镜像' },
  { key: 'images', title: '本地镜像' },
  { key: 'networks', title: '网络' },
  { key: 'volumes', title: '存储卷' },
  { key: 'compose', title: '容器编排' },
  { key: 'registries', title: '仓库' },
  { key: 'settings', title: '设置' },
]

export const DOCKER_TAB_KEYS = new Set(DOCKER_TABS.map((item) => item.key))

export function dockerTab(key: string | undefined): DockerTab {
  const found = DOCKER_TABS.find((item) => item.key === key)
  return found ?? DOCKER_TABS[0]
}
