import type {
  DockerContainer,
  DockerImage,
  DockerPort,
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

export function composeName(container: DockerContainer): string {
  if (!container.compose_project) return ''
  return container.compose_service
    ? `${container.compose_project} / ${container.compose_service}`
    : container.compose_project
}
