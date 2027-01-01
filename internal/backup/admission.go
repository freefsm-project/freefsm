package backup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/freefsm-project/freefsm/internal/instancecontrol"
)

// WithWorkflowPreflight permits read-only workflow inventory after a rejected
// first migration, even though ordinary admission must remain closed.
func (m *Manager) WithWorkflowPreflight(ctx context.Context, review func(context.Context) error) error {
	return m.withOperatorAccess(ctx, true, review)
}

// WithOperatorAccess reserves a stable generation for standalone upgrade
// review and credential maintenance. It never recovers or publishes admission.
func (m *Manager) WithOperatorAccess(ctx context.Context, run func(context.Context) error) error {
	return m.withOperatorAccess(ctx, false, run)
}

func (m *Manager) withOperatorAccess(ctx context.Context, workflowReview bool, run func(context.Context) error) error {
	unlock, err := m.cfg.Control.OperationLock()
	if err != nil {
		return err
	}
	defer unlock()
	if err := m.requireNoJournal(); err != nil {
		return err
	}
	if workflowReview && m.cfg.Control.ClosedBootstrap() {
		// Never treat a missing journal as proof of a pristine bootstrap.
		// Even an orphaned generation or diagnostic requires startup recovery.
		entries, err := os.ReadDir(m.root)
		if err != nil || len(entries) != 0 {
			return ErrRecoveryRequired
		}
		if err := m.waitForToolRelease(ctx); err != nil {
			return err
		}
		return run(ctx)
	}
	if !m.BeforeVerifiedAdmission() {
		var release func()
		ctx, release, err = m.cfg.Control.Enter(ctx)
		if err != nil {
			return err
		}
		defer release()
	}
	return run(ctx)
}

