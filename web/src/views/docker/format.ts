import type {
  DockerContainer,
  DockerImage,
  DockerNetwork,
  DockerPort,
  DockerPruneResult,
  DockerVolume,
} from '../../api/docker'

const BYTE_UNITS = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']

export function formatBytes(value: number | undefined): string {
  if (!value || value < 0) return '0 B'
  let size = value
  let unit = 0
  while (size >= 1024 && unit < BYTE_UNITS.length - 1) {
    size /= 1024
    unit += 1
  }
  return `${size.toFixed(unit === 0 ? 0 : 1)} ${BYTE_UNITS[unit]}`
}

export function formatPercent(value: number | undefined): string {
  return `${Number.isFinite(value) ? (value ?? 0).toFixed(1) : '0.0'}%`
}

export function formatUnix(seconds: number | undefined): string {
  if (!seconds) return '—'
  return new Date(seconds * 1000).toLocaleString('zh-CN', { hour12: false })
}

export function formatDockerTime(value: string | undefined): string {
  if (!value || value.startsWith('0001-01-01')) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString('zh-CN', { hour12: false })
}

export function shortID(id: string): string {
  return id.length > 12 ? id.slice(0, 12) : id
}

export function containerState(state: string): { label: string; color: string } {
  switch (state) {
    case 'running':
      return { label: '运行中', color: 'green' }
    case 'paused':
      return { label: '已暂停', color: 'orange' }
    case 'restarting':
      return { label: '重启中', color: 'blue' }
    case 'exited':
      return { label: '已停止', color: 'gray' }
    case 'created':
      return { label: '已创建', color: 'arcoblue' }
    case 'dead':
      return { label: '异常', color: 'red' }
    default:
      return { label: state || '未知', color: 'gray' }
  }
}

export function stateTone(state: string): 'success' | 'warning' | 'danger' | 'info' | 'neutral' {
  switch (state) {
    case 'running':
      return 'success'
    case 'paused':
    case 'restarting':
      return 'warning'
    case 'dead':
      return 'danger'
    case 'created':
      return 'info'
    default:
      return 'neutral'
  }
}

export function healthTone(
  health: string | undefined,
): 'success' | 'warning' | 'danger' | 'neutral' {
  if (health === 'healthy') return 'success'
  if (health === 'unhealthy') return 'danger'
  if (health === 'starting') return 'warning'
  return 'neutral'
}

export function healthLabel(health: string | undefined): string {
  if (health === 'healthy') return '健康检查通过'
  if (health === 'unhealthy') return '健康检查失败'
  if (health === 'starting') return '健康检查中'
  return ''
}

export function portLabel(port: DockerPort): string {
  const host = port.ip && port.ip !== '0.0.0.0' && port.ip !== '::' ? `${port.ip}:` : ''
  if (port.public_port) return `${host}${port.public_port} → ${port.private_port}/${port.type}`
  return `${port.private_port}/${port.type}`
}

export function portsText(ports: DockerPort[] | undefined): string[] {
  return (ports ?? []).map(portLabel)
}

export function imageReference(image: DockerImage): string {
  return image.repo_tags?.[0] || image.id
}

// One wording for every bulk-cleanup toast: count is the useful number when
// Docker names the removed objects, reclaimed space when it does not.
export function pruneMessage(noun: string, result: DockerPruneResult): string {
  const deleted = result.deleted ?? []
  if (!deleted.length) {
    // Build cache often reclaims bytes without naming individual records.
    return result.space_reclaimed
      ? `清理完成，释放 ${formatBytes(result.space_reclaimed)}`
      : `没有可清理的${noun}`
  }
  return `已清理 ${deleted.length} 个${noun}，释放 ${formatBytes(result.space_reclaimed)}`
}

export function composeName(container: DockerContainer): string {
  if (!container.compose_project) return ''
  return container.compose_service
    ? `${container.compose_project} / ${container.compose_service}`
    : container.compose_project
}

// P10 T6: IPv4 first, because that is the address an operator actually dials.
// A multi-subnet network shows the first plus "+N"; the full list travels in
// the title attribute so nothing is hidden.
export function networkSubnet(network: DockerNetwork): string {
  const configs = network.ipam ?? []
  if (!configs.length) return '—'
  const ipv4 = configs.find((item) => (item.subnet ?? '').includes('.')) ?? configs[0]
  const suffix = configs.length > 1 ? ` +${configs.length - 1}` : ''
  return `${ipv4.subnet || '—'}${suffix}`
}

export function networkSubnetTitle(network: DockerNetwork): string {
  return (network.ipam ?? [])
    .map((item) => [item.subnet, item.gateway].filter(Boolean).join(' → '))
    .join('\n')
}

export function networkGateway(network: DockerNetwork): string {
  const configs = network.ipam ?? []
  if (!configs.length) return '—'
  const ipv4 = configs.find((item) => (item.gateway ?? '').includes('.')) ?? configs[0]
  return ipv4.gateway || '—'
}

export function labelsText(labels: Record<string, string> | undefined): string {
  const entries = Object.entries(labels ?? {})
  if (!entries.length) return '—'
  return entries.map(([key, value]) => (value ? `${key}=${value}` : key)).join(', ')
}

export function labelsTitle(labels: Record<string, string> | undefined): string {
  const text = labelsText(labels)
  return text === '—' ? '' : text
}

export function formatCreated(value: string | undefined): string {
  if (!value || value.startsWith('0001-01-01')) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return '—'
  return date.toLocaleString('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}

// P10 T7: a volume's owners are chips with a hard cap; the caller keeps the
// full list for the title.
export function volumeUsedByNames(volume: DockerVolume): string[] {
  return volume.used_by ?? []
}

export function isAnonymousVolume(volume: DockerVolume): boolean {
  return !!volume.anonymous
}
