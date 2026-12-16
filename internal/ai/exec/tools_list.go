package exec

import "saopanel/pkg/tool"

// Tools returns every executable skill tool in a stable order.
func (r *Runner) Tools() []tool.Tool {
	out := make([]tool.Tool, 0, 64)
	for _, group := range [][]tool.Tool{
		r.siteTools(), r.appstoreTools(), r.dockerTools(), r.fileTools(), r.databaseTools(),
		r.logsTools(), r.systemTools(), r.cronTools(), r.netTools(), r.redisTools(),
		r.siteLifecycleTools(), r.databaseLifecycleTools(), r.appstoreLifecycleTools(),
		r.firewallTools(), r.cmdTools()} {
		out = append(out, group...)
	}
	return out
}

// Names returns the tool names, for tests and allowlist checks.
func Names(list []tool.Tool) []string {
	out := make([]string, 0, len(list))
	for _, t := range list {
		out = append(out, t.Name)
	}
	return out
}
