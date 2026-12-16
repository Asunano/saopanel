// P10 T10: the compose workspace remembers two browser-local choices. They are
// deliberately not backend fields: the selected project is a view preference,
// and the note is a scratchpad the operator can erase by clearing site data.
// Both keys are namespaced so another Docker page cannot collide with them.

export const COMPOSE_SELECTION_KEY = 'saopanel.docker.compose.selected'
export const COMPOSE_NOTE_PREFIX = 'saopanel.docker.compose.note.'

export function composeNoteKey(project: string): string {
  return `${COMPOSE_NOTE_PREFIX}${project}`
}

function read(key: string): string {
  try {
    return localStorage.getItem(key) ?? ''
  } catch {
    return ''
  }
}

function write(key: string, value: string): void {
  try {
    if (value) localStorage.setItem(key, value)
    else localStorage.removeItem(key)
  } catch {
    // A full/disabled localStorage must not break project selection.
  }
}

/** Returns the saved project name, or '' when none was stored. */
export function loadComposeSelection(): string {
  return read(COMPOSE_SELECTION_KEY)
}

export function saveComposeSelection(project: string): void {
  write(COMPOSE_SELECTION_KEY, project)
}

export function loadComposeNote(project: string): string {
  return read(composeNoteKey(project))
}

export function saveComposeNote(project: string, note: string): void {
  write(composeNoteKey(project), note.trim() ? note : '')
}
