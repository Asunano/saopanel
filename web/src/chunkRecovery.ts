// Long-lived panel tabs keep the chunk graph of the index.html they booted
// with. After a deployment the hashed chunks that graph names are gone (the
// embedded server answers 404), and a transient network failure can reject the
// same import. Vue's defineAsyncComponent without an error component renders
// nothing, so a failed lazy page used to leave the content area blank until the
// operator refreshed by hand.
//
// One guarded reload picks up the new index; the callers show an error state
// instead of reloading in a loop when the failure persists.

const RELOAD_KEY = 'saopanel.chunk-reload-at'
const RELOAD_WINDOW_MS = 15_000

// Browsers word a rejected module import differently: Chrome names the
// dynamic import, Firefox says "error loading", Safari says "Importing a
// module script failed", and a failed Vite CSS preload has its own message.
const CHUNK_ERRORS = [
  /Failed to fetch dynamically imported module/i,
  /error loading dynamically imported module/i,
  /Importing a module script failed/i,
  /Unable to preload CSS/i,
  /Loading (?:CSS )?chunk .* failed/i,
]

let reloadStarted = false

export function isChunkLoadError(error: unknown): boolean {
  const message = error instanceof Error ? error.message : String(error ?? '')
  return CHUNK_ERRORS.some((pattern) => pattern.test(message))
}

/**
 * Reload once to fetch the current index and its chunks. Returns true when a
 * reload has been started (or is already in flight), false when the tab
 * already reloaded within the guard window or storage is unavailable — the
 * caller must then show its own error state.
 */
export function recoverChunkError(): boolean {
  if (typeof window === 'undefined') return false
  if (reloadStarted) return true
  try {
    const last = Number(window.sessionStorage.getItem(RELOAD_KEY) ?? 0)
    if (last > 0 && Date.now() - last < RELOAD_WINDOW_MS) return false
    window.sessionStorage.setItem(RELOAD_KEY, String(Date.now()))
  } catch {
    // Without sessionStorage a failed reload cannot be distinguished from a
    // reload loop; leave the recovery UI to the caller.
    return false
  }
  reloadStarted = true
  window.location.reload()
  return true
}

/** Wire Vite's failed-dynamic-import event for every lazy chunk. */
export function installChunkRecovery(): void {
  if (typeof window === 'undefined') return
  window.addEventListener('vite:preloadError', () => {
    recoverChunkError()
  })
}
