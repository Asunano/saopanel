package firewallrules

// P13 import of DNAT forwards. The document row is validated with the same
// closed rules AddForward uses, then written under the marker in the document.
// Only the three backends that already own a DNAT writer are accepted;
// firewalld and UFW are reported as unsupported instead of silently dropped.

import (
	"context"
	"net"
	"strconv"
	"strings"
	"time"
)

// importForwardState is one forwarded marker group after document validation.
type importForwardState struct {
	id, marker, backend, family, protocol string
	publicPort, destinationPort           int
	destinationIP, note, groupID          string
	forwardRule                           bool
	createdAt                             time.Time
}

// preparedForward is one validated group, ready for preview or apply.
type preparedForward struct {
	id, marker, backend string
	req                 AddForwardRequest
	preview             ImportGroupPreview
}

// classifyImportForward returns the state, or a skip plus the counter it
// belongs to ("unmanaged", "unsupported", "invalid").
func classifyImportForward(row ImportForward, docBackend string,
	companion map[string]bool) (*importForwardState, *ImportSkip, string) {
	marker, managed, err := importMarker(ImportRule{Marker: row.Marker, Managed: row.Managed})
	if err != nil {
		return nil, forwardSkip(row, err.Error()), "invalid"
	}
	if !managed {
		return nil, forwardSkip(row, "无 saopanel 标记的转发只读，不导入"), "unmanaged"
	}
	backend, reason, kind := importForwardBackend(row, docBackend)
	if reason != "" {
		return nil, forwardSkip(row, reason), kind
	}
	state, reason := buildForwardState(row, marker, backend, companion)
	if reason != "" {
		return nil, forwardSkip(row, reason), "invalid"
	}
	return state, nil, ""
}

func forwardSkip(row ImportForward, reason string) *ImportSkip {
	return &ImportSkip{Marker: row.Marker, Backend: row.Backend, Ref: row.Ref, Reason: reason}
}

func importForwardBackend(row ImportForward, docBackend string) (string, string, string) {
	backend := strings.ToLower(strings.TrimSpace(row.Backend))
	if backend == "" {
		backend = strings.ToLower(strings.TrimSpace(docBackend))
	}
	switch backend {
	case "iptables", "ip6tables", "nftables":
		return backend, "", ""
	case "firewalld", "ufw":
		return "", backend + " 不支持 DNAT 导入；请用 iptables、ip6tables 或 nftables", "unsupported"
	}
	return "", "未知的转发 backend " + backend, "invalid"
}

func buildForwardState(row ImportForward, marker, backend string,
	companion map[string]bool) (*importForwardState, string) {
	family, reason := forwardFamily(row.Family, backend)
	if reason != "" {
		return nil, reason
	}
	protocol := strings.ToLower(strings.TrimSpace(row.Protocol))
	if protocol != "tcp" && protocol != "udp" {
		return nil, "DNAT 只接受 tcp 或 udp"
	}
	publicPort, ok := forwardPort(row.PublicPort)
	if !ok {
		return nil, "public_port 必须是 1-65535"
	}
	destinationPort, ok := forwardPort(row.DestinationPort)
	if !ok {
		return nil, "destination_port 必须是 1-65535"
	}
	ip := net.ParseIP(strings.TrimSpace(row.DestinationIP))
	if ip == nil {
		return nil, "destination_ip 必须是 IP 地址"
	}
	if (ip.To4() != nil) != (family == "ipv4") {
		return nil, "destination_ip 的地址族与 backend/family 不一致"
	}
	state := &importForwardState{
		id: strings.TrimPrefix(marker, MarkerPrefix), marker: marker,
		backend: backend, family: family, protocol: protocol,
		publicPort: publicPort, destinationPort: destinationPort,
		destinationIP: ip.String(), note: importForwardNote(row, marker),
		groupID:     strings.TrimSpace(row.GroupID),
		forwardRule: row.ForwardRule != nil && *row.ForwardRule,
	}
	if row.ForwardRule == nil {
		state.forwardRule = companion[marker]
	}
	if row.CreatedAt != nil {
		state.createdAt = row.CreatedAt.UTC()
	}
	return state, ""
}

func forwardFamily(raw, backend string) (string, string) {
	family := strings.ToLower(strings.TrimSpace(raw))
	want := "ipv4"
	if backend == "ip6tables" {
		want = "ipv6"
	}
	if family == "" {
		family = want
	}
	switch {
	case backend == "ip6tables" && family != "ipv6":
		return "", "backend=ip6tables 的转发必须是 family=ipv6"
	case backend == "iptables" && family != "ipv4":
		return "", "backend=iptables 的转发必须是 family=ipv4"
	case backend == "nftables" && family != "ipv4" && family != "ipv6":
		return "", "nftables 转发的 family 必须是 ipv4 或 ipv6"
	}
	return family, ""
}

func forwardPort(raw string) (int, bool) {
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value < 1 || value > 65535 {
		return 0, false
	}
	return value, true
}

