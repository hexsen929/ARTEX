//go:build darwin

package server

import "testing"

func TestParseDarwinResources(t *testing.T) {
	data := "CPU usage: 30.0% user, 20.0% sys, 50.0% idle\nCPU usage: 4.0% user, 6.0% sys, 90.0% idle\n"
	cpu := parseDarwinCPU(data)
	if cpu == nil || *cpu != 10 {
		t.Fatalf("must use the current second sample, got %v", cpu)
	}
	if parseDarwinCPU("CPU usage: 30.0% user, 20.0% sys, 50.0% idle") != nil {
		t.Fatal("a boot-average-only result must be unavailable")
	}
	used, total := parseDarwinMemory("Mach Virtual Memory Statistics: (page size of 16384 bytes)\nPages free: 10.\nPages inactive: 20.\nPages wired down: 30.\n", 100*16384)
	if total != 100*16384 || used != 70*16384 {
		t.Fatalf("memory used = %d / %d", used, total)
	}
	if used, total := parseDarwinMemory("not vm_stat", 100); used != 0 || total != 0 {
		t.Fatalf("malformed memory result accepted: %d / %d", used, total)
	}
}