// BeforeVerifiedAdmission identifies a fresh or legacy installation under
// OperationLock. Legacy restore retained its generation after cleanup, but
// never an admission decision. A journal, pending activity, modern resolution
// or unknown artifact must go through recovery instead of credential bootstrap.
func (m *Manager) BeforeVerifiedAdmission() bool {
	if _, err := os.Lstat(filepath.Join(m.cfg.StateDir, "maintenance")); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	entries, err := os.ReadDir(m.root)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		switch entry.Name() {
		case "schema-generation.json":
			if _, err := m.resolutionGeneration(); err != nil {
				return false
			}
		case "last-failure.json":
			if !entry.Type().IsRegular() {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// VerifyAdmission is read-only persistence reconciliation under Control's D1
// locks. It never chooses a generation or performs recovery/cleanup.
func (m *Manager) VerifyAdmission(data json.RawMessage) error {
	var b resolutionBinding
	if json.Unmarshal(data, &b) != nil {
		return ErrRecoveryRequired
	}
	canonical, err := json.Marshal(b)
	if err != nil || string(canonical) != string(data) {
		return ErrRecoveryRequired
	}
	if b.Destination != m.destinationIdentity() || b.UploadRoot != resolutionHash("upload-root", m.cfg.UploadDir) {
		return ErrRecoveryRequired
	}
	if _, err = m.readResolution(b, resolutionReady); err != nil {
		return err
	}
	return m.verifyGeneration(b)
}

func (m *Manager) verifyGeneration(b resolutionBinding) error {
	generation, err := m.resolutionGeneration()
	if err != nil {
		return err
	}
	if b.Generation != generation {
		return ErrRecoveryRequired
	}
	return nil
}

// PrepareAdmission accepts only the lease held by this Manager's verification
// path. Neither raw binding strings nor a ready file can create this entitlement.
func (m *Manager) PrepareAdmission(ctx context.Context, lease *instancecontrol.MaintenanceLease) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if lease != m.maintenance || m.releaseBinding == nil {
		return nil, ErrRecoveryRequired
	}
	b, err := json.Marshal(*m.releaseBinding)
	if err != nil {
		return nil, err
	}
	if err = m.VerifyAdmission(b); err != nil {
		return nil, err
	}
	return b, nil
}

func (m *Manager) beginMaintenance(ctx context.Context) (func(), error) {
	if m.maintenance != nil {
		return nil, ErrRecoveryRequired
	}
	l, err := m.cfg.Control.BeginMaintenance(ctx)
	if err != nil {
		return nil, err
	}
	m.maintenance = l
	m.releaseBinding = nil
	return func() { l.Close(); m.maintenance = nil; m.releaseBinding = nil }, nil
}

func (m *Manager) retainResolution(b resolutionBinding) error {
	if m.maintenance == nil {
		return ErrRecoveryRequired
	}
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return m.maintenance.RetainResolution(data)
}

func (m *Manager) advanceResolution(b resolutionBinding, stage resolutionStage) error {
	dir, err := m.resolutionDirectory()
	if err != nil {
		return err
	}
	defer dir.Close()
	r, err := m.readResolutionAt(dir, b, "")
	if err != nil {
		return err
	}
	if stageRank(r.Stage) >= stageRank(stage) {
		return nil
	}
	r.Stage = stage
	return m.persistResolution(r)
}

// verifyInstalled runs against the actual destination while exclusive admission
// is held. Journal selection still owns recovery; this is not a second engine.
func (m *Manager) verifyInstalled(ctx context.Context) error {
	files, err := inventory(ctx, m.cfg.UploadDir)
	if err != nil {
		return err
	}
	if err := m.verifyInstalledData(ctx, files); err != nil {
		return err
	}
	if err := m.verifyInstalledCredentials(ctx, false); err != nil {
		return err
	}
	return syncDir(m.cfg.UploadDir)
}

func (m *Manager) verifyInstalledFiles(ctx context.Context, includeLogos bool) error {
	files, err := inventory(ctx, m.cfg.UploadDir)
	if err != nil {
		return err
	}
	_, err = m.fileMappings(ctx, files, includeLogos)
	return err
}

func (m *Manager) retainedBinding() (resolutionBinding, error) {
	var b resolutionBinding
	if m.maintenance == nil {
		return b, ErrRecoveryRequired
	}
	data := m.maintenance.PreviousResolution()
	if len(data) == 0 || string(data) == "null" {
		return b, os.ErrNotExist
	}
	if json.Unmarshal(data, &b) != nil {
		return b, ErrRecoveryRequired
	}
	if err := validateResolution(resolutionRecord{Version: 1, Binding: b, Stage: resolutionSelected}); err != nil {
		return b, err
	}
	if b.Destination != m.destinationIdentity() || b.UploadRoot != resolutionHash("upload-root", m.cfg.UploadDir) {
		return b, ErrRecoveryRequired
	}
	return b, nil
}

// active is the ordinary backup owner still holding OperationLock. Its capture
// can release admission before encryption finishes, but its interruption fallback
// is not yet an observed outcome. Startup has no active owner and must replay it.
func (m *Manager) finishAdmission(ctx context.Context, active *job) error {
	b, bindingErr := m.retainedBinding()
	if bindingErr != nil && !errors.Is(bindingErr, os.ErrNotExist) {
		return bindingErr
	}
	if err := m.verifyInstalled(ctx); err != nil {
		return err
	}
	generation, err := m.resolutionGeneration()
	if errors.Is(err, os.ErrNotExist) && errors.Is(bindingErr, os.ErrNotExist) {
		if err = m.advanceGeneration(); err == nil {
			generation, err = m.resolutionGeneration()
		}
	}
	if err != nil {
		return err
	}
	if errors.Is(bindingErr, os.ErrNotExist) {
		b = resolutionBinding{Kind: "bootstrap", Transition: m.maintenance.Transition(), Destination: m.destinationIdentity(), UploadRoot: resolutionHash("upload-root", m.cfg.UploadDir), Generation: generation, Outcome: "no-replacement"}
		if err = m.persistResolution(resolutionRecord{Version: 1, Binding: b, Stage: resolutionSelected}); err != nil {
			return err
		}
		if err = m.retainResolution(b); err != nil {
			return err
		}
	}
	if b.Generation != generation {
		return ErrRecoveryRequired
	}
	if active == nil {
		if err = m.replayPending(ctx); err != nil {
			return err
		}
	}
	if err = m.advanceResolution(b, resolutionResolved); err != nil {
		return err
	}
	if err = m.requireNoJournalExceptOwner(active); err != nil {
		return err
	}
	entries, err := os.ReadDir(m.root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			if err = cleanupAbandoned(filepath.Join(m.root, entry.Name())); err != nil {
				return err
			}
		}
	}
	if err = syncDir(m.root); err != nil {
		return err
	}
	if m.cfg.ResetConnections != nil {
		m.cfg.ResetConnections()
	}
	if err = m.advanceResolution(b, resolutionReady); err != nil {
		return err
	}
	if err = m.check("release-ready"); err != nil {
		return err
	}
	m.releaseBinding = &b
	if err = m.clear(ctx); err != nil {
		return err
	}
	return m.check("admission-opened")
}

// Startup retains operation and exclusive maintenance through recovery and the
// caller's migration/initialization. Failure or Close alone never opens admission.
type Startup struct {
	m               *Manager
	release, unlock func()
	done            bool
}

// CheckMigrationFiles checks the source before any pending migration can
// commit. Finish still verifies the resulting generation before admission.
func (s *Startup) CheckMigrationFiles(ctx context.Context, includeLogos bool) error {
	if s.done || s.m == nil {
		return ErrRecoveryRequired
	}
	return safeMigrationFileError(s.m.verifyInstalledFiles(ctx, includeLogos))
}

// Startup logs the returned error. Only engine reasons are fixed literals;
// filesystem, driver and wrapper messages can contain private source data.
func safeMigrationFileError(err error) error {
	if _, ok := err.(*engineError); ok || err == nil {
		return err
	}
	return &migrationFileError{cause: err}
}

type migrationFileError struct{ cause error }

func (e *migrationFileError) Unwrap() error { return e.cause }

func (e *migrationFileError) Error() string {
	var engine *engineError
	switch {
	case errors.As(e.cause, &engine):
		return engine.reason
	case errors.Is(e.cause, context.Canceled):
		return context.Canceled.Error()
	case errors.Is(e.cause, context.DeadlineExceeded):
		return context.DeadlineExceeded.Error()
	default:
		return "cannot verify source uploads; check storage access and database read permissions"
	}
}

func (m *Manager) recoveryFailure(err error) error {
	err = classified(FailureRecoveryRequired, err)
	m.reportFailure(err, "recovering")
	return err
}

func (m *Manager) BeginStartup(ctx context.Context) (*Startup, error) {
	unlock, err := m.cfg.Control.OperationLock()
	if err != nil {
		return nil, err
	}
	release, err := m.beginMaintenance(ctx)
	if err != nil {
		unlock()
		return nil, err
	}
	s := &Startup{m: m, release: release, unlock: unlock}
	if err = m.recoverClosed(ctx); err != nil {
		defer s.Close()
		return nil, m.recoveryFailure(err)
	}
	return s, nil
}

func (s *Startup) Close() {
	if !s.done {
		s.done = true
		s.release()
		s.unlock()
	}
}
func (s *Startup) Finish(ctx context.Context) error {
	if s.done {
		return ErrRecoveryRequired
	}
	if err := s.m.finishAdmission(ctx, nil); err != nil {
		return s.m.recoveryFailure(err)
	}
	s.Close()
	return nil
}

func (m *Manager) recoverClosed(ctx context.Context) error {
	// A killed capture can leave a tool running without a restore journal.
	if err := m.waitForToolRelease(ctx); err != nil {
		return err
	}
	b, err := os.ReadFile(m.journalPath())
	if err == nil {
		var j journal
		if err = json.Unmarshal(b, &j); err != nil {
			return err
		}
		// Replacement advances the generation before the journal selects its
		// outcome. Let recovery retain the resulting binding first.
		if err = m.resolve(ctx, j); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Even without a journal, reject a generation change before the caller
	// can review or mutate the installation. Finish rechecks before admission.
	binding, err := m.retainedBinding()
	if errors.Is(err, os.ErrNotExist) {
		// Fresh and legacy installations have no retained decision yet.
		return nil
	}
	if err != nil {
		return err
	}
	return m.verifyGeneration(binding)
}
