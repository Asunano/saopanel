package ai

import (
	"net/http"

	"saopanel/internal/ai/observability"
)

func (m *Module) handleStats(w http.ResponseWriter, r *http.Request) {
	if !m.adminOnly(w, r) {
		return
	}
	if m.stats == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "stats_unavailable",
			"AI 观测数据尚未接线")
		return
	}
	report, err := m.stats.Stats(r.Context(), r.URL.Query().Get("range"))
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "stats_invalid", err.Error())
		return
	}
	report.Coverage = m.toolCoverage(report.Tools)
	writeJSON(w, http.StatusOK, report)
}

// toolCoverage is visibility vs actual use per namespace. It answers "which
// module has tools the assistant never reaches" without claiming a business
// operation count the registry does not know.
func (m *Module) toolCoverage(rows []observability.ToolRow) []observability.Coverage {
	if m.reg == nil {
		return nil
	}
	used := make(map[string]int, len(rows))
	for _, row := range rows {
		used[row.Module]++
	}
	total := map[string]int{}
	for _, name := range m.reg.ToolNames() {
		owner, _, ok := m.reg.FindTool(name)
		if !ok {
			continue
		}
		total[owner]++
	}
	out := make([]observability.Coverage, 0, len(total))
	for module, n := range total {
		out = append(out, observability.Coverage{
			Module: module, Tools: n, Used: used[module],
			Rate: percentOf(used[module], n),
		})
	}
	sortCoverage(out)
	return out
}

func percentOf(part, total int) float64 {
	if total <= 0 {
		return 0
	}
	return float64(int(float64(part)/float64(total)*1000+0.5)) / 10
}

func sortCoverage(list []observability.Coverage) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j].Module < list[j-1].Module; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}
