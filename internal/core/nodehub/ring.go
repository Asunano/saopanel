package nodehub

import "saopanel/pkg/protocol"

// snapshotRing is the per-node in-memory metric history (01 §1.2 row 5): a
// fixed 720-point window, no unbounded slice and no disk write. At the tiny
// cadence (60s) that is 12h of live charts in roughly a few hundred KB.
type snapshotRing struct {
	buf  []protocol.Snapshot
	next int
	full bool
}

func newSnapshotRing(n int) *snapshotRing {
	if n <= 0 {
		return nil
	}
	return &snapshotRing{buf: make([]protocol.Snapshot, n)}
}

func (r *snapshotRing) add(s protocol.Snapshot) {
	if r == nil {
		return
	}
	r.buf[r.next] = s
	r.next++
	if r.next == len(r.buf) {
		r.next = 0
		r.full = true
	}
}

// list returns oldest → newest. Callers get a copy: the hub is allowed to keep
// overwriting its ring while a handler renders the response.
func (r *snapshotRing) list() []protocol.Snapshot {
	if r == nil {
		return nil
	}
	if !r.full {
		return append([]protocol.Snapshot(nil), r.buf[:r.next]...)
	}
	out := make([]protocol.Snapshot, 0, len(r.buf))
	out = append(out, r.buf[r.next:]...)
	out = append(out, r.buf[:r.next]...)
	return out
}

func (r *snapshotRing) len() int {
	if r == nil {
		return 0
	}
	if r.full {
		return len(r.buf)
	}
	return r.next
}
