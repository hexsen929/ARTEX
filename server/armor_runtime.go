package server

import (
	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/goaltext"
	"github.com/hexsen929/openai/kb"
)

func (s *Server) initArmorRuntime() {
	if s.m == nil || s.m.pg == nil {
		return
	}
	agent.SetArmorRuntime(s.m.ArmorPromptFor, s.m.ArmorEnabled)
	agent.InstallRefusalSink(&pgRefusalSink{pg: s.m.pg})
	s.reloadGoaltextRules()
	s.refreshRefusalFallback()
}

// armorReferenceView only changes the model-facing reference copy. Stored
// content, stable identifiers, source evidence links and exported text remain
// available exactly as the operator saved them.
func (m *Manager) armorReferenceView(e kb.Entry) kb.Entry {
	if !m.ArmorEnabled() {
		return e
	}
	e.Title = goaltext.Normalize(e.Title)
	e.Description = goaltext.Normalize(e.Description)
	e.Usage = goaltext.Normalize(e.Usage)
	e.Content = goaltext.Normalize(e.Content)
	e.VerifiedNote = goaltext.Normalize(e.VerifiedNote)
	return e
}

func (s *Server) armorAgentDTO(a *db.Agent) AgentDTO {
	dto := agentDTO(a)
	dto.Armor = s.m.ArmorAgentEnabled(a.Key)
	return dto
}
