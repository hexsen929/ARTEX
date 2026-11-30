//go:build !darwin

package server

func resolveNativeExecPrivilege(int, int, bool) (ExecPrivilege, bool, error) {
	return ExecPrivilege{}, false, nil
}
func prepareNativeExecPrivilege(*ExecPrivilege, string, string, string) error { return nil }
func installNativeBashShim(ExecPrivilege) error                               { return nil }
func runNativeExecShimIfRequested([]string) bool                              { return false }
func nativeIsolationSelfTest(ExecPrivilege, IsolationTargets) error           { return nil }

func runNativeIsolationProbe([]string) bool { return false }
