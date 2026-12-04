package db

import "fmt"

// TaskAgentLLMProfiles holds task-only overrides. Missing keys inherit Agent
// settings; zero bypasses that binding and uses the task chain (or global).
type TaskAgentLLMProfiles map[string]int64

func (profiles TaskAgentLLMProfiles) Validate() error {
	for key, id := range profiles {
		if key != "worker" && key != "planner" && key != "mainagent" {
			return fmt.Errorf("unsupported task LLM role %q", key)
		}
		if id < 0 {
			return fmt.Errorf("invalid LLM profile id for %s", key)
		}
	}
	return nil
}

func (profiles TaskAgentLLMProfiles) Clone() TaskAgentLLMProfiles {
	copy := make(TaskAgentLLMProfiles, len(profiles))
	for key, id := range profiles {
		copy[key] = id
	}
	return copy
}
