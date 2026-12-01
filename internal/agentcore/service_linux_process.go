//go:build linux

package agentcore

import (
	"context"
	"errors"
	"os"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"saopanel/pkg/protocol"
)

type procInfo struct {
	stat    procStat
	user    string
	cmdline string
	kernel  bool
}

func (s *linuxService) loadPasswd() map[string]string {
	body, err := os.ReadFile(s.passwdPath)
	if err != nil {
		return nil
	}
	return parsePasswd(string(body))
}

func (s *linuxService) readProc(pid int, users map[string]string) (procInfo, bool) {
	statRaw, err := os.ReadFile(s.procPath(pid, "stat"))
	if err != nil {
		return procInfo{}, false
	}
	st, ok := parseProcStat(string(statRaw))
	if !ok {
		return procInfo{}, false
	}
	status, _ := os.ReadFile(s.procPath(pid, "status"))
	rawCmd, _ := os.ReadFile(s.procPath(pid, "cmdline"))
	cmdline := cmdlineFromNUL(rawCmd)
	uid := parseUid(string(status))
	user := uid
	if name, ok := users[uid]; ok {
		user = name
	}
	kernel := cmdline == "" && (st.ppid == 2 || strings.Contains(st.comm, "kthread"))
	if cmdline == "" {
		cmdline = "[" + st.comm + "]"
	} else {
		cmdline = truncateText(cmdline, 512)
	}
	return procInfo{stat: st, user: user, cmdline: cmdline, kernel: kernel}, true
}

func (s *linuxService) pids() []int {
	entries, err := os.ReadDir(s.procRoot)
	if err != nil {
		return nil
	}
	out := make([]int, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err == nil && pid > 0 {
			out = append(out, pid)
		}
	}
	return out
}

func processMatches(p procInfo, query string) bool {
	if query == "" {
		return true
	}
	q := strings.ToLower(query)
	return strings.Contains(strings.ToLower(p.cmdline), q) ||
		strings.Contains(strings.ToLower(p.user), q) ||
		strings.Contains(strconv.Itoa(p.stat.pid), q)
}

func (s *linuxService) Processes(ctx context.Context, req protocol.SystemProcessesRequest) (protocol.SystemProcessesResult, error) {
	if err := protocol.NormalizeProcessesRequest(&req); err != nil {
		return protocol.SystemProcessesResult{}, err
	}
	users := s.loadPasswd()
	selected := make(map[int]procInfo)
	for _, pid := range s.pids() {
		if ctx.Err() != nil {
			return protocol.SystemProcessesResult{}, ctx.Err()
		}
		info, ok := s.readProc(pid, users)
		if ok && processMatches(info, req.Query) {
			selected[pid] = info
		}
	}

	start := s.now()
	cpu := s.cpuDeltas(ctx, selected, start)
	elapsed := s.now().Sub(start).Seconds()
	rows := make([]protocol.SystemProcess, 0, len(selected))
	for pid, info := range selected {
		row := protocol.SystemProcess{
			PID: pid, PPID: info.stat.ppid, User: info.user, State: info.stat.state,
			RSSKB:   uint64(max64(info.stat.rssPage, 0)) * uint64(os.Getpagesize()) / 1024,
			Cmdline: info.cmdline, Kernel: info.kernel, Threads: info.stat.threads,
			StartTicks: info.stat.start, Sampled: elapsed > 0,
		}
		if delta, ok := cpu[pid]; ok && elapsed > 0 {
			row.CPU = round1((delta / s.clockTicks) / elapsed * 100)
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		switch req.Sort {
		case "cpu":
			if rows[i].CPU != rows[j].CPU {
				return rows[i].CPU > rows[j].CPU
			}
		case "pid":
			return rows[i].PID < rows[j].PID
		default:
			if rows[i].RSSKB != rows[j].RSSKB {
				return rows[i].RSSKB > rows[j].RSSKB
			}
		}
		return rows[i].PID < rows[j].PID
	})
	total := len(rows)
	truncated := total > req.Limit
	if truncated {
		rows = rows[:req.Limit]
	}
	return protocol.SystemProcessesResult{
		Processes: rows, Count: len(rows), Total: total, Truncated: truncated,
		Sort: req.Sort, Query: req.Query,
	}, nil
}

func (s *linuxService) cpuDeltas(ctx context.Context, selected map[int]procInfo, started time.Time) map[int]float64 {
	if s.delay <= 0 || len(selected) == 0 {
		return nil
	}
	timer := time.NewTimer(s.delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil
	case <-timer.C:
	}
	users := map[string]string{}
	out := make(map[int]float64, len(selected))
	for pid, before := range selected {
		after, ok := s.readProc(pid, users)
		if !ok {
			continue
		}
		d := float64((after.stat.utime + after.stat.stime) - (before.stat.utime + before.stat.stime))
		if d > 0 {
			out[pid] = d
		}
	}
	if elapsed := s.now().Sub(started).Seconds(); elapsed > 0 {
		return out
	}
	return nil
}

func (s *linuxService) Kill(ctx context.Context, req protocol.SystemProcessKillRequest) (protocol.SystemProcessKillResult, error) {
	if err := protocol.NormalizeKillRequest(&req); err != nil {
		return protocol.SystemProcessKillResult{}, err
	}
	info, ok := s.readProc(req.PID, s.loadPasswd())
	if !ok {
		return protocol.SystemProcessKillResult{}, protocol.SystemCoded(
			protocol.CodeProcessNotFound, "进程不存在或已经退出")
	}
	if req.PID == s.selfPID {
		return protocol.SystemProcessKillResult{}, protocol.SystemCoded(
			protocol.CodeProcessProtected, "不能结束 agent 自身")
	}
	if info.kernel {
		return protocol.SystemProcessKillResult{}, protocol.SystemCoded(
			protocol.CodeProcessProtected, "不能结束内核线程")
	}
	if strings.Contains(strings.ToLower(info.stat.comm), "saopanel") ||
		strings.Contains(strings.ToLower(info.cmdline), "saopanel") {
		return protocol.SystemProcessKillResult{}, protocol.SystemCoded(
			protocol.CodeProcessProtected, "不能结束面板或 agent 进程")
	}
	if err := syscall.Kill(req.PID, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return protocol.SystemProcessKillResult{}, protocol.SystemCoded(
				protocol.CodeProcessNotFound, "进程不存在或已经退出")
		}
		if errors.Is(err, syscall.EPERM) {
			return protocol.SystemProcessKillResult{}, protocol.SystemCoded(
				protocol.CodeProcessProtected, "权限不足，无法结束该进程")
		}
		return protocol.SystemProcessKillResult{}, protocol.SystemCoded(
			protocol.CodeSystemError, "发送 SIGTERM 失败："+err.Error())
	}
	terminated := s.waitGone(ctx, req.PID)
	return protocol.SystemProcessKillResult{PID: req.PID, Signal: "SIGTERM", Terminated: terminated}, nil
}

func (s *linuxService) waitGone(ctx context.Context, pid int) bool {
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-deadline.C:
			return false
		case <-tick.C:
			if _, err := os.Stat(s.procPath(pid)); errors.Is(err, os.ErrNotExist) {
				return true
			}
		}
	}
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
