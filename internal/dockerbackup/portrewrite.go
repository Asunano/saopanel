package dockerbackup

// Writing the overridden compose file. The archive's bytes are patched, not
// re-serialized: only the host token of a planned mapping changes, so comments,
// anchors, quoting, ordering and indentation of everything else survive
// byte-for-byte. Every patch is located through the YAML node's own position and
// then verified against the document, and the patched document is parsed again
// and compared with the plan before it is written: a rewrite that cannot prove
// what it did does not reach the project directory.

import (
	"bytes"
	"sort"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// portEdit is one byte range of the document and its replacement.
type portEdit struct {
	start int
	end   int
	text  string
}

// rewriteComposePorts returns body with every planned host token of file
// rewritten. A file with no plan is returned unchanged.
func rewriteComposePorts(body []byte, file string,
	rewrites []appliedPortOverride) ([]byte, error) {
	if !rewritesFile(rewrites, file) {
		return body, nil
	}
	items, err := parseComposePorts(body, file)
	if err != nil {
		return nil, err
	}
	var edits []portEdit
	for _, change := range rewrites {
		if change.File != file {
			continue
		}
		edit, err := planPortEdit(body, items, change)
		if err != nil {
			return nil, err
		}
		edits = append(edits, edit)
	}
	if len(edits) == 0 {
		return body, nil
	}
	out, err := applyPortEdits(body, edits)
	if err != nil {
		return nil, err
	}
	if err := verifyPortRewrite(out, file, items, rewrites); err != nil {
		return nil, err
	}
	return out, nil
}

// rewritesFile reports whether any planned rewrite targets this file. A file
// without a plan is never parsed: .env is not a compose document.
func rewritesFile(rewrites []appliedPortOverride, file string) bool {
	for _, change := range rewrites {
		if change.File == file {
			return true
		}
	}
	return false
}

// planPortEdit locates the one mapping a rewrite edits and the byte range of its
// host token.
func planPortEdit(body []byte, items []composePort,
	change appliedPortOverride) (portEdit, error) {
	var found []composePort
	for _, item := range items {
		if change.matchesTarget(item) {
			found = append(found, item)
		}
	}
	if len(found) != 1 {
		return portEdit{}, invalid("端口改写目标 " + change.Service + " " +
			change.Old + " 不唯一，未改写")
	}
	item := found[0]
	valueStart, ok := scalarValueStart(body, item.node)
	if !ok {
		return portEdit{}, invalid("无法定位 " + change.File + " 中的端口值，未改写")
	}
	start := valueStart + item.hostOffset
	if start < 0 || start+len(change.Old) > len(body) || change.Old == "" ||
		string(body[start:start+len(change.Old)]) != change.Old {
		return portEdit{}, invalid("端口值与 " + change.File + " 的解析结果不一致，未改写")
	}
	return portEdit{start: start, end: start + len(change.Old), text: change.New}, nil
}

// scalarValueStart is the byte offset of a scalar's value. yaml.v3 reports the
// line and the character column of the token; a quoted scalar starts one byte
// earlier than its value. The offset is confirmed by comparing the bytes.
func scalarValueStart(body []byte, node *yaml.Node) (int, bool) {
	if node == nil || node.Kind != yaml.ScalarNode {
		return 0, false
	}
	if node.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 ||
		strings.Contains(node.Value, "\n") {
		return 0, false
	}
	start, ok := lineColumnOffset(body, node.Line, node.Column)
	if !ok {
		return 0, false
	}
	if node.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0 {
		start++
	}
	if start < 0 || start+len(node.Value) > len(body) ||
		string(body[start:start+len(node.Value)]) != node.Value {
		return 0, false
	}
	return start, true
}

// lineColumnOffset converts a 1-based line and character column into a byte
// offset. The column counts characters, not bytes, so a non-ASCII line before
// the token would otherwise shift the offset.
func lineColumnOffset(body []byte, line, column int) (int, bool) {
	if line < 1 || column < 1 {
		return 0, false
	}
	offset := 0
	for current := 1; current < line; current++ {
		next := bytes.IndexByte(body[offset:], '\n')
		if next < 0 {
			return 0, false
		}
		offset += next + 1
	}
	consumed := 0
	for chars := 1; chars < column; chars++ {
		_, size := utf8.DecodeRune(body[offset+consumed:])
		if size == 0 {
			return 0, false
		}
		consumed += size
	}
	if offset+consumed >= len(body) {
		return 0, false
	}
	return offset + consumed, true
}

// verifyPortRewrite parses the patched document and compares it with what the
// plan promised: the same mappings, with exactly the planned host tokens. A
// rewrite that cannot prove its own result never reaches the project directory.
func verifyPortRewrite(body []byte, file string, before []composePort,
	rewrites []appliedPortOverride) error {
	after, err := parseComposePorts(body, file)
	if err != nil {
		return err
	}
	want := portSignatures(applyPortOverrides(before, rewrites))
	got := portSignatures(after)
	if strings.Join(want, "\n") != strings.Join(got, "\n") {
		return invalid(file + " 的端口改写结果与计划不一致，未写入")
	}
	return nil
}

func portSignatures(items []composePort) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, strings.Join([]string{item.File, item.Service, item.IP,
			item.HostRaw, item.Container, item.Proto}, "|"))
	}
	sort.Strings(out)
	return out
}

// applyPortEdits splices the edits into a fresh buffer, in document order.
func applyPortEdits(body []byte, edits []portEdit) ([]byte, error) {
	sorted := append([]portEdit(nil), edits...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].start < sorted[j].start })
	var out bytes.Buffer
	cursor := 0
	for _, edit := range sorted {
		if edit.start < cursor || edit.end > len(body) || edit.start > edit.end {
			return nil, invalid("端口改写区间重叠或越界，未改写")
		}
		out.Write(body[cursor:edit.start])
		out.WriteString(edit.text)
		cursor = edit.end
	}
	out.Write(body[cursor:])
	return out.Bytes(), nil
}
