package update

import "strings"

// autoCheckEnabled reports whether the daily background loop may contact the
// release source. It deliberately does not gate manual CheckNow.
func (s *Service) autoCheckEnabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings.Enabled
}

func checkable(st Settings) error {
	if strings.TrimSpace(st.url()) == "" {
		return ErrNoURL
	}
	if strings.TrimSpace(st.PubKey) == "" {
		return ErrNoPubKey
	}
	return nil
}
