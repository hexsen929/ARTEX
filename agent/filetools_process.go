package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync/atomic"
	"time"

	"github.com/Autumn-27/artex/nativeexec"
	actool "github.com/Autumn-27/norma/tool"
)

const FileToolHelperArg = "__artex-file-tool"
const helperMaxRequest = 16 << 20
const helperMaxResponse = 68 << 20

type FileToolProcess struct {
	NewCommand func(context.Context) *exec.Cmd
}

var fileToolProcess atomic.Pointer[FileToolProcess]

func SetFileToolProcess(p *FileToolProcess) { fileToolProcess.Store(p) }
func FileToolProcessActive() bool           { return fileToolProcess.Load() != nil }

type fileHelperRequest struct {
	Op    string          `json:"op"`
	Name  string          `json:"name,omitempty"`
	Base  string          `json:"base,omitempty"`
	Dir   string          `json:"dir,omitempty"`
	Path  string          `json:"path,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
	Scan  bool            `json:"scan,omitempty"`
}
type fileHelperResponse struct {
	Result   actool.Result `json:"result"`
	Error    string        `json:"error,omitempty"`
	Captured bool          `json:"captured,omitempty"`
	Readable bool          `json:"readable,omitempty"`
}

func (p *FileToolProcess) call(ctx context.Context, r fileHelperRequest) (fileHelperResponse, error) {
	var out fileHelperResponse
	if p == nil || p.NewCommand == nil {
		return out, errors.New("isolated file helper is unavailable")
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return out, err
	}
	if len(raw) > helperMaxRequest {
		return out, errors.New("file helper request is too large")
	}
	cmd := p.NewCommand(ctx)
	if cmd == nil {
		return out, errors.New("file helper command is unavailable")
	}
	cmd.Stdin = bytes.NewReader(raw)
	var stdout nativeexec.LimitedBuffer
	stdout.Limit = helperMaxResponse
	var stderr nativeexec.LimitedBuffer
	stderr.Limit = 4096
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err = cmd.Run(); err != nil {
		return out, fmt.Errorf("isolated file helper failed: %w: %s", err, stderr.String())
	}
	if err = json.Unmarshal(stdout.Bytes(), &out); err != nil {
		return out, fmt.Errorf("invalid isolated helper response: %w", err)
	}
	if out.Error != "" {
		return out, errors.New(out.Error)
	}
	if len(out.Result.Extra) != 0 {
		return out, errors.New("file helper returned a privileged extra message")
	}
	return out, nil
}
func (p *FileToolProcess) Call(ctx context.Context, name, base, dir string, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	child, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, err := p.call(child, fileHelperRequest{Op: "tool", Name: name, Base: base, Dir: dir, Input: in})
	if err != nil {
		return actool.Errorf("isolated file operation failed: " + err.Error()), nil
	}
	if out.Captured && !out.Result.IsError {
		out.Result = actool.Text(actool.Capture(tc, out.Result.Flatten()))
	}
	return out.Result, nil
}
func ProbeFileToolProcess(ctx context.Context, path string) error {
	p := fileToolProcess.Load()
	if p == nil {
		return errors.New("file tools do not use an isolated process")
	}
	out, err := p.call(ctx, fileHelperRequest{Op: "probe", Path: path})
	if err != nil {
		return err
	}
	if out.Readable {
		return errors.New("isolated file helper can read a protected server file")
	}
	return nil
}

// File-tool dispatch happens before any server config, secret or database opens.
func RunFileToolHelperIfRequested(argv []string) {
	if len(argv) < 2 || argv[1] != FileToolHelperArg {
		return
	}
	var req fileHelperRequest
	dec := json.NewDecoder(io.LimitReader(os.Stdin, helperMaxRequest+1))
	var response fileHelperResponse
	if err := dec.Decode(&req); err != nil {
		response.Error = "invalid bounded file helper request"
	} else if dec.Decode(new(any)) != io.EOF {
		response.Error = "trailing file helper request data"
	} else {
		switch req.Op {
		case "tool":
			run, ok := confinedFileToolNames[req.Name]
			if !ok {
				response.Error = "unknown confined file tool"
				break
			}
			w, err := openWorkRoot(req.Base, req.Dir)
			if err != nil {
				response.Error = err.Error()
				break
			}
			response.Result, err = run(w, req.Input, &actool.ToolContext{WorkingDir: req.Dir})
			response.Captured = w.captured
			w.Close()
			if err != nil {
				response.Error = err.Error()
			}
		case "probe":
			f, err := os.Open(req.Path)
			if err == nil {
				f.Close()
				response.Readable = true
			}
		case "open":
			var f *os.File
			var err error
			if req.Scan {
				w, e := openWorkRoot(req.Base, req.Dir)
				if e != nil {
					err = e
				} else {
					f, err = openScanOutputFromWorkRoot(w, req.Path)
					w.Close()
				}
			} else {
				f, err = openBbotOutputIn(req.Base, req.Dir, req.Path)
			}
			if err != nil {
				response.Error = err.Error()
			} else {
				defer f.Close()
				if err = sendFileHelperDescriptor(f); err != nil {
					response.Error = err.Error()
				}
			}
		default:
			response.Error = "unknown file helper operation"
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(response); err != nil {
		os.Exit(125)
	}
	os.Exit(0)
}
