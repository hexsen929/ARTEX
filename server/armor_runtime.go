package server

import (
	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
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

func (s *Server) armorAgentDTO(a *db.Agent) AgentDTO {
	dto := agentDTO(a)
	dto.Armor = s.m.ArmorAgentEnabled(a.Key)
	return dto
}
