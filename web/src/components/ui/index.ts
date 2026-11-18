// The public surface of the UI layer. Views and module components import from
// here — never from '@arco-design/web-vue' — so a component's look can only be
// changed in one directory, and switching libraries again would be a rewrite of
// this folder rather than of every page.

export { default as UiAlert } from './UiAlert.vue'
export { default as UiButton } from './UiButton.vue'
export { default as UiCard } from './UiCard.vue'
export { default as UiDescriptions } from './UiDescriptions.vue'
export { default as UiEmpty } from './UiEmpty.vue'
export { default as UiError } from './UiError.vue'
export { default as UiForm } from './UiForm.vue'
export { default as UiFormItem } from './UiFormItem.vue'
export { default as UiIcon } from './UiIcon.vue'
export { default as UiInput } from './UiInput.vue'
export { default as UiInputPassword } from './UiInputPassword.vue'
export { default as UiLoading } from './UiLoading.vue'
export { default as UiMenu } from './UiMenu.vue'
export { default as UiMenuItem } from './UiMenuItem.vue'
export { default as UiMenuItemGroup } from './UiMenuItemGroup.vue'
export { default as UiModal } from './UiModal.vue'
export { default as UiPagination } from './UiPagination.vue'
export { default as UiPopconfirm } from './UiPopconfirm.vue'
export { default as UiProgress } from './UiProgress.vue'
export { default as UiSelect } from './UiSelect.vue'
export { default as UiSwitch } from './UiSwitch.vue'
export { default as UiTable } from './UiTable.vue'
export { default as UiTabs } from './UiTabs.vue'
export { default as UiTag } from './UiTag.vue'

// Page skeletons. A view picks one of these three and fills slots.
export { default as DetailPage } from './DetailPage.vue'
export { default as FormPage } from './FormPage.vue'
export { default as ListPage } from './ListPage.vue'
export { default as PageHeader } from './PageHeader.vue'
export { default as PageShell } from './PageShell.vue'
export { resolveTemplate, type PageKind } from './templates'
export { toast } from './toast'
