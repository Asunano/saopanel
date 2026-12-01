export interface TreeNode {
  path: string
  name: string
  zone?: string
  write?: boolean
  children: TreeNode[] | null
  expanded: boolean
  loading: boolean
  error: string
}

export function baseName(path: string): string {
  const trimmed = path.replace(/\/+$/, '')
  const index = trimmed.lastIndexOf('/')
  return index <= 0 ? trimmed || '/' : trimmed.slice(index + 1)
}

export function under(path: string, root: string): boolean {
  if (!path) return false
  return path === root || path.startsWith(root.endsWith('/') ? root : `${root}/`)
}

export function makeNode(path: string, zone?: string, write?: boolean): TreeNode {
  return {
    path,
    name: baseName(path),
    zone,
    write,
    children: null,
    expanded: false,
    loading: false,
    error: '',
  }
}
