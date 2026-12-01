package agentcore

import (
	"strconv"
	"strings"

	"saopanel/pkg/protocol"
)

// parseUnitRows parses `systemctl list-units --type=service --all` output.
func parseUnitRows(out string) map[string]protocol.SystemService {
	rows := make(map[string]protocol.SystemService)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		idx := 0
		for idx < len(fields) && !strings.HasSuffix(fields[idx], ".service") {
			idx++
		}
		if len(fields) < idx+4 {
			continue
		}
		desc := ""
		if len(fields) > idx+4 {
			desc = strings.Join(fields[idx+4:], " ")
		}
		rows[fields[idx]] = protocol.SystemService{
			Name: fields[idx], Load: fields[idx+1], Active: fields[idx+2], Sub: fields[idx+3],
			Description: desc, Enabled: "unknown",
		}
	}
	return rows
}

// parseUnitFileRows parses `systemctl list-unit-files --type=service` output.
func parseUnitFileRows(out string) map[string]string {
	rows := make(map[string]string)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 || !strings.HasSuffix(fields[0], ".service") {
			continue
		}
		rows[fields[0]] = fields[1]
	}
	return rows
}

// mergeServiceRows adds installed-but-not-loaded units so an inactive service
// does not disappear from the page.
func mergeServiceRows(units map[string]protocol.SystemService, files map[string]string) []protocol.SystemService {
	for name, state := range files {
		row, ok := units[name]
		if !ok {
			row = protocol.SystemService{
				Name: name, Load: "not-loaded", Active: "inactive", Sub: "dead",
			}
			units[name] = row
		}
		row.Enabled = state
		units[name] = row
	}
	out := make([]protocol.SystemService, 0, len(units))
	for _, row := range units {
		out = append(out, row)
	}
	protocol.SortServices(out)
	return out
}

// serviceMatches applies the closed state vocabulary and one substring query.
func serviceMatches(row protocol.SystemService, req protocol.SystemServicesRequest) bool {
	if req.Query != "" {
		q := strings.ToLower(req.Query)
		if !strings.Contains(strings.ToLower(row.Name), q) &&
			!strings.Contains(strings.ToLower(row.Description), q) {
			return false
		}
	}
	switch req.State {
	case "", "all":
		return true
	case "enabled":
		return row.Enabled == "enabled"
	case "disabled":
		return row.Enabled != "enabled"
	default:
		return row.Active == req.State
	}
}

type procStat struct {
	pid     int
	ppid    int
	state   string
	comm    string
	utime   uint64
	stime   uint64
	rssPage int64
	threads int
	start   uint64
}

// parseProcStat parses /proc/<pid>/stat. The comm field may contain spaces and
// parentheses, so the split starts at the final ')'.
func parseProcStat(body string) (procStat, bool) {
	open := strings.IndexByte(body, '(')
	close := strings.LastIndexByte(body, ')')
	if open < 0 || close <= open {
		return procStat{}, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(body[:open]))
	if err != nil {
		return procStat{}, false
	}
	fields := strings.Fields(body[close+1:])
	if len(fields) < 22 {
		return procStat{}, false
	}
	ppid, _ := strconv.Atoi(fields[1])
	utime, _ := strconv.ParseUint(fields[11], 10, 64)
	stime, _ := strconv.ParseUint(fields[12], 10, 64)
	threads, _ := strconv.Atoi(fields[17])
	start, _ := strconv.ParseUint(fields[19], 10, 64)
	rss, _ := strconv.ParseInt(fields[21], 10, 64)
	return procStat{
		pid: pid, ppid: ppid, state: fields[0], comm: body[open+1 : close],
		utime: utime, stime: stime, rssPage: rss, threads: threads, start: start,
	}, true
}

// parseUid returns the effective UID from /proc/<pid>/status.
func parseUid(status string) string {
	for _, line := range strings.Split(status, "\n") {
		if !strings.HasPrefix(line, "Uid:") {
			continue
		}
		fields := strings.Fields(strings.TrimSpace(strings.TrimPrefix(line, "Uid:")))
		if len(fields) > 1 {
			return fields[1]
		}
	}
	return ""
}

// parsePasswd maps uid -> user name. It is called once per process listing, not
// once per PID.
func parsePasswd(body string) map[string]string {
	out := make(map[string]string)
	for _, line := range strings.Split(body, "\n") {
		fields := strings.Split(line, ":")
		if len(fields) < 3 {
			continue
		}
		out[fields[2]] = fields[0]
	}
	return out
}

func cmdlineFromNUL(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var b strings.Builder
	for i, c := range raw {
		if c == 0 {
			if i == len(raw)-1 {
				break
			}
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(c)
	}
	return strings.TrimSpace(b.String())
}
