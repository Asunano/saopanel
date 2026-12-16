// The password policy is enforced by internal/auth.ValidatePassword. The UI
// mirrors it only to fail before a round trip; the server remains authoritative.

export const PASSWORD_POLICY_HINT =
  '至少 10 位，且包含大小写、数字、符号中的至少三类，不能包含用户名'

export const PASSWORD_POLICY_TEXT = `密码不符合要求：${PASSWORD_POLICY_HINT}`

// passwordPolicyError returns the exact server policy sentence, or an empty
// string when the password is acceptable.
export function passwordPolicyError(password: string, username = ''): string {
  if (password.length < 10 || password.length > 200) return PASSWORD_POLICY_TEXT
  const name = username.trim().toLowerCase()
  if (name && password.toLowerCase().includes(name)) return PASSWORD_POLICY_TEXT
  let lower = false
  let upper = false
  let digit = false
  let symbol = false
  for (const ch of password) {
    if (/\p{Ll}/u.test(ch)) lower = true
    else if (/\p{Lu}/u.test(ch)) upper = true
    else if (/\p{Nd}/u.test(ch)) digit = true
    else symbol = true
  }
  if ([lower, upper, digit, symbol].filter(Boolean).length < 3) {
    return PASSWORD_POLICY_TEXT
  }
  return ''
}
