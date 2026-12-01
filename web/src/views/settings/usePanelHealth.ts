import { ref } from 'vue'
import { api, type Health } from '../../api'

export function usePanelHealth() {
  const health = ref<Health | null>(null)
  const loading = ref(true)

  async function load() {
    try {
      health.value = await api.health()
    } catch {
      health.value = null
    } finally {
      loading.value = false
    }
  }

  return { health, loading, load }
}
