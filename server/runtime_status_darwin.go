//go:build darwin

package server

import (
	"context"
	"regexp"
	"strconv"
	"strings"
)

var darwinCPUUsage = regexp.MustCompile(`CPU usage:\s*([\d.]+)% user,\s*([\d.]+)% sys,\s*([\d.]+)% idle`)
var darwinPageSize = regexp.MustCompile(`page size of (\d+) bytes`)

func readHostResourceCounters(ctx context.Context, path string) hostResourceCounters {
	var out hostResourceCounters
	// top's first CPU row is a boot average. Use the second one-second sample
	// so the panel reflects current host load rather than a process percentage.
	if data, err := resourceCommand(ctx, "/usr/bin/top", "-l", "2", "-s", "1", "-n", "0").Output(); err == nil {
		out.cpuPercent = parseDarwinCPU(string(data))
	}
	if totalData, err := resourceCommand(ctx, "/usr/sbin/sysctl", "-n", "hw.memsize").Output(); err == nil {
		total, _ := strconv.ParseUint(strings.TrimSpace(string(totalData)), 10, 64)
		if data, err := resourceCommand(ctx, "/usr/bin/vm_stat").Output(); err == nil {
			out.memoryUsed, out.memoryTotal = parseDarwinMemory(string(data), total)
		}
	}
	out.diskUsed, out.diskTotal = readResourceDisk(path)
	return out
}

func parseDarwinCPU(data string) *float64 {
	matches := darwinCPUUsage.FindAllStringSubmatch(data, -1)
	if len(matches) < 2 {
		return nil
	}
	row := matches[len(matches)-1]
	idle, err := strconv.ParseFloat(row[3], 64)
	if err != nil || idle < 0 || idle > 100 {
		return nil
	}
	value := 100 - idle
	return &value
}

func parseDarwinMemory(data string, total uint64) (uint64, uint64) {
	match := darwinPageSize.FindStringSubmatch(data)
	if len(match) != 2 || total == 0 {
		return 0, 0
	}
	pageSize, err := strconv.ParseUint(match[1], 10, 64)
	if err != nil || pageSize == 0 {
		return 0, 0
	}
	pages := map[string]uint64{}
	for _, line := range strings.Split(data, "\n") {
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimSuffix(strings.TrimSpace(value), ".")
		if count, err := strconv.ParseUint(value, 10, 64); err == nil {
			pages[name] = count
		}
	}
	free, ok := pages["Pages free"]
	if !ok {
		return 0, 0
	}
	// Inactive pages are reclaimable. Compressed and wired pages remain used.
	available := (free + pages["Pages inactive"]) * pageSize
	return total - min(total, available), total
}
