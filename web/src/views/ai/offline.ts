import type { Banner } from '../../composables/useChatStream'

export type ProviderState =
  | 'loading'
  | 'ready'
  | 'empty'
  | 'invalid'
  | 'unavailable'
  | 'unauthorized'
  // 403 from /api/ai/*: the role, not the configuration, is the problem.
  | 'forbidden'
  | 'error'

// The client speaks the OpenAI-compatible API only. base_url_valid is the
// server's endpoint.NormalizeBaseURL result: a legacy row with a bare host,
// /v1beta or query is not usable even if its kind is openai.
export function isUsableProvider(provider: {
  kind: string
  base_url_valid?: boolean
}): boolean {
  if (provider.kind !== 'openai' && provider.kind !== 'ollama') return false
  return provider.base_url_valid !== false
}

// When a transcript exists but no model is usable, the page must say so and
// offer settings. The chat-level banner wins when there is one (for example the
// last turn failed with provider_unauthorized).
export function offlineBannerFor(
  state: ProviderState,
  hasMessages: boolean,
  hasBanner: boolean,
): Banner | null {
  if (hasBanner) return null
  // A permission problem is not a transient read failure, and it is worth
  // saying even on an empty transcript: retrying can never fix it.
  if (state === 'forbidden') {
    return {
      code: 'admin_required',
      kind: 'fatal',
      title: '需要管理员权限',
      message: 'AI 助手只对管理员开放；当前账号没有 /api/ai 的访问权限，重试不会改变这一点。',
      action: 'none',
    }
  }
  // loading is not an error: a refresh in flight must not paint a red banner.
  if (state === 'ready' || state === 'loading' || !hasMessages) return null
  if (state === 'unauthorized') {
    return {
      code: 'login_required',
      kind: 'fatal',
      title: '登录已失效，请重新登录',
      message: '这次没读到模型配置；重新登录后历史消息还在，不需要重新配置模型。',
      action: 'login',
    }
  }
  if (state === 'invalid') {
    return {
      code: 'provider_base_url_invalid',
      kind: 'settings',
      title: '模型地址不合规',
      message: '当前启用的模型地址不带合法的 /v1；到「模型」里停用它，或删掉后重新添加。',
      action: 'settings',
    }
  }
  if (state === 'empty') {
    return {
      code: 'provider_not_configured',
      kind: 'settings',
      title: '模型已停用或不可用',
      message: '当前没有可用的模型，历史消息还在；到「模型」里启用一个地址合规的模型就能继续。',
      action: 'settings',
    }
  }
  if (state === 'unavailable') {
    return {
      code: 'provider_list_failed',
      kind: 'settings',
      title: 'AI 模块未启用',
      message: '这次没读到模型列表；请先在模块配置里启用 AI，再来配置模型。',
      action: 'settings',
    }
  }
  return {
    code: 'provider_list_failed',
    kind: 'error',
    title: '读取模型配置失败',
    message: '这次没读到模型列表，不能断言 AI 模块没开；请在「模型」里重试。',
    action: 'settings',
    settingsLabel: '去模型重试',
  }
}
