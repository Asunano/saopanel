// Clipboard with a fallback. navigator.clipboard needs a secure context, and
// a panel reached over plain HTTP on a LAN address is not one — the hidden
// textarea path is what makes "复制" work there. Failure is reported, never
// swallowed: a button that silently does nothing is worse than no button.

export async function copyText(text: string): Promise<boolean> {
  if (!text) return false
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    // Fall through to execCommand.
  }
  try {
    const area = document.createElement('textarea')
    area.value = text
    area.setAttribute('readonly', '')
    // Off-screen, not hidden by display:none: a detached or hidden field
    // cannot be selected, so the copy would fail.
    area.style.position = 'fixed'
    area.style.top = '-9999px'
    area.style.opacity = '0'
    document.body.appendChild(area)
    area.select()
    const ok = document.execCommand('copy')
    document.body.removeChild(area)
    return ok
  } catch {
    return false
  }
}
