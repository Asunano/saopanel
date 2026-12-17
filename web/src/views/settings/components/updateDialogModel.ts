// Pure helpers for UpdateDialog. Keeping the error copy and the running-task
// lookup out of the SFC leaves the dialog inside the script budget and makes
// the restore rule testable without mounting the modal.

import { ApiError } from '../../../api'

export function updateMessageOf(e: unknown): string {
  if (e instanceof ApiError && e.status === 403) return '只有管理员可以检查更新'
  if (e instanceof ApiError && e.status === 429) return '检查过于频繁，请稍后再试'
  if (e instanceof ApiError && e.status === 409) {
    switch (e.code) {
      case 'update_url_empty':
        return '未配置更新源地址，请在 设置 → 更新 中填写'
      case 'update_pubkey_missing':
        return '未配置发布公钥，请在 设置 → 更新 中填写'
      case 'update_disabled':
        return '自动检查已关闭（可在 设置 → 更新 中开启）'
      case 'update_in_progress':
        return '已有更新检查正在进行，请稍后再试'
      default:
        return e.message
    }
  }
  return e instanceof Error ? e.message : '检查更新失败'
}

export function readableUpdateStatus(raw: string): string {
  if (!raw) return ''
  if (raw.includes('signature')) return '发布清单签名校验失败：公钥不匹配或文件被修改'
  if (raw.includes('channel') && raw.includes('does not match')) return '发布源通道与当前设置不一致'
  if (raw.includes('no package for this architecture')) return '发布源没有当前架构的安装包'
  if (raw.includes('downgrade')) return '发布源版本低于当前安装，已阻止降级'
  if (raw.includes('status 404')) return '发布源返回 404，请检查清单地址'
  if (raw.includes('status ')) return `发布源返回异常状态：${raw}`
  if (
    raw.includes('no such host') ||
    raw.includes('connection') ||
    raw.includes('timeout') ||
    raw.includes('context canceled') ||
    raw.includes('deadline')
  ) {
    return '无法连接发布源，请检查 DNS、代理或网络'
  }
  return raw
}
