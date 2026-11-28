// The provider list and its failure state. 401 is a login problem, 404/503 with
// ai_unavailable is a module problem, and everything else is "read failed,
// retry" — the page must not turn all three into "AI 模块未启用".

import { computed, ref } from 'vue'
import { AiRequestError, listProviders, type Provider } from '../api/ai'
import { isUsableProvider, type ProviderState } from '../views/ai/offline'

export function useAiProviders() {
  const providers = ref<Provider[]>([])
  const providerState = ref<ProviderState>('loading')
  const providerMessage = ref('')

  const ready = computed(() => providerState.value === 'ready')
  const currentProvider = computed(
    () => providers.value.find((p) => p.enabled && isUsableProvider(p)) ?? null,
  )
  const currentModel = computed(() => currentProvider.value?.model ?? '')

  async function refreshProviders() {
    providerState.value = 'loading'
    providerMessage.value = ''
    try {
      providers.value = await listProviders()
      const enabled = providers.value.filter((p) => p.enabled)
      providerState.value = enabled.some((p) => isUsableProvider(p))
        ? 'ready'
        : enabled.some((p) => p.base_url_valid === false)
          ? 'invalid'
          : 'empty'
    } catch (error) {
      providers.value = []
      if (error instanceof AiRequestError && error.status === 401) {
        providerState.value = 'unauthorized'
        providerMessage.value = '登录已失效，请重新登录'
      } else if (
        error instanceof AiRequestError &&
        (error.status === 404 || error.status === 503) &&
        error.code === 'ai_unavailable'
      ) {
        providerState.value = 'unavailable'
        providerMessage.value = 'AI 模块未启用或不可用'
      } else {
        providerState.value = 'error'
        providerMessage.value = '读取模型配置失败，重试'
      }
    }
  }

  return {
    providers,
    providerState,
    providerMessage,
    ready,
    currentProvider,
    currentModel,
    refreshProviders,
  }
}
