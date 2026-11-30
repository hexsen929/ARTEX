//go:build unix

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"

	"github.com/Autumn-27/artex/nativeexec"
	"golang.org/x/sys/unix"
)

func sendFileHelperDescriptor(f *os.File) error {
	socket := os.NewFile(3, "file-helper-socket")
	if socket == nil {
		return errors.New("file helper descriptor channel missing")
	}
	defer socket.Close()
	return unix.Sendmsg(int(socket.Fd()), []byte{1}, unix.UnixRights(int(f.Fd())), nil, 0)
}
func (p *FileToolProcess) Open(base, dir, path string, scan bool) (*os.File, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_DGRAM, 0)
	if err != nil {
		return nil, err
	}
	parent := os.NewFile(uintptr(pair[0]), "file-helper-parent")
	child := os.NewFile(uintptr(pair[1]), "file-helper-child")
	defer parent.Close()
	defer child.Close()
	unix.CloseOnExec(pair[0])
	unix.CloseOnExec(pair[1])
	cmd := p.NewCommand(ctx)
	if cmd == nil {
		return nil, errors.New("isolated file helper unavailable")
	}
	raw, _ := json.Marshal(fileHelperRequest{Op: "open", Base: base, Dir: dir, Path: path, Scan: scan})
	cmd.Stdin = bytes.NewReader(raw)
	cmd.ExtraFiles = []*os.File{child}
	var stdout nativeexec.LimitedBuffer
	stdout.Limit = helperMaxResponse
	var stderr nativeexec.LimitedBuffer
	stderr.Limit = 4096
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err = cmd.Run(); err != nil {
		return nil, fmt.Errorf("isolated file open failed: %w: %s", err, stderr.String())
	}
	var response fileHelperResponse
	if err = json.Unmarshal(stdout.Bytes(), &response); err != nil {
		return nil, err
	}
	if response.Error != "" {
		return nil, errors.New(response.Error)
	}
	_ = unix.SetsockoptTimeval(pair[0], unix.SOL_SOCKET, unix.SO_RCVTIMEO, &unix.Timeval{Sec: 2})
	data := make([]byte, 1)
	control := make([]byte, unix.CmsgSpace(4))
	_, n, flags, _, err := unix.Recvmsg(pair[0], data, control, 0)
	if err != nil {
		return nil, err
	}
	if flags&unix.MSG_CTRUNC != 0 {
		return nil, errors.New("truncated file descriptor message")
	}
	messages, err := unix.ParseSocketControlMessage(control[:n])
	if err != nil {
		return nil, err
	}
	var descriptors []int
	for _, message := range messages {
		fd, e := unix.ParseUnixRights(&message)
		if e != nil {
			err = e
			break
		}
		descriptors = append(descriptors, fd...)
	}
	if err != nil || len(descriptors) != 1 {
		for _, fd := range descriptors {
			unix.Close(fd)
		}
		return nil, errors.New("invalid isolated file descriptor response")
	}
	fd := descriptors[0]
	syscall.CloseOnExec(fd)
	file := os.NewFile(uintptr(fd), path)
	if err = checkOpened(file); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}
