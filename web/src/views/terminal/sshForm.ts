// Pure validation rules for the SSH target form. Keeping them out of the SFC
// lets the form use UiForm rules and lets tests exercise the port and
// credential boundaries without mounting the dialog.

export interface SshCredentialForm {
  authType: 'password' | 'key'
  password: string
  privateKey: string
}

export function sshPortIssue(value: number | string): string {
  const raw = String(value ?? '').trim()
  if (!raw) return '请输入端口'
  if (!/^\d+$/.test(raw)) return '端口需为 1 到 65535 的整数'
  const port = Number(raw)
  if (!Number.isInteger(port) || port < 1 || port > 65535) {
    return '端口需为 1 到 65535 的整数'
  }
  return ''
}

export function sshCredentialIssue(form: SshCredentialForm, keepsExisting = false): string {
  if (keepsExisting) return ''
  if (form.authType === 'password') {
    return form.password ? '' : '请输入 SSH 密码，或改用私钥认证'
  }
  const key = form.privateKey.trim()
  if (!key) return '请粘贴未加密的 OpenSSH 私钥'
  if (!/^-----BEGIN (?!ENCRYPTED)[A-Z0-9 ]*PRIVATE KEY-----/.test(key)) {
    return '私钥需为 PEM/OpenSSH 格式（以 -----BEGIN ... PRIVATE KEY----- 开头）'
  }
  return ''
}
