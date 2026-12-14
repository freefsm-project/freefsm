package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func (m *Manager) toolLease() (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(m.cfg.StateDir, "postgres-tool.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// The service may have been killed while the tool guardian was still reaping.
// Leave maintenance and evidence in place if it cannot finish.
func (m *Manager) waitForToolRelease(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		f, err := m.toolLease()
		if err == nil {
			return f.Close()
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// pg_stat_activity is operator-visible. The database and role predicates
// identify the destination without putting a credential-derived value here.
const restoreApplicationName = "freefsm-destructive-restore"

// Losing the client socket does not necessarily cancel the current SQL
// statement immediately. Never start rollback while the destination's previous
// pg_restore backend can still run. No signal is sent to a saved backend PID.
func (m *Manager) waitForRestoreBackend(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := m.connect(ctx)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	for {
		var active bool
		err := conn.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity
			WHERE datname=current_database() AND usename=current_user AND pid<>pg_backend_pid()
			AND application_name IN ($1,'pg_restore'))`, restoreApplicationName).Scan(&active)
		if err != nil || !active {
			return err
		}
		select {
		case <-ctx.Done():
			return engineFailure(FailureRecoveryRequired, "previous restore database session has not stopped")
		case <-time.After(50 * time.Millisecond):
		}
	}
}
