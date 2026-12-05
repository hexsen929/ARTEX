package server

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/hexsen929/openai/tools"
)

// CheckToolsManifest is a bounded, advisory startup check. Call in a goroutine;
// it only reads files and never executes tools or prevents server startup.
func CheckToolsManifest(parent context.Context, dataDir string) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	path := tools.ManifestPathForData(dataDir)
	manifest, err := tools.Load(path)
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		slog.Warn("[tools] manifest unavailable", "err", err)
		return
	}
	counts := map[tools.Status]int{}
	for _, r := range tools.CheckContext(ctx, manifest, dataDir) {
		counts[r.Status]++
		if r.Status == tools.StatusMismatch || r.HostIncompatible || r.ResolvedWarning != "" || r.PlatformWarning != "" {
			slog.Warn("[tools] advisory inventory finding", "tool", r.Entry.Name, "status", r.Status, "platform", r.PlatformWarning, "resolved", r.ResolvedWarning, "host_incompatible", r.HostIncompatible)
		}
	}
	slog.Info("[tools] advisory inventory completed", "verified", counts[tools.StatusOK], "unpinned", counts[tools.StatusUnpinned], "missing", counts[tools.StatusMissing], "mismatch", counts[tools.StatusMismatch], "interrupted", ctx.Err() != nil)
}
