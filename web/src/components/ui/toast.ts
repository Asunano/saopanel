// Message is a function, not a tag, so it cannot go through the resolver —
// this is the only place that imports it, plus the one stylesheet it needs.
// Pages call toast.success / toast.error instead of reaching for Arco.
import type { App } from 'vue'
import Message from '@arco-design/web-vue/es/message'
import '@arco-design/web-vue/es/message/style/css.js'
import { localizeApiMessage } from '../../errors'

/**
 * bindToast hands Message the app context, once, before the first toast.
 *
 * Arco's own doc for Message says it plainly: called by import, the component
 * "没有办法获取当前的 Vue Context", so `Message._context = app._context` has to
 * be assigned by hand. Without it the message tree renders on Vue's empty app
 * context — no `app.config.errorHandler`, no `app.provide`, no globally
 * registered components. Nothing in this panel depends on that today (content is
 * a plain string and Message resolves its icons from its own `components`
 * option), so the visible behaviour is identical; the line is here so the next
 * thing that does depend on it does not silently fail.
 */
export function bindToast(app: App): void {
  Message._context = app._context
}

// One fixed id per kind. Arco's MessageManger.add() turns a call that reuses a
// live id into an update of the message already on screen, so a burst of
// failures is one toast showing the newest text instead of a column of stale
// ones. The kinds stay separate on purpose: a success next to an error is
// information, not noise. Message.clear() is never used — it would take the
// success that just appeared down with the errors.
const ID = {
  success: 'saopanel-toast-success',
  error: 'saopanel-toast-error',
  warning: 'saopanel-toast-warning',
  info: 'saopanel-toast-info',
} as const

// Arco's own default, passed explicitly: update() derives `resetOnUpdate` from
// the presence of a duration, and only that flag restarts the auto-close timer.
// Without it a toast that replaces an older one inherits the older one's
// remaining time and can vanish the moment it appears.
const DURATION = 3000

export const toast = {
  success: (text: string) => Message.success({ id: ID.success, content: text, duration: DURATION }),
  error: (text: string) => Message.error({ id: ID.error, content: text, duration: DURATION }),
  warning: (text: string) => Message.warning({ id: ID.warning, content: text, duration: DURATION }),
  info: (text: string) => Message.info({ id: ID.info, content: text, duration: DURATION }),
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
  const coded = e as { code?: unknown; message?: unknown }
  let text: string
  if (typeof coded?.code === 'string' && typeof coded?.message === 'string') {
    const raw = coded.message
    text = localizeApiMessage(coded.code, raw)
    // A known code explains itself now; only an untranslated backend message
    // keeps the code prefix, because that is the only handle for a bug report.
    if (text === raw.trim() && /[A-Za-z]/.test(text)) text = `${coded.code}: ${text}`
  } else if (e instanceof Error) {
    text = e.message
  } else {
    text = String(e)
  }
  const line = prefix ? `${prefix}：${text}` : text
  // Same fixed id as toast.error: a second failure replaces the first.
  toast.error(line)
  return line
}
