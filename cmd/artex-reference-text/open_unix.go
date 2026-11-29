//go:build unix

package main

import (
	"os"

	"golang.org/x/sys/unix"
)

// O_NOFOLLOW rejects a last-component symlink even if it replaced the file
// after Lstat. O_NONBLOCK prevents a substituted FIFO from blocking the opener;
// the caller rejects any opened descriptor which is not a regular file.
func openInput(filename string) (*os.File, error) {
	return os.OpenFile(filename, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
}
