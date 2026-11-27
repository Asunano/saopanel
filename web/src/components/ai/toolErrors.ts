// Tool failures cross the wire as a plain result body: either
// "error <code>: <msg>" (invoke), "<code>: <msg>" (loop validation) or a JSON
// error envelope. The card should show a Chinese failure class first and keep
// the server's original code/message one level down, not paste a raw English
// string into the transcript.

export interface ToolFailure {
  code: string
  type: string
  message: string
  raw: string
}

const failureCopy: Record<string, { type: string; message: string }> = {
  args_invalid: {
    type: '参数错误',
    message: '工具参数缺失或格式不符合要求。',
  },
  outside_tool_roots: {
    type: '路径超出范围',
    message: '该路径不在模块允许访问的目录内。',
  },
  tool_roots_undeclared: {
    type: '未声明访问目录',
    message: '模块没有配置可访问目录，路径检查未通过。',
  },
  tool_not_allowed: {
    type: '工具不可用',
    message: '当前策略不允许调用这个工具。',
  },
  module_disabled: {
    type: '模块未启用',
    message: '该工具所属模块当前处于停用状态。',
  },
  database_admin_required: {
    type: '权限不足',
    message: '该操作需要管理员角色，当前身份无权执行。',
  },
  permission_denied: {
    type: '权限不足',
    message: '当前身份没有执行该操作的权限。',
  },
  forbidden: {
    type: '禁止访问',
    message: '服务器拒绝了这个工具请求。',
  },
  approval_args_too_large: {
    type: '参数过大',
    message: '参数超过审批允许的大小，操作没有执行。',
  },
  approval_expired: {
    type: '审批过期',
    message: '审批已过期，操作没有执行。',
  },
  approval_already_decided: {
    type: '重复审批',
    message: '这次审批已经处理过，不能重复执行。',
  },
  approval_session_lost: {
    type: '审批会话丢失',
    message: '审批记录还在，但原会话已经不可用。',
  },
  single_turn_tool_limit: {
    type: '调用额度用完',
    message: '本轮的这些工具调用已经达到上限。',
  },
  limit_request_denied: {
    type: '额度申请被拒',
    message: '本轮额外调用额度已经达到硬上限，不能继续增加。',
  },
  tool_call_id_missing: {
    type: '调用缺少标识',
    message: '工具调用缺少 call id，无法安全执行。',
  },
  session_tool_limit: {
    type: '会话额度用完',
    message: '当前会话累计的工具调用已经达到上限。',
  },
  turn_timeout: {
    type: '执行超时',
    message: '本轮在时限内没有完成，已经返回的结果保留。',
  },
  internal: {
    type: '工具内部错误',
    message: '工具执行时发生了内部错误。',
  },
  not_found: {
    type: '目标不存在',
    message: '要访问的目标不存在或已经被移走。',
  },
}

function copyFor(code: string): { type: string; message: string } {
  return failureCopy[code] ?? {
    type: '工具执行失败',
    message: code ? `工具返回错误（${code}）。` : '工具没有返回可识别的错误类型。',
  }
}

function fromEnvelope(text: string): { code: string; message: string } | null {
  if (!text.trim().startsWith('{')) return null
  try {
    const value = JSON.parse(text) as Record<string, unknown>
    const error = value.error
    const nested = error && typeof error === 'object' && !Array.isArray(error)
      ? (error as Record<string, unknown>)
      : null
    const code = String(
      (typeof error === 'string' ? error : '') || nested?.code || value.code || '',
    ).trim()
    if (!code) return null
    const message = String(
      nested?.message || nested?.msg || value.message || value.msg || '',
    ).trim()
    return { code, message }
  } catch {
    return null
  }
}

export function parseToolFailure(result: string | undefined): ToolFailure {
  const raw = (result ?? '').trim()
  const envelope = fromEnvelope(raw)
  if (envelope) {
    return { code: envelope.code, raw, ...copyFor(envelope.code) }
  }
  const match = raw.match(/^(?:error\s+)?([a-z][a-z0-9_]*)\s*:\s*([\s\S]*)$/i)
  if (match) {
    const code = match[1].toLowerCase()
    return { code, raw, ...copyFor(code) }
  }
  if (/denied|rejected/i.test(raw) && /user|approval/i.test(raw)) {
    return {
      code: 'denied',
      type: '已拒绝',
      message: '你拒绝了这次操作，工具没有执行。',
      raw,
    }
  }
  return {
    code: '',
    type: '工具执行失败',
    message: raw && /[\u4e00-\u9fff]/.test(raw) ? raw : '工具没有返回可识别的错误信息。',
    raw,
  }
}
