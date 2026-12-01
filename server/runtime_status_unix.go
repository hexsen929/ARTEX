//go:build linux || darwin

package server

import "golang.org/x/sys/unix"

func readResourceDisk(path string) (used, total uint64) {
	if path == "" {
		path = "."
	}
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil || stat.Bsize <= 0 {
		return 0, 0
	}
	total = uint64(stat.Blocks) * uint64(stat.Bsize)
	free := uint64(stat.Bfree) * uint64(stat.Bsize)
	return total - min(total, free), total
}
