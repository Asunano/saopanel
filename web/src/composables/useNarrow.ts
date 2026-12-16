import { onBeforeUnmount, onMounted, ref } from 'vue'

/**
 * True while the viewport is at or below `maxWidth`.
 *
 * The initial value is read synchronously so a table does not render its wide
 * column set for one frame and then collapse it on a phone. The listener keeps
 * the value live across rotation and window resizing.
 */
export function useNarrow(maxWidth = 720) {
  const query = `(max-width: ${maxWidth}px)`
  const narrow = ref(typeof window !== 'undefined' && window.matchMedia(query).matches)
  let media: MediaQueryList | null = null

  function sync(event?: MediaQueryListEvent) {
    narrow.value = event ? event.matches : Boolean(media?.matches)
  }

  onMounted(() => {
    media = window.matchMedia(query)
    sync()
    media.addEventListener('change', sync)
  })

  onBeforeUnmount(() => media?.removeEventListener('change', sync))

  return narrow
}
