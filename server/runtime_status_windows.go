//go:build windows

package server

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"syscall"
)

func readHostResourceCounters(ctx context.Context, path string) hostResourceCounters {
	var out hostResourceCounters
	volume := filepath.VolumeName(path)
	if len(volume) != 2 || volume[1] != ':' || !((volume[0] >= 'a' && volume[0] <= 'z') || (volume[0] >= 'A' && volume[0] <= 'Z')) {
		volume = "C:"
	}
	// Only a validated drive letter enters this fixed command; no shell or
	// task-provided argument can reach the PowerShell expression.
	script := `$p=Get-CimInstance Win32_PerfFormattedData_PerfOS_Processor -Filter "Name='_Total'";` +
		`$m=Get-CimInstance Win32_OperatingSystem;` +
		`$d=Get-CimInstance Win32_LogicalDisk -Filter "DeviceID='` + strings.ToUpper(volume) + `'";` +
		`@{cpu=$p.PercentProcessorTime;memoryTotal=[uint64]$m.TotalVisibleMemorySize*1024;memoryFree=[uint64]$m.FreePhysicalMemory*1024;diskTotal=[uint64]$d.Size;diskFree=[uint64]$d.FreeSpace}|ConvertTo-Json -Compress`
	command := resourceCommand(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	data, err := command.Output()
	if err != nil {
		return out
	}
	var values struct {
		CPU         *float64 `json:"cpu"`
		MemoryTotal uint64   `json:"memoryTotal"`
		MemoryFree  uint64   `json:"memoryFree"`
		DiskTotal   uint64   `json:"diskTotal"`
		DiskFree    uint64   `json:"diskFree"`
	}
	if json.Unmarshal(data, &values) == nil {
		out.cpuPercent = values.CPU
		out.memoryTotal, out.memoryUsed = values.MemoryTotal, values.MemoryTotal-min(values.MemoryTotal, values.MemoryFree)
		out.diskTotal, out.diskUsed = values.DiskTotal, values.DiskTotal-min(values.DiskTotal, values.DiskFree)
	}
	return out
}
