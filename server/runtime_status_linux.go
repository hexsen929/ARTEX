//go:build linux

package server

import (
	"context"
	"os"
	"strconv"
	"strings"
)

func readHostResourceCounters(_ context.Context, path string) hostResourceCounters {
	var out hostResourceCounters
	if data, err := os.ReadFile("/proc/stat"); err == nil {
		out.cpuTotal, out.cpuIdle, out.cpuCounters = parseLinuxCPU(string(data))
	}
	if data, err := os.ReadFile("/proc/meminfo"); err == nil {
		out.memoryUsed, out.memoryTotal = parseLinuxMemory(string(data))
	}
	out.diskUsed, out.diskTotal = readResourceDisk(path)
	return out
}

func parseLinuxCPU(data string) (total, idle uint64, ok bool) {
	line, _, _ := strings.Cut(data, "\n")
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0, false
	}
	// guest and guest_nice are already included in user and nice; adding them
	// again would overstate utilization on hosts running virtual machines.
	for index, text := range fields[1:min(len(fields), 9)] {
		value, err := strconv.ParseUint(text, 10, 64)
		if err != nil {
			return 0, 0, false
		}
		total += value
		if index == 3 || index == 4 {
			idle += value
		}
	}
	return total, idle, true
}

func parseLinuxMemory(data string) (used, total uint64) {
	values := map[string]uint64{}
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err == nil {
			values[strings.TrimSuffix(fields[0], ":")] = value * 1024
		}
	}
	total = values["MemTotal"]
	available, exists := values["MemAvailable"]
	if !exists {
		available = values["MemFree"] + values["Buffers"] + values["Cached"] + values["SReclaimable"]
		available -= min(available, values["Shmem"])
	}
	return total - min(total, available), total
}
