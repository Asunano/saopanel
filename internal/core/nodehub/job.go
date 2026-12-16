package nodehub

// Job is the privileged direction: the panel asks the local agent to run one
// install/uninstall. The panel never does this work itself — since M2-A2 it has
// no write access to /etc/systemd/system at all.

import (
	"context"
	"errors"

	"saopanel/pkg/protocol"
)

// CodeNodeOffline is reused as the executor-unavailable code: from the panel's
// point of view "no agent" and "agent gone" are the same failure, and neither
// may be answered by quietly installing locally.
const CodeExecutorUnavailable = "executor_unavailable"

// ErrNoAgent is returned when no node is online.
var ErrNoAgent = errors.New("no agent is online")

// RunJob is the compatibility entry for a caller with no node selector. Since
// P1-6 there is no freshest-agent destination: it resolves the home node and
// refuses when none is set. The job queue itself no longer calls this — it
// always addresses the node stored on the row through RunJobNode.
func (h *Hub) RunJob(ctx context.Context, run protocol.JobRun, onProgress func(protocol.JobProgress), onLog func(protocol.JobLog)) (protocol.JobResult, error) {
	id, ok := h.HomeNodeID()
	if !ok {
		return protocol.JobResult{ID: run.ID, Code: CodeNodeRequired,
			Msg: "no home node is set"}, ErrNoAgent
	}
	return h.RunJobNode(ctx, id, run, onProgress, onLog)
}

// RunJobNode is the strict variant used when a job names a target node. The
// node must exist and be live; there is no fallback to another agent.
func (h *Hub) RunJobNode(ctx context.Context, nodeID string, run protocol.JobRun,
	onProgress func(protocol.JobProgress), onLog func(protocol.JobLog)) (protocol.JobResult, error) {
	id, err := protocol.NormalizeNodeID(nodeID)
	if err != nil {
		return protocol.JobResult{ID: run.ID, Code: CodeExecutorUnavailable, Msg: err.Error()}, ErrNoAgent
	}
	if run.NodeID != "" && run.NodeID != id {
		msg := "job node_id does not match the selected node"
		return protocol.JobResult{ID: run.ID, Code: "args_invalid", Msg: msg},
			&LinkError{CodeName: "args_invalid", Msg: msg}
	}
	run.NodeID = id
	n, sess, why := h.selectNode(id)
	if sess == nil {
		code := protocol.CodeNodeNotFound
		if n != nil {
			code = CodeNodeOffline
		}
		return protocol.JobResult{ID: run.ID, Code: code, Msg: why},
			&LinkError{CodeName: code, Msg: why}
	}
	return h.runJobOn(ctx, sess, run, onProgress, onLog)
}

// runJobOn is the shared frame/stream loop once a session has been chosen.
func (h *Hub) runJobOn(ctx context.Context, sess *session, run protocol.JobRun,
	onProgress func(protocol.JobProgress), onLog func(protocol.JobLog)) (protocol.JobResult, error) {
	w := sess.expectJob(run.ID)
	defer sess.forgetJob(run.ID)

	if !sess.send(protocol.Frame{Type: protocol.TypeJobRun, ID: run.ID, JobRun: &run}) {
		return protocol.JobResult{ID: run.ID, Code: CodeExecutorUnavailable, Msg: "agent link is closed"}, ErrNoAgent
	}

	for {
		select {
		case <-ctx.Done():
			// Tell the agent to stop; its own cleanup removes the half-finished tree.
			sess.send(protocol.Frame{Type: protocol.TypeJobCancel, ID: run.ID,
				JobCancel: &protocol.JobCancel{ID: run.ID}})
			return protocol.JobResult{ID: run.ID, Code: "canceled", Msg: ctx.Err().Error()}, ctx.Err()
		case p := <-w.progress:
			if onProgress != nil {
				onProgress(p)
			}
		case l := <-w.logs:
			if onLog != nil {
				onLog(l)
			}
		case res := <-w.result:
			// The result and the last progress frames can both be buffered, and
			// select has no ordering between them. Drain what arrived so a caller
			// never sees the result of a job whose progress stopped early — the
			// frames are already here, only the select was unfair.
			for {
				select {
				case p := <-w.progress:
					if onProgress != nil {
						onProgress(p)
					}
				case l := <-w.logs:
					if onLog != nil {
						onLog(l)
					}
				default:
					return res, nil
				}
			}
		}
	}
}

// Online reports whether any agent is connected, which is the only thing that
// decides between the agent executor and a degraded local one.
func (h *Hub) Online() bool {
	_, sess, _ := h.pick()
	return sess != nil
}
