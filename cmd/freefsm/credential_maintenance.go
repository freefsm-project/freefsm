package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/freefsm-project/freefsm/internal/backup"
	"github.com/freefsm-project/freefsm/internal/database"
	"github.com/freefsm-project/freefsm/internal/instancecontrol"
)

func readCredentialReview(input *os.File) ([]database.LegacyCredentialReview, error) {
	info, err := input.Stat()
	if err != nil {
		return nil, errors.New("cannot inspect credential review stdin")
	}
	// fstat reports the underlying permissions/owner for a filesystem
	// FIFO. An anonymous pipe also reports its creator UID, with private
	// permissions (0600 on Linux; no permission bits on FreeBSD).
	isPipe := info.Mode()&os.ModeNamedPipe != 0
	if (!info.Mode().IsRegular() && !isPipe) || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return nil, errors.New("supply the reviewed JSON on stdin through a same-user owner-only pipe or regular file")
	}
	decoder := json.NewDecoder(input)
	decoder.DisallowUnknownFields()
	var reviews []database.LegacyCredentialReview
	if err := decoder.Decode(&reviews); err != nil || reviews == nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("supply a reviewed JSON array on private stdin for -credentials migrate")
	}
	return reviews, nil
}

func runCredentialMaintenance(ctx context.Context, dsn string, control *instancecontrol.Control, action string, input *os.File, output io.Writer) error {
	var reviews []database.LegacyCredentialReview
	switch action {
	case "inventory", "rotate", "verify-active":
	case "migrate":
		var err error
		reviews, err = readCredentialReview(input)
		if err != nil {
			return err
		}
	default:
		return errors.New("use -credentials inventory, migrate, rotate, or verify-active")
	}
	// Do not run backup recovery, remove a crash-left maintenance marker, or
	// migrate application schemas as a side effect of credential maintenance.
	unlock, err := control.OperationLock()
	if err != nil {
		return err
	}
	defer unlock()
	// Recover owns these durable records; it can be interrupted after writing
	// a journal but before closing admission. Never open it here or guess which
	// database generation is authoritative. Lstat includes dangling links.
	for _, name := range []string{"journal.json", "pending-activity.json"} {
		if _, err := os.Lstat(filepath.Join(control.StateDir(), "backup", name)); !errors.Is(err, os.ErrNotExist) {
			return backup.ErrRecoveryRequired
		}
	}
	ctx, release, err := control.Enter(ctx)
	if err != nil {
		return err
	}
	defer release()
	db, err := database.Connect(ctx, dsn)
	if err != nil {
		return errors.New("credential maintenance cannot connect; check destination database configuration")
	}
	defer db.Close()
	if err := db.CheckCompatibility(ctx); err != nil {
		return err
	}
	status, err := db.CredentialMaintenance(ctx, action, reviews)
	if err != nil {
		return err
	}
	if action == "inventory" {
		return json.NewEncoder(output).Encode(status)
	}
	return nil
}
