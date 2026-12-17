// Split attributes written on a UiInput / UiInputPassword / UiTextarea into
// the ones the wrapper element takes and the ones the real control must take.
//
// Arco's Input and Textarea apply fallthrough attributes to their wrapper
// <span>; only their own inputAttrs / textareaAttrs prop reaches the real
// <input> / <textarea>. Attributes a form or accessibility layer writes on the
// wrapper — names, autocomplete hints, validation constraints and aria-* —
// therefore have to be moved into that prop. A caller's own inputAttrs /
// input-attrs object is merged first so both spellings work, and an attribute
// written directly on the wrapper wins over the same key in that object.

const CONTROL_NATIVE_ATTRS = new Set([
  'autocapitalize',
  'autocomplete',
  'autocorrect',
  'autofocus',
  'dirname',
  'enterkeyhint',
  'form',
  'inputmode',
  'list',
  'max',
  'maxlength',
  'min',
  'minlength',
  'name',
  'pattern',
  'required',
  'spellcheck',
  'step',
  'tabindex',
])

function isControlAttr(name: string): boolean {
  return name === 'id' || name.startsWith('aria-') || CONTROL_NATIVE_ATTRS.has(name.toLowerCase())
}

export function splitControlAttrs(
  attrs: Record<string, unknown>,
  ownKeys: string[],
): { wrapper: Record<string, unknown>; control: Record<string, unknown> } {
  const control: Record<string, unknown> = {}
  for (const key of ownKeys) {
    const own = attrs[key]
    if (own && typeof own === 'object' && !Array.isArray(own)) Object.assign(control, own)
  }
  const wrapper: Record<string, unknown> = {}
  for (const [name, value] of Object.entries(attrs)) {
    if (ownKeys.includes(name)) continue
    if (isControlAttr(name)) control[name] = value
    else wrapper[name] = value
  }
  return { wrapper, control }
}
