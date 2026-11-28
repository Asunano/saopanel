// A deliberately small markdown subset for assistant answers: fenced code,
// #/##/### headings, -/* and 1. lists, inline `code` and **bold**. No library,
// no v-html: the parser returns blocks and the component renders them, so text
// nodes stay escaped by Vue.
//
// An unclosed fence is treated as a code block through the end of the input,
// which is what makes streaming answers render as code while they arrive.

export type Inline = { kind: 'text' | 'code' | 'strong'; text: string }

export type Block =
  | { kind: 'code'; lang: string; text: string }
  | { kind: 'heading'; level: number; inlines: Inline[] }
  | { kind: 'paragraph'; inlines: Inline[] }
  | { kind: 'list'; ordered: boolean; items: Inline[][] }
  | { kind: 'table'; header: Inline[][]; rows: Inline[][][] }

const FENCE = /^```([\w+#.-]*)\s*$/
const HEADING = /^(#{1,3})\s+(.*)$/
const UL = /^\s*[-*]\s+(.*)$/
const OL = /^\s*\d+\.\s+(.*)$/
const TABLE_SEP = /^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$/

function tableCells(line: string): string[] {
  let body = line.trim()
  if (body.startsWith('|')) body = body.slice(1)
  if (body.endsWith('|')) body = body.slice(0, -1)
  return body.split('|').map((cell) => cell.trim())
}

/** parseInline splits one line into text, code and bold runs. */
export function parseInline(text: string): Inline[] {
  const out: Inline[] = []
  const re = /`([^`\n]+)`|\*\*([^*\n]+)\*\*/g
  let last = 0
  for (const match of text.matchAll(re)) {
    if (match.index > last) out.push({ kind: 'text', text: text.slice(last, match.index) })
    if (match[1] !== undefined) out.push({ kind: 'code', text: match[1] })
    else out.push({ kind: 'strong', text: match[2] })
    last = match.index + match[0].length
  }
  if (last < text.length) out.push({ kind: 'text', text: text.slice(last) })
  return out.length ? out : [{ kind: 'text', text }]
}

/** parseMarkdown turns an answer into blocks the template can render. */
export function parseMarkdown(source: string): Block[] {
  const lines = source.replace(/\r\n/g, '\n').split('\n')
  const blocks: Block[] = []
  let paragraph: string[] = []
  let list: { ordered: boolean; items: Inline[][] } | null = null

  const flush = () => {
    if (paragraph.length) {
      blocks.push({ kind: 'paragraph', inlines: parseInline(paragraph.join('\n')) })
      paragraph = []
    }
    if (list) {
      blocks.push({ kind: 'list', ordered: list.ordered, items: list.items })
      list = null
    }
  }

  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i]

    const fence = FENCE.exec(line)
    if (fence) {
      flush()
      const body: string[] = []
      i += 1
      while (i < lines.length && !FENCE.test(lines[i])) {
        body.push(lines[i])
        i += 1
      }
      // A missing closing fence is fine: the block simply runs to the end.
      blocks.push({ kind: 'code', lang: fence[1] ?? '', text: body.join('\n') })
      continue
    }

    if (!line.trim()) {
      flush()
      continue
    }

    const heading = HEADING.exec(line)
    if (heading) {
      flush()
      blocks.push({ kind: 'heading', level: heading[1].length, inlines: parseInline(heading[2]) })
      continue
    }

    // A markdown table is a header row followed by a |---| separator. The panel
    // renders it as a real table: model answers use tables constantly, and raw
    // pipe rows are unreadable on the narrow mobile layout.
    if (line.includes('|') && i + 1 < lines.length && TABLE_SEP.test(lines[i + 1])) {
      flush()
      const header = tableCells(line).map(parseInline)
      const rows: Inline[][][] = []
      i += 2
      while (i < lines.length && lines[i].includes('|') && lines[i].trim()) {
        rows.push(tableCells(lines[i]).map(parseInline))
        i += 1
      }
      blocks.push({ kind: 'table', header, rows })
      i -= 1
      continue
    }

    const ul = UL.exec(line)
    const ol = OL.exec(line)
    if (ul || ol) {
      const ordered = Boolean(ol)
      if (paragraph.length) flush()
      if (!list || list.ordered !== ordered) {
        if (list) flush()
        list = { ordered, items: [] }
      }
      list.items.push(parseInline((ul ?? ol)![1]))
      continue
    }

    if (list) flush()
    paragraph.push(line)
  }

  flush()
  return blocks
}
