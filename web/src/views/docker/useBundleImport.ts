// The import state machine of one project bundle (P12). It lives outside the
// dialog so the dialog can stay a view: which phase the session is in, when a
// password is asked for, and what a refused restore means are all decisions
// made here, with the backend's own rules.
//
// Backend facts this encodes:
//   - complete asks for a password only when the staged archive is encrypted,
//     and keeps the session (and its bytes) on a wrong one;
//   - a restore claims the session first, so a refused preflight ends it: a
//     retry re-stages the same file, it cannot reuse the session;
//   - cancel deletes the staging bytes, a restore cannot be cancelled.
import { computed, ref } from 'vue'
import { ApiError } from '../../api'
import {
  cancelBackupImport,
  completeBackupImport,
  describeDockerError,
  getBackupImport,
  openBackupImport,
  restoreBackupImport,
  uploadBackupChunks,
  type DockerBackupConflict,
  type DockerBackupImportStatus,
  type DockerBackupPathOwnership,
  type DockerBackupPortOverride,
  type DockerBackupRestoreResult,
  type DockerBackupVolumePolicy,
} from '../../api/docker'

export type BundlePhase =
  | 'idle'
  | 'staging'
  | 'verifying'
  | 'password'
  | 'ready'
  | 'restoring'
  | 'done'
  | 'conflict'
  | 'failed'

export interface BundleRestoreOptions {
  project: string
  start: boolean
  volumePolicy: DockerBackupVolumePolicy
  // Additive P12 options: rewritten host ports of the restored compose file,
  // and the ownership of newly restored data. Empty/absent keeps the bundle's
  // own values.
  portOverrides: DockerBackupPortOverride[]
  uid?: number
  gid?: number
  bindOwnership: DockerBackupPathOwnership[]
  volumeOwnership: DockerBackupPathOwnership[]
}

// The agent accepts only `*.tar.gz` / `*.tgz` with a `[A-Za-z0-9._-]` stem, so
// a browser pick is checked against that grammar — plus `.enc`, because the
// panel's own export names an encrypted bundle `.tar.gz.enc`. Checking here
// turns a wrong pick into an immediate sentence instead of a 422.
const BUNDLE_FILENAME = /^[A-Za-z0-9][A-Za-z0-9._-]*\.(?:tar\.gz|tgz)(?:\.enc)?$/

// The declared name is the agent's: the archive itself is recognised by its
// magic and validated from its content, so an encrypted file is declared as
// `<stem>.tar.gz` and still triggers the password prompt at complete.
function declaredName(name: string): string {
  return name.replace(/\.enc$/, '')
}

export interface BundleImportHooks {
  /** Called after a restore reports success, so the page reloads the list. */
  onRestored?: () => void
}

