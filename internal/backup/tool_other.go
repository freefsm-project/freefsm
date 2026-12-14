//go:build !linux && !freebsd

package backup

import (
	"context"
	"os/exec"
)

func (m *Manager) runTool(ctx context.Context, cmd *exec.Cmd) error { return cmd.Run() }
