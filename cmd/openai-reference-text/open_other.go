//go:build !unix

package main

import "os"

// The caller performs a regular-file Lstat before opening and checks descriptor
// and path identity afterwards. No path is ever opened for writing.
func openInput(filename string) (*os.File, error) {
	return os.Open(filename)
}
