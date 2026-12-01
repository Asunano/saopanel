package monitor

import "net/http"

// HTTP serves /api/monitor. Every route is administrator-only.
func (m *Module) HTTP() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /overview", m.handleOverview)
	mux.HandleFunc("GET /history", m.handleHistory)
	mux.HandleFunc("GET /alerts/rules", m.handleRules)
	mux.HandleFunc("POST /alerts/rules", m.handleCreateRule)
	mux.HandleFunc("PUT /alerts/rules/{id}", m.handleUpdateRule)
	mux.HandleFunc("DELETE /alerts/rules/{id}", m.handleDeleteRule)
	mux.HandleFunc("GET /alerts/events", m.handleEvents)
	mux.HandleFunc("POST /alerts/events/{id}/ack", m.handleAckEvent)
	mux.HandleFunc("POST /alerts/events/{id}/close", m.handleCloseEvent)
	mux.HandleFunc("GET /alerts/channels", m.handleChannels)
	mux.HandleFunc("POST /alerts/channels", m.handleCreateChannel)
	mux.HandleFunc("PUT /alerts/channels/{id}", m.handleUpdateChannel)
	mux.HandleFunc("DELETE /alerts/channels/{id}", m.handleDeleteChannel)
	mux.HandleFunc("POST /alerts/channels/{id}/test", m.handleTestChannel)
	return mux
}
