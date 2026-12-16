// The panel-owned private registry catalogue (P10 T3). These calls go to
// /api/v1/docker/registries, which is a panel route, not an agent proxy: the
// password is sealed in the panel database and never leaves it except as the
// one-request credential the BFF injects into a pull or push.
import { request } from '../api'

export interface DockerRegistryView {
  id: string
  url: string
  name: string
  username: string
  has_password: boolean
  builtin: boolean
  insecure?: boolean
  created_at?: string
  updated_at?: string
  last_used_at?: string
  credential_error?: string
}

export interface DockerRegistryInput {
  url: string
  name: string
  username: string
  password: string
}

interface RegistryListEnvelope {
  registries?: DockerRegistryView[]
}

interface RegistryEnvelope {
  registry?: DockerRegistryView
}

const READ_TIMEOUT_MS = 20_000
const WRITE_TIMEOUT_MS = 30_000

export async function listDockerRegistries(): Promise<DockerRegistryView[]> {
  const body = await request<RegistryListEnvelope>(
    '/api/v1/docker/registries',
    {},
    READ_TIMEOUT_MS,
  )
  return body?.registries ?? []
}

export async function createDockerRegistry(
  input: DockerRegistryInput,
): Promise<DockerRegistryView> {
  const body = await request<RegistryEnvelope>(
    '/api/v1/docker/registries',
    { method: 'POST', body: JSON.stringify(input) },
    WRITE_TIMEOUT_MS,
  )
  return unwrap(body)
}

export async function updateDockerRegistry(
  id: string,
  input: DockerRegistryInput,
): Promise<DockerRegistryView> {
  const body = await request<RegistryEnvelope>(
    `/api/v1/docker/registries/${encodeURIComponent(id)}`,
    { method: 'PUT', body: JSON.stringify(input) },
    WRITE_TIMEOUT_MS,
  )
  return unwrap(body)
}

export async function deleteDockerRegistry(id: string): Promise<void> {
  await request(
    `/api/v1/docker/registries/${encodeURIComponent(id)}`,
    { method: 'DELETE' },
    WRITE_TIMEOUT_MS,
  )
}

function unwrap(body: RegistryEnvelope | null): DockerRegistryView {
  if (!body?.registry) throw new Error('面板没有返回仓库记录')
  return body.registry
}

// describeRegistryError maps the panel codes onto the same explanations the API
// uses, because describeDockerError's hints are agent-oriented.
export function describeRegistryError(error: unknown): string {
  const code = (error as { code?: string })?.code ?? ''
  const message = error instanceof Error ? error.message : String(error)
  switch (code) {
    case 'registry_invalid':
      return `仓库地址无效：${message}`
    case 'registry_conflict':
      return '这个仓库地址已经存在'
    case 'registry_builtin':
      return 'Docker Hub 是内置仓库，不能删除或改地址；可以保存凭据'
    case 'registry_key_missing':
      return '凭据不可解密：恢复 state/secrets/docker-registry.key 后再试'
    case 'registry_not_found':
      return '仓库不存在或没有保存密码'
    default:
      return message
  }
}

// registryHost normalizes the host an image reference points at. It mirrors the
// panel's docker.io alias rule so the push form can preselect a saved row.
export function registryHost(reference: string): string {
  const first = reference.trim().toLowerCase().split('/')[0]
  if (first === 'index.docker.io' || first === 'registry-1.docker.io' || first === 'docker.io') {
    return 'docker.io'
  }
  return first.includes('.') || first.includes(':') || first === 'localhost' ? first : ''
}
