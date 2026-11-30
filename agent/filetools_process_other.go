//go:build !unix

package agent

import (
	"errors"
	"os"
)

func sendFileHelperDescriptor(*os.File) error {
	return errors.New("isolated file descriptor transfer unavailable")
}
func (*FileToolProcess) Open(string, string, string, bool) (*os.File, error) {
	return nil, errors.New("isolated file descriptor transfer unavailable")
}
