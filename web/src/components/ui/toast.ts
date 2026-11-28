// Message is a function, not a tag, so it cannot go through the resolver —
// this is the only place that imports it, plus the one stylesheet it needs.
// Pages call toast.success / toast.error instead of reaching for Arco.
import Message from '@arco-design/web-vue/es/message'
import '@arco-design/web-vue/es/message/style/css.js'

export const toast = {
  success: (text: string) => Message.success(text),
  error: (text: string) => Message.error(text),
  warning: (text: string) => Message.warning(text),
  info: (text: string) => Message.info(text),
}

/**
 * reportError turns whatever an api call threw into one toast.
 *
 * Every module's client throws an error with a `code` and a message, and the
 * form of that pair is what the operator needs to see; the alternative used to
 * be a red block growing inside the page, which then pushed the form down and
 * stayed there until the next submit. A toast says the same thing and gets out
 * of the layout. Errors that belong to the page itself (it could not load) or
 * to one field stay inline — see web/README.md.
 */
export function reportError(e: unknown, prefix = ''): string {
  const withCode = e as { code?: unknown; message?: unknown }
  let text: string
  if (typeof withCode?.code === 'string' && typeof withCode?.message === 'string') {
    text = `${withCode.code}: ${withCode.message}`
  } else if (e instanceof Error) {
    text = e.message
  } else {
    text = String(e)
  }
  const line = prefix ? `${prefix}：${text}` : text
  Message.error(line)
  return line
}
