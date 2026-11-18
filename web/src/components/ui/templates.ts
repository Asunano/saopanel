import type { Component } from 'vue'
import DetailPage from './DetailPage.vue'
import FormPage from './FormPage.vue'
import ListPage from './ListPage.vue'

// The three page kinds a ui.yaml page may declare. This table is the only
// place that maps a kind to a skeleton: the backend sends `page: list|form|
// detail` for a declarative page, ModuleView asks for the component, and no
// page in between gets to improvise a fourth layout. A page that declares
// nothing is a list — the common case for an admin shell.
export type PageKind = 'list' | 'form' | 'detail'

const TEMPLATES: Record<PageKind, Component> = {
  list: ListPage,
  form: FormPage,
  detail: DetailPage,
}

/** resolveTemplate maps a declared page type to its skeleton; unknown → list. */
export function resolveTemplate(kind?: string): Component {
  return TEMPLATES[(kind ?? 'list') as PageKind] ?? ListPage
}
