// Clamp paged lists so deleting the last row on the last page (or a status
// change shrinking a filtered set) never leaves an out-of-range empty page.

export function pageCountOf(total: number, pageSize: number): number {
  return Math.max(1, Math.ceil(Math.max(0, total) / Math.max(1, pageSize)))
}

export function clampPage(page: number, total: number, pageSize: number): number {
  const current = Number.isFinite(page) ? Math.floor(page) : 1
  return Math.min(Math.max(1, current), pageCountOf(total, pageSize))
}

export function pageSlice<T>(items: T[], page: number, pageSize: number): T[] {
  const safePage = clampPage(page, items.length, pageSize)
  const start = (safePage - 1) * pageSize
  return items.slice(start, start + pageSize)
}
