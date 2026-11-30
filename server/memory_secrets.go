package server

import "strings"

// Compare registered credentials without persisting or logging the compared
// values. A failed configuration read blocks optional memory, not the task.
func (s *Server) memoryKnownSecret(text string) bool {
	if s == nil || s.m == nil || s.m.pg == nil {
		return true
	}
	profiles, err := s.m.pg.ListProfiles()
	if err != nil {
		return true
	}
	for _, profile := range profiles {
		if len(profile.APIKey) >= 8 && strings.Contains(text, profile.APIKey) {
			return true
		}
	}
	s.cfgMu.Lock()
	key := s.llmCfg.APIKey
	s.cfgMu.Unlock()
	return len(key) >= 8 && strings.Contains(text, key)
}
