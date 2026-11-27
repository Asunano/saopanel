// Wire fields shared by the terminal `error` and `done` frames. They are
// additive: older servers omit them, and the UI then behaves as before.

export type ApprovalDecision = 'approved' | 'denied' | ''

export interface TerminalFields {
  approvalCommitted: boolean
  decision: ApprovalDecision
  providerId: string
  pendingApproval: string
}

export function readTerminalFields(data: Record<string, unknown>): TerminalFields {
  const decision = String(data.decision ?? '')
  return {
    approvalCommitted: data.approval_committed === true,
    decision: decision === 'approved' || decision === 'denied' ? decision : '',
    providerId: String(data.provider_id ?? ''),
    pendingApproval: String(data.pending_approval ?? ''),
  }
}
