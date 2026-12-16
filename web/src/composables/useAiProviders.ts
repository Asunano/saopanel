// The provider list and its failure state. 401 is a login problem, 403 is a
// permission problem (viewer/operator), 404/503 with ai_unavailable is a module
// problem, and everything else is "read failed, retry" — the page must not turn
// all four into "AI 模块未启用".

import { computed, ref } from 'vue'
import { AiRequestError, listProviders, type Provider } from '../api/ai'
import { isUsableProvider, type ProviderState } from '../views/ai/offline'

export function useAiProviders() {
  const providers = ref<Provider[]>([])
  const providerState = ref<ProviderState>('loading')
  const providerMessage = ref('')

  // usable is "there is a model this browser can send with". It is derived from
  // the last good list, so a refresh in flight never disables the composer.
  const usable = computed(() => providers.value.some((p) => p.enabled && isUsableProvider(p)))
  const ready = computed(() => providerState.value === 'ready' || usable.value)
  // forbidden is a permission problem, not a transient read failure: the page
  // shows "需要管理员权限" and offers no retry.
  const forbidden = computed(() => providerState.value === 'forbidden')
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
      if (error instanceof AiRequestError && error.status === 401) {
        providers.value = []
        providerState.value = 'unauthorized'
        providerMessage.value = '登录已失效，请重新登录'
      } else if (error instanceof AiRequestError && error.status === 403) {
        providers.value = []
        providerState.value = 'forbidden'
        providerMessage.value = '需要管理员权限'
      } else if (
        error instanceof AiRequestError &&
        (error.status === 404 || error.status === 503) &&
        error.code === 'ai_unavailable'
      ) {
        providers.value = []
        providerState.value = 'unavailable'
        providerMessage.value = 'AI 模块未启用或不可用'
      } else {
        // A transient failure keeps the last good list (it is not cleared
        // here): the server still has the model, and sending does not depend
        // on this read.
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
    usable,
    forbidden,
    currentProvider,
    currentModel,
    refreshProviders,
  }
}
