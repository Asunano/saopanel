// The container tab's persisted table/card choice and its state filter. One
// small module so the tab's script stays inside the 200-line budget.
import { ref } from 'vue'

export type ContainerView = 'table' | 'cards'

export const containerFilterOptions = [
  { label: '全部状态', value: 'all' },
  { label: '运行中', value: 'running' },
  { label: '已停止', value: 'stopped' },
]

export function useContainerView() {
  const view = ref<ContainerView>(read())

  function setView(next: ContainerView) {
    view.value = next
    try {
      window.localStorage.setItem('saopanel.docker.view', next)
    } catch {
      // A blocked storage API must not prevent switching views.
    }
  }

  return { view, setView }
}

function read(): ContainerView {
  try {
    return window.localStorage.getItem('saopanel.docker.view') === 'cards' ? 'cards' : 'table'
  } catch {
    return 'table'
  }
}
