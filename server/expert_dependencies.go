package server

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
)

type expertDependencies struct {
	Ready                    bool     `json:"ready"`
	MissingTools             []string `json:"missing_tools"`
	DisabledTools            []string `json:"disabled_tools"`
	UnavailableRuntimeTools  []string `json:"unavailable_runtime_tools"`
	UnboundTools             []string `json:"unbound_tools"`
	MissingSkills            []string `json:"missing_skills"`
	UnboundSkills            []string `json:"unbound_skills"`
	OptionalUnavailableTools []string `json:"optional_unavailable_tools"`
}

type expertTemplateItem struct {
	expertTemplate
	Dependencies expertDependencies `json:"dependencies"`
}

func (d expertDependencies) UnavailableTools() []string {
	names := append(append(append([]string{}, d.MissingTools...), d.DisabledTools...), d.UnavailableRuntimeTools...)
	names = append(names, d.UnboundTools...)
	slices.Sort(names)
	return slices.Compact(names)
}

func inspectExpertDependencies(v expertTemplate, catalog map[string]*db.Tool, runtime map[string]bool, skills map[string]bool, installed bool, visibleSkills map[string]bool) expertDependencies {
	d := expertDependencies{MissingTools: []string{}, DisabledTools: []string{}, UnavailableRuntimeTools: []string{}, UnboundTools: []string{}, MissingSkills: []string{}, UnboundSkills: []string{}, OptionalUnavailableTools: []string{}}
	for _, name := range v.Tools {
		tool := catalog[name]
		optional := slices.Contains(v.OptionalTools, name)
		unavailable := tool == nil || !tool.Enabled || !runtime[name] || installed && !slices.Contains(tool.Agents, v.Key)
		if optional {
			if unavailable {
				d.OptionalUnavailableTools = append(d.OptionalUnavailableTools, name)
			}
			continue
		}
		switch {
		case tool == nil:
			d.MissingTools = append(d.MissingTools, name)
		case !tool.Enabled:
			d.DisabledTools = append(d.DisabledTools, name)
		case !runtime[name]:
			d.UnavailableRuntimeTools = append(d.UnavailableRuntimeTools, name)
		case installed && !slices.Contains(tool.Agents, v.Key):
			d.UnboundTools = append(d.UnboundTools, name)
		}
	}
	for _, name := range v.Skills {
		if !skills[name] {
			d.MissingSkills = append(d.MissingSkills, name)
		} else if installed && !visibleSkills[name] {
			d.UnboundSkills = append(d.UnboundSkills, name)
		}
	}
	d.Ready = len(d.UnavailableTools()) == 0 && len(d.MissingSkills) == 0 && len(d.UnboundSkills) == 0
	return d
}

func (s *Server) expertRuntimeTools() map[string]bool {
	// A DB row is not proof of a callable implementation. Check the actual
	// current host list and built-in task tool constructors as well.
	runtime := map[string]bool{}
	for _, seed := range agent.BuiltinToolSeeds() {
		runtime[seed.Key] = true
	}
	host, _ := s.hostTools()
	for _, tool := range host {
		runtime[tool.Name()] = true
	}
	return runtime
}

func (s *Server) expertSkillAvailable(name string) bool {
	if !validSkillName(name) {
		return false
	}
	if ok, _, err := resolveSkillFile(s.skillDir, name, "SKILL.md"); err == nil && ok {
		// resolveSkillFile fences symlinks; stat only confirms it is a file.
		info, err := os.Stat(filepath.Join(s.skillDir, name, "SKILL.md"))
		return err == nil && info.Mode().IsRegular()
	}
	return false
}

func (s *Server) expertTemplateStatus(v expertTemplate, installed bool) (expertDependencies, error) {
	rows, err := s.m.pg.ListTools()
	if err != nil {
		return expertDependencies{}, err
	}
	catalog := make(map[string]*db.Tool, len(rows))
	for _, row := range rows {
		catalog[row.Key] = row
	}
	visibleSkills := map[string]bool{}
	if installed {
		role, err := s.m.pg.GetAgentByKey(v.Key)
		if err != nil {
			return expertDependencies{}, err
		}
		if role != nil {
			names, err := s.m.pg.AgentSkillNames(role.ID)
			if err != nil {
				return expertDependencies{}, err
			}
			for _, name := range names {
				visibleSkills[name] = true
			}
		}
	}
	skills := map[string]bool{}
	for _, name := range v.Skills {
		skills[name] = s.expertSkillAvailable(name)
	}
	return inspectExpertDependencies(v, catalog, s.expertRuntimeTools(), skills, installed, visibleSkills), nil
}
