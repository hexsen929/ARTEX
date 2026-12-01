//go:build linux

package server

import "testing"

func TestParseLinuxResources(t *testing.T) {
	total, idle, ok := parseLinuxCPU("cpu 100 20 30 400 50 10 5 2 80 15\ncpu0 1 2 3 4\n")
	if !ok || total != 617 || idle != 450 {
		t.Fatalf("cpu counters = %d, %d, %v", total, idle, ok)
	}
	if _, _, ok := parseLinuxCPU("cpu not-a-counter 0 0 0"); ok {
		t.Fatal("malformed counters accepted")
	}
	used, memoryTotal := parseLinuxMemory("MemTotal: 1000 kB\nMemAvailable: 250 kB\nMemFree: 100 kB\n")
	if memoryTotal != 1000*1024 || used != 750*1024 {
		t.Fatalf("memory = %d / %d", used, memoryTotal)
	}
	used, memoryTotal = parseLinuxMemory("MemTotal: 1000 kB\nMemFree: 100 kB\nCached: 200 kB\nBuffers: 20 kB\nSReclaimable: 30 kB\nShmem: 50 kB\n")
	if memoryTotal != 1000*1024 || used != 700*1024 {
		t.Fatalf("fallback memory = %d / %d", used, memoryTotal)
	}
}