func importForwardNote(row ImportForward, marker string) string {
	if note := strings.TrimSpace(row.Note); note != "" {
		return note
	}
	comment := strings.TrimSpace(row.Comment)
	if !strings.HasPrefix(comment, marker) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(comment, marker))
}

// prepareForward runs the writer's own closed validator so preview and apply
// cannot accept different documents.
func (m *Manager) prepareForward(state *importForwardState) (preparedForward, string) {
	req := AddForwardRequest{
		Backend: state.backend, Family: state.family, Protocol: state.protocol,
		PublicPort: state.publicPort, DestinationIP: state.destinationIP,
		DestinationPort: state.destinationPort, ForwardRule: state.forwardRule,
		Note: state.note,
	}
	norm, _, _, err := normalizeForward(req)
	if err != nil {
		return preparedForward{}, err.Error()
	}
	preview := ImportGroupPreview{
		Marker: state.marker, Backend: norm.Backend, Family: norm.Family,
		Kind: "forward", Ports: strconv.Itoa(norm.PublicPort),
		DestinationIP:   norm.DestinationIP,
		DestinationPort: strconv.Itoa(norm.DestinationPort),
		Note:            norm.Note, Count: 1, Outcome: "create", GroupID: state.groupID,
	}
	if !state.createdAt.IsZero() {
		created := state.createdAt.UTC()
		preview.CreatedAt = &created
	}
	return preparedForward{id: state.id, marker: state.marker, backend: norm.Backend,
		req: norm, preview: preview}, ""
}

// forwardMarkerExists answers whether the host already owns this marker as a
// forward, without touching the filter chains.
func (m *Manager) forwardMarkerExists(ctx context.Context, p preparedForward) (bool, error) {
	if p.backend == "nftables" {
		rules, err := m.nftMarkerRules(ctx, p.marker, nftForwardChains())
		return len(rules) > 0, err
	}
	count, _, err := m.iptablesMarkerCount(ctx, p.backend, p.marker, forwardChains)
	return count > 0, err
}

func (m *Manager) writeImportedForward(ctx context.Context, p preparedForward) ([]string, error) {
	if p.backend == "nftables" {
		_, warnings, err := m.addNFTForward(ctx, p.req, p.id)
		return warnings, err
	}
	comment := commentFor(p.marker, p.req.Note)
	_, warnings, err := m.writeForwardGroup(ctx, p.backend, p.marker, comment, p.req)
	return warnings, err
}

func (m *Manager) rollbackForward(ctx context.Context, p preparedForward) {
	if p.backend == "nftables" {
		m.cleanupNFT(ctx, p.marker)
		return
	}
	m.cleanupForward(ctx, p.backend, p.marker)
}

// forwardDocMarkers is the set of managed markers the document's forward rows
// name. A rule row with one of these markers and the FORWARD chain is the DNAT
// companion, not a filter rule to import on its own.
func forwardDocMarkers(rows []ImportForward) map[string]bool {
	out := map[string]bool{}
	for _, row := range rows {
		marker, managed, err := importMarker(ImportRule{Marker: row.Marker, Managed: row.Managed})
		if err != nil || !managed {
			continue
		}
		out[marker] = true
	}
	return out
}

// forwardCompanionRules reports which markers have a FORWARD accept rule row.
// The importer restores forward_rule from it instead of dropping the pair.
func forwardCompanionRules(rows []ImportRule) map[string]bool {
	out := map[string]bool{}
	for _, row := range rows {
		marker, managed, err := importMarker(row)
		if err != nil || !managed {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(row.Chain), "FORWARD") {
			out[marker] = true
		}
	}
	return out
}

// addForwardRows plans every forward row. A marker that appears twice is
// invalid: one marker must mean one DNAT group.
func (p *importPlan) addForwardRows(rows []ImportForward, docBackend string,
	companion map[string]bool) error {
	seen := map[string]bool{}
	for _, row := range rows {
		state, skip, kind := classifyImportForward(row, docBackend, companion)
		if state != nil {
			if _, clash := p.byMarker[state.marker]; clash {
				p.invalid++
				p.skipped = append(p.skipped, ImportSkip{Marker: state.marker,
					Backend: row.Backend, Ref: row.Ref,
					Reason: "同一 marker 同时出现在规则和转发中"})
				continue
			}
			if seen[state.marker] {
				p.invalid++
				p.skipped = append(p.skipped, ImportSkip{Marker: state.marker,
					Backend: row.Backend, Ref: row.Ref,
					Reason: "同一 marker 出现多次转发行"})
				continue
			}
			seen[state.marker] = true
			p.forwards = append(p.forwards, state)
			continue
		}
		switch kind {
		case "unmanaged":
			p.unmanaged++
			if p.includeUnmanaged {
				p.skipped = append(p.skipped, *skip)
			}
		case "unsupported":
			p.unsupported++
			p.skipped = append(p.skipped, *skip)
		default:
			p.invalid++
			p.skipped = append(p.skipped, *skip)
		}
	}
	if len(p.forwards) > MaxImportGroups {
		return codedf(CodeImportInvalid,
			"单次导入最多 %d 个转发组，收到 %d", MaxImportGroups, len(p.forwards))
	}
	return nil
}
