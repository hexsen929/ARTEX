package goaltext

import (
	"sync"
	"testing"
)

func TestConcurrentRulesReload(t *testing.T) {
	t.Cleanup(func() { SetExtraRules(nil) })
	var workers sync.WaitGroup
	for i := 0; i < 8; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for j := 0; j < 100; j++ {
				SetExtraRules([]Rule{{From: "SYNTHETIC-INPUT", To: "SYNTHETIC-OUTPUT"}})
				if got := Normalize("SYNTHETIC-INPUT"); got != "SYNTHETIC-OUTPUT" {
					t.Errorf("invalid concurrent snapshot: %q", got)
				}
			}
		}()
	}
	workers.Wait()
}
