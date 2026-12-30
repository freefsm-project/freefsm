package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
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

// A legacy operator must be able to follow the preflight remediation without
// opening an unmigrated instance. Check before publishing the first closure;
// startup repeats the check under its exclusive lease before any migration.
func checkInitialCredentials(ctx context.Context, dsn string, control *instancecontrol.Control, manager *backup.Manager) error {
	unlock, err := control.OperationLock()
	if err != nil {
		return err
	}
	defer unlock()
	if !manager.BeforeVerifiedAdmission() {
		return nil
	}
	db, err := database.Connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.IntegrationPreflight(ctx)
	return err
}

func validateCredentialAction(action string) error {
	switch action {
	case "inventory", "rotate", "verify-active", "migrate":
		return nil
	default:
		return errors.New("use -credentials inventory, migrate, rotate, or verify-active")
	}
}

func runCredentialMaintenance(ctx context.Context, dsn string, manager *backup.Manager, action string, input *os.File, output io.Writer) error {
	if err := validateCredentialAction(action); err != nil {
		return err
	}
	var reviews []database.LegacyCredentialReview
	if action == "migrate" {
		var err error
		reviews, err = readCredentialReview(input)
		if err != nil {
			return err
		}
	}
	return manager.WithOperatorAccess(ctx, func(ctx context.Context) error {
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
	})
}
