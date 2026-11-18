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
