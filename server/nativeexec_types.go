package server

import "github.com/Autumn-27/artex/nativeexec"

type nativeExecState struct {
	Policy     nativeexec.Policy `json:"policy"`
	Executable string            `json:"executable"`
	RealBash   string            `json:"real_bash"`
	Home       string            `json:"home"`
	Temp       string            `json:"temp"`
	ShimDir    string            `json:"shim_dir"`
	ParentPID  int               `json:"parent_pid"`
}

func (p ExecPrivilege) Active() bool { return p.Enabled || p.Native }