export function useBundleImport(hooks: BundleImportHooks = {}) {
  const phase = ref<BundlePhase>('idle')
  const percent = ref(0)
  const error = ref('')
  const status = ref<DockerBackupImportStatus | null>(null)
  const conflicts = ref<DockerBackupConflict[]>([])
  const password = ref('')
  const passwordError = ref('')
  const result = ref<DockerBackupRestoreResult | null>(null)
  const file = ref<File | null>(null)
  const sessionId = ref('')
  const retryAfterStage = ref(false)
  // The last options the form submitted. A conflict retry re-stages the same
  // file and must restore with the settings the form holds at that moment, not
  // with the defaults and not with what the refused attempt sent.
  const pending = ref<BundleRestoreOptions | null>(null)
  let controller: AbortController | null = null

  const manifest = computed(() => status.value?.manifest ?? null)
  const busy = computed(
    () =>
      phase.value === 'staging' ||
      phase.value === 'verifying' ||
      phase.value === 'restoring',
  )
  // What the dialog may claim about the last restore. Only a finished attempt
  // is a success: a refused preflight wrote nothing, and a failure before the
  // first write has neither a project nor a rollback to show. The result ref
  // still carries the recorded answer (the conflict form reads its published
  // ports), so the dialog has to ask this before it renders a summary.
  const outcome = computed<'none' | 'done' | 'refused' | 'failed'>(() => {
    if (phase.value === 'done') return 'done'
    const recorded = result.value
    if (!recorded) return 'none'
    if (recorded.rolled_back || (recorded.rollback_errors?.length ?? 0) > 0) return 'failed'
    return 'refused'
  })

  function reset() {
    controller?.abort()
    controller = null
    phase.value = 'idle'
    percent.value = 0
    error.value = ''
    status.value = null
    conflicts.value = []
    password.value = ''
    passwordError.value = ''
    result.value = null
    sessionId.value = ''
    retryAfterStage.value = false
    pending.value = null
  }

  // abandon is the dialog-close hook. An upload that never finished cannot be
  // resumed from this page, so it is cancelled (which deletes the staged
  // bytes). A validated session is kept: closing the dialog to look at the
  // project list must not cost a multi-GB upload.
  function abandon() {
    controller?.abort()
    controller = null
    if (phase.value !== 'staging' && phase.value !== 'verifying') return
    if (sessionId.value) void cancelBackupImport(sessionId.value)
    sessionId.value = ''
    percent.value = 0
    phase.value = 'idle'
  }

  // stage creates a session, sends every chunk and completes. A chunk retry is
  // safe (the agent compares a repeated index with the bytes it holds) and an
  // abort makes uploadBackupChunks delete the session.
  async function stage(chosen: File) {
    file.value = chosen
    status.value = null
    result.value = null
    conflicts.value = []
    error.value = ''
    passwordError.value = ''
    percent.value = 0
    if (!BUNDLE_FILENAME.test(chosen.name)) {
      phase.value = 'failed'
      error.value = '不是备份包：文件名必须是 .tar.gz、.tgz 或 .tar.gz.enc，且只含字母、数字、点、下划线、连字符'
      return
    }
    phase.value = 'staging'
    const local = new AbortController()
    controller = local
    try {
      const session = await openBackupImport(chosen, declaredName(chosen.name), local.signal)
      sessionId.value = session.import_id
      await uploadBackupChunks(
        session,
        chosen,
        (value) => {
          percent.value = value
        },
        local.signal,
      )
      phase.value = 'verifying'
      await verify('')
    } catch (e) {
      if (local.signal.aborted) {
        phase.value = 'idle'
        percent.value = 0
        sessionId.value = ''
        return
      }
      phase.value = 'failed'
      error.value = describeDockerError(e)
    } finally {
      if (controller === local) controller = null
    }
  }

  // pickFile is the dialog's own entry for a file the operator chose by hand.
  // It disarms the automatic restore a retry set up, so a different bundle can
  // never be restored with the previous attempt's project name, policy or ports.
  function pickFile(chosen: File) {
    retryAfterStage.value = false
    return stage(chosen)
  }

  // verify completes the staged archive. docker_backup_encrypted keeps the
  // session: that is a password prompt, not a dead import.
  async function verify(secret: string) {
    const id = sessionId.value
    if (!id) return
    try {
      status.value = await completeBackupImport(id, secret)
    } catch (e) {
      if (e instanceof ApiError && e.code === 'docker_backup_encrypted') {
        phase.value = 'password'
        passwordError.value = describeDockerError(e)
        return
      }
      throw e
    }
    password.value = ''
    passwordError.value = ''
    phase.value = 'ready'
    if (retryAfterStage.value && pending.value) {
      retryAfterStage.value = false
      await restore(pending.value)
    }
  }

  async function submitPassword() {
    if (!password.value || busy.value) return
    passwordError.value = ''
    phase.value = 'verifying'
    try {
      await verify(password.value)
    } catch (e) {
      phase.value = 'failed'
      error.value = describeDockerError(e)
    }
  }

  async function refresh(id: string): Promise<DockerBackupImportStatus | null> {
    try {
      return await getBackupImport(id)
    } catch {
      return null
    }
  }

  // A refused preflight answers 409 with the conflict list and ends the session;
  // the status read repeats that list and the terminal state.
  async function restore(opts: BundleRestoreOptions) {
    const id = sessionId.value
    if (!id || busy.value) return
    pending.value = opts
    phase.value = 'restoring'
    error.value = ''
    try {
      result.value = await restoreBackupImport(id, {
        project: opts.project.trim() || undefined,
        start: opts.start,
        volume_policy: opts.volumePolicy,
        port_overrides: opts.portOverrides,
        uid: opts.uid,
        gid: opts.gid,
        bind_ownership: opts.bindOwnership,
        volume_ownership: opts.volumeOwnership,
      })
      phase.value = 'done'
      sessionId.value = ''
      hooks.onRestored?.()
    } catch (e) {
      const fresh = await refresh(id)
      // The recorded answer stays in `result`: the conflict form reads its
      // published ports from there. `outcome` is what keeps the dialog from
      // presenting a refused or empty restore as a finished one.
      result.value = fresh?.restore ?? null
      sessionId.value = ''
      if (e instanceof ApiError && e.code === 'docker_backup_conflict') {
        conflicts.value = fresh?.conflicts ?? []
        phase.value = 'conflict'
        if (!conflicts.value.length) error.value = describeDockerError(e)
        return
      }
      phase.value = 'failed'
      error.value = describeDockerError(e)
    }
  }

  // retry re-stages the same file and restores it with the settings the conflict
  // form holds now: a new host port, a skipped volume or a renamed project only
  // help if they reach the next restore, and the refused session is gone. A
  // caller with no new options keeps the last submitted ones.
  function retry(opts?: BundleRestoreOptions) {
    if (opts) pending.value = opts
    if (!file.value || busy.value || !pending.value) return
    retryAfterStage.value = true
    void stage(file.value)
  }

  function cancelUpload() {
    controller?.abort()
  }

  return {
    phase,
    percent,
    error,
    status,
    manifest,
    conflicts,
    password,
    passwordError,
    result,
    outcome,
    file,
    busy,
    pending,
    stage,
    pickFile,
    submitPassword,
    restore,
    retry,
    cancelUpload,
    reset,
    abandon,
  }
}
