package agentcore

import "saopanel/internal/core/mirror"

// currentMirrorMode returns the normalized GitHub download mode for this agent.
// A zero-value Agent (tests, early startup) defaults to mirror.DefaultMode.
func (a *Agent) currentMirrorMode() string {
	if a == nil {
		return mirror.DefaultMode
	}
	if v, ok := a.mirrorMode.Load().(string); ok && v != "" {
		return v
	}
	return mirror.DefaultMode
}

// setMirrorMode installs the mode the panel sent in Welcome. An empty or
// invalid value falls back to auto, matching an old panel that omits the field.
func (a *Agent) setMirrorMode(raw string) {
	if a == nil {
		return
	}
	a.mirrorMode.Store(mirror.ModeOrDefault(raw))
}
