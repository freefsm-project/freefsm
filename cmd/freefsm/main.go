package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	apiv1 "github.com/freefsm-project/freefsm/internal/api/v1"
	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/backup"
	"github.com/freefsm-project/freefsm/internal/config"
	"github.com/freefsm-project/freefsm/internal/database"
	"github.com/freefsm-project/freefsm/internal/delivery"
	"github.com/freefsm-project/freefsm/internal/emailpolicy"
	"github.com/freefsm-project/freefsm/internal/ent"
	"github.com/freefsm-project/freefsm/internal/exports"
	"github.com/freefsm-project/freefsm/internal/handlers"
	"github.com/freefsm-project/freefsm/internal/instancecontrol"
	"github.com/freefsm-project/freefsm/internal/middleware"
	"github.com/freefsm-project/freefsm/internal/objectref"
	"github.com/freefsm-project/freefsm/internal/requestlimits"
	"github.com/freefsm-project/freefsm/internal/services"
	"github.com/freefsm-project/freefsm/internal/statusflow"
	"github.com/go-chi/chi/v5"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
)

func run(ctx context.Context, phase *processPhase) (result error) {
	configFile := flag.String("config", "", "path to config file (optional)")
	migrateOnly := flag.Bool("migrate", false, "recover the installation, check compatibility, apply pending migrations and exit")
	seedFlag := flag.Bool("seed", false, "seed demo data and exit")
	recoverAdmin := flag.String("recover-admin", "", "reset an existing enabled Admin by email; read password and confirmation from stdin, then exit")
	workflowPreflight := flag.String("workflow-preflight", "", "write pre-044 workflow evidence to a new restricted JSON file and exit")
	// Returning an error from flag.Func echoes the supplied value and exits
	// the process. Report action errors through run instead.
	var actionErr error
	var upgradeAction string
	flag.Func("upgrade-review", "offline pre-076 review (private JSON stdin): review, save-role, approve-user, cutover, dispatch-review, approve-dispatch", func(action string) error {
		if _, known := upgradeActionFields[action]; upgradeAction != "" || !known {
			actionErr = errors.New("select exactly one upgrade review action")
			return nil
		}
		upgradeAction = action
		return nil
	})
	var credentialAction string
	flag.Func("credentials", "operator SMTP credential maintenance: inventory, migrate (private JSON stdin), rotate, or verify-active; stop the service first", func(action string) error {
		if credentialAction != "" || action == "" {
			actionErr = errors.New("select a credentials operation exactly once")
			return nil
		}
		if err := validateCredentialAction(action); err != nil {
			actionErr = err
			return nil
		}
		credentialAction = action
		return nil
	})
	flag.Parse()
	if actionErr != nil {
		return actionErr
	}
	// An explicitly empty maintenance argument must never select service mode.
	var missingArgument bool
	flag.Visit(func(f *flag.Flag) {
		if (f.Name == "recover-admin" || f.Name == "workflow-preflight") && f.Value.String() == "" {
			missingArgument = true
		}
	})
	if missingArgument {
		return errors.New("-recover-admin and -workflow-preflight require nonempty arguments")
	}
	if upgradeAction != "" {
		conflict := flag.NArg() != 0
		flag.Visit(func(f *flag.Flag) {
			if f.Name != "config" && f.Name != "upgrade-review" {
				conflict = true
			}
		})
		if conflict {
			return errors.New("-upgrade-review only accepts -config")
		}
	}
	if flag.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	service := upgradeAction == "" && credentialAction == "" && !*migrateOnly && !*seedFlag && *recoverAdmin == "" && *workflowPreflight == ""
	if service {
		// Losing the supervisor's logging pipe is not a request to terminate.
		// One-shot commands retain normal Unix output-pipeline semantics.
		signal.Ignore(syscall.SIGPIPE)
	}
	if *migrateOnly && (*seedFlag || *recoverAdmin != "" || *workflowPreflight != "" || credentialAction != "") {
		return errors.New("-migrate cannot be combined with another operation or positional arguments")
	}
	if credentialAction != "" && (*workflowPreflight != "" || *seedFlag || *recoverAdmin != "") {
		return errors.New("-credentials cannot be combined with another operation or positional arguments")
	}
	if *workflowPreflight != "" && (*seedFlag || *recoverAdmin != "") {
		return errors.New("-workflow-preflight cannot be combined with another operation")
	}
	if *recoverAdmin != "" && *seedFlag {
		return errors.New("-recover-admin cannot be combined with -seed")
	}

	cfg, err := config.LoadWithFile(*configFile)
	if err != nil {
		slog.Error("config", "error", err)
		return err
	}

	logLevel := new(slog.LevelVar)
	switch cfg.LogLevel {
	case "debug":
		logLevel.Set(slog.LevelDebug)
	case "warn":
		logLevel.Set(slog.LevelWarn)
	case "error":
		logLevel.Set(slog.LevelError)
	default:
		logLevel.Set(slog.LevelInfo)
	}

	var logWriter io.Writer = os.Stdout
	if credentialAction != "" || upgradeAction != "" {
		logWriter = os.Stderr // Reserve stdout for JSON.
	}
	if cfg.LogFile != "" {
		if err := os.MkdirAll(filepath.Dir(cfg.LogFile), 0755); err != nil {
			slog.Error("create log directory", "error", err)
			return err
		}
		f, err := os.OpenFile(cfg.LogFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil {
			slog.Error("open log file", "error", err)
			return err
		}
		defer f.Close()
		phase.logFile.Store(f)
		logWriter = io.MultiWriter(f, logWriter)
	}

	logger := slog.New(slog.NewTextHandler(logWriter, &slog.HandlerOptions{Level: logLevel}))
	slog.SetDefault(logger)
	// Lifecycle evidence has an independent logger so a blocked application
	// handler or an elevated application log threshold does not suppress it.
	phase.logger.Store(slog.New(slog.NewTextHandler(logWriter, nil)))
	defer func() {
		if service {
			result = serviceResult(ctx, result)
		}
		if ctx.Err() != nil && result == nil {
			phase.log("shutdown", "outcome", "clean", "phase", phase.value.Load())
		}
		if result != nil {
			slog.Error("freefsm stopped", "error", result)
		}
	}()

	slog.Info("starting freefsm", "version", config.Version, "commit", config.Commit)
	control, err := instancecontrol.New(cfg.StateDir)
	if err != nil {
		return err
	}
	// Every path that can migrate must exclude a running service, even while
	// that service is idle and its operation lock is available.
	if service || *migrateOnly || *seedFlag || upgradeAction != "" {
		release, err := control.ServiceLock()
		if err != nil {
			return err
		}
		defer release()
	}
	var pool *pgxpool.Pool
	disabledReason := config.BackupDisabledReason()
	backupConfig := backup.Config{
		DSN: cfg.DSN(), UploadDir: cfg.UploadDir, StateDir: cfg.StateDir,
		Version: config.Version, Commit: config.Commit, BuildKind: backup.BuildKind(config.BuildKind), Control: control,
		RecoveryOnly: disabledReason != "",
		ActivitySink: func(ctx context.Context, event backup.ActivityEvent) error {
			return services.WriteBackupActivity(ctx, cfg.DSN(), event)
		},
		ReportFailure: func(d backup.Diagnostic) {
			slog.Error("backup operation diagnostic", "category", d.Failure.Category, "phase", d.Failure.Phase, "diagnostic_id", d.Failure.DiagnosticID, "causes", d.Causes, "persistence_failed", d.PersistenceFailed)
		},
		// Ent uses uncached extended-protocol execution below. Only pgxpool
		// retains prepared statements and needs generation-driven resetting.
		ResetConnections: func() {
			if pool != nil {
				pool.Reset()
			}
		},
	}
	manager, err := backup.New(backupConfig)
	if errors.Is(err, backup.ErrUnsupportedRelease) {
		disabledReason = backup.ErrUnsupportedRelease.Error()
		backupConfig.RecoveryOnly = true
		manager, err = backup.New(backupConfig)
	}
	if err != nil {
		return err
	}
	if credentialAction != "" {
		return runCredentialMaintenance(ctx, cfg.DSN(), manager, credentialAction, os.Stdin, os.Stdout)
	}
	if *workflowPreflight != "" {
		return manager.WithWorkflowPreflight(ctx, func(ctx context.Context) error {
			db, err := database.Connect(ctx, cfg.DSN())
			if err != nil {
				return err
			}
			defer db.Close()
			inventory, err := db.WorkflowPreflight(ctx)
			if err != nil {
				return err
			}
			file, err := os.OpenFile(*workflowPreflight, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return err
			}
			encoder := json.NewEncoder(file)
			encoder.SetIndent("", "  ")
			if err = encoder.Encode(inventory); err != nil {
				file.Close()
				return err
			}
			return file.Close()
		})
	}
	if *recoverAdmin == "" {
		if err := checkInitialCredentials(ctx, cfg.DSN(), control, manager); err != nil {
			return err
		}
	}
	phase.set("recovery")
	startup, err := manager.BeginStartup(ctx)
	if err != nil {
		return err
	}
	defer startup.Close()
	// Interrupted-restore recovery must precede filesystem initialization. Both
	// host recovery and normal startup need this root before Finish verifies the
	// installed instance and opens admission.
	if err := os.MkdirAll(cfg.UploadDir, 0750); err != nil {
		slog.Error("create upload directory", "dir", cfg.UploadDir, "error", err)
		return err
	}
	if stat, err := os.Stat(cfg.UploadDir); err != nil {
		slog.Error("upload directory not accessible", "dir", cfg.UploadDir, "error", err)
		return err
	} else if !stat.IsDir() {
		return errors.New("upload root is not a directory")
	}
	slog.Info("upload directory ready", "dir", cfg.UploadDir)

	if *recoverAdmin != "" {
		if err := recoverAdminPassword(ctx, cfg, *recoverAdmin); err != nil {
			return err
		}
		if err := startup.Finish(ctx); err != nil {
			return err
		}
		slog.Info("existing Admin password recovered; password change required at next browser login; all sessions and recovery links revoked")
		return nil
	}
	if err := manager.RefreshConnections(); err != nil {
		return err
	}

	db, err := database.Connect(ctx, cfg.DSN())
	if err != nil {
		slog.Error("database connect", "error", err)
		return err
	}
	defer db.Close()
	pool = db.Pool
	slog.Info("database connected")
	phase.set("preflight")
	preflightCtx, preflightCancel := context.WithTimeout(ctx, 15*time.Second)
	err = db.CheckCompatibility(preflightCtx)
	preflightCancel()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}

	integrationWarnings, err := db.IntegrationPreflight(ctx)
	if err != nil {
		return err
	}
	for _, warning := range integrationWarnings {
		slog.Warn("integration preflight", "review", warning)
	}
	source, err := db.InspectMigrationSource(ctx)
	if err != nil {
		return err
	}
	if upgradeAction != "" {
		// Keep admission closed until a separate successful migration/startup.
		return runUpgradeReview(ctx, db, upgradeAction, os.Stdin, os.Stdout)
	}
	if source.NeedsFileCheck() {
		if err := startup.CheckMigrationFiles(ctx, source.HasInvoiceLogo); err != nil {
			return fmt.Errorf("pre-migration upload verification: %w", err)
		}
	}
	phase.set("migration")
	if err := db.Migrate(ctx, database.MigrationFS()); err != nil {
		slog.Error("database migrate", "error", err)
		return err
	}
	slog.Info("database migrations applied")
	policyTx, err := db.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer policyTx.Rollback(context.Background())
	if err := emailpolicy.Import(ctx, policyTx, control.LegacyEmailDisabled); err != nil {
		return err
	}
	if err := policyTx.Commit(ctx); err != nil {
		return err
	}
	control.SetEmailPolicy(func(ctx context.Context) (bool, error) {
		if err := manager.RefreshConnections(); err != nil {
			return false, err
		}
		policy, err := emailpolicy.Read(ctx, db.Pool, false)
		return policy.Enabled, err
	})
	if *migrateOnly {
		return startup.Finish(ctx)
	}

	if *seedFlag {
		sqldb, err := openEntDB(cfg.DSN())
		if err != nil {
			slog.Error("ent database connect", "error", err)
			return err
		}
		entClient := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, sqldb)))
		defer entClient.Close()
		if err := database.Seed(ctx, entClient); err != nil {
			slog.Error("seed demo data", "error", err)
			return err
		}
		slog.Info("demo data seeded successfully")
		return startup.Finish(ctx)
	}

	sessions := services.NewSessionService(db.Pool)

	sqldb, err := openEntDB(cfg.DSN())
	if err != nil {
		slog.Error("ent database connect", "error", err)
		return err
	}
	entClient := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, sqldb)))
	defer entClient.Close()
	// Drain engine jobs before closing either application client on every exit.
	defer manager.Shutdown()
	workCtx, stopWorkers := context.WithCancel(ctx)
	defer stopWorkers()
	stopBackup := context.AfterFunc(workCtx, manager.BeginShutdown)
	defer stopBackup()

	webRouter := chi.NewRouter()
	webRouter.Use(middleware.Flash)
	webRouter.Use(middleware.Theme)
	webRouter.Use(middleware.CSRFToken)
	webRouter.Use(middleware.CurrentPath)
	webRouter.Use(middleware.Company(services.NewCompanySettingsService(entClient)))

	webRouter.Handle("/static/*", http.StripPrefix("/static/", staticHandler()))
	deliveryService := delivery.New(db.Pool, cfg.PublicURL)
	deliveryService.SetInstanceControl(control)
	deliveryService.SetBeforeWork(manager.RefreshConnections)
	webRouter.Get("/delivery/open/{token}", deliveryService.OpenHandler)
	requestBudgets := requestlimits.New()
	webRouter.Mount("/", handlers.NewWithRequestLimits(db.Pool, entClient, sessions, cfg, requestBudgets, control))
	backupActivity := handlers.NewActivityHandler(services.NewActivityService(entClient, objectref.NewEntDirectory(entClient)), services.NewActivityResolver(entClient), nil, nil)
	backupRouter := handlers.NewBackupRouter(db.Pool, manager, control, services.NewUserService(entClient), services.NewCompanySettingsService(entClient), sessions, disabledReason, backupActivity)
	applicationHandler := newApplicationHandler(
		apiv1.NewRouterWithDelivery(db.Pool, entClient, sessions, cfg.API, requestBudgets, deliveryService, services.NewFileService(entClient, objectref.NewEntDirectory(entClient), cfg.UploadDir, cfg.MaxUploadSize)),
		webRouter,
		instanceRoutes{control: control, refresh: manager.RefreshConnections, backup: backupRouter, apiOrigins: cfg.API.CORSOrigins, lifetime: workCtx},
	)

	workerEmail := services.NewControlledEmailService(services.NewCompanySettingsService(entClient), control)
	worker := &delivery.Worker{
		Service: deliveryService,
		Sender:  delivery.NewSMTPSender(workerEmail),
		Hook:    statusflow.NewAcceptanceHook(statusflow.New(db.Pool)),
	}
	srv := newHTTPServer(cfg.Addr, applicationHandler)
	listener, err := listenAfterRecovery(ctx, srv.Addr, startup.Finish)
	if err != nil {
		return err
	}
	srv.BaseContext = func(net.Listener) context.Context { return workCtx }
	var workers sync.WaitGroup
	startWorker := func(name string, run func(context.Context) error) {
		workers.Go(func() {
			if workCtx.Err() != nil {
				return
			}
			if err := run(workCtx); err != nil && !errors.Is(err, context.Canceled) {
				slog.Error("worker stopped", "worker", name, "error", err)
			}
		})
	}
	if err := ctx.Err(); err != nil {
		_ = listener.Close()
		return err
	}
	phase.set("serving")
	startWorker("lease billing", func(ctx context.Context) error {
		return authorization.New(db.Pool).RunLeaseBilling(ctx, control, manager.RefreshConnections)
	})
	startWorker("export", func(ctx context.Context) error {
		return exports.Product(db.Pool).Run(ctx, control, manager.RefreshConnections)
	})
	startWorker("recovery dispatch", func(ctx context.Context) error {
		return services.NewPasswordResetService(entClient, db.Pool).RunDispatch(ctx, workerEmail, manager.RefreshConnections)
	})
	startWorker("document delivery", worker.Run)
	// Shutdown joins active handlers; the independent process deadline includes
	// this wait, worker/manager joins, transaction cleanup and database closes.
	shutdownDone := make(chan error, 1)
	context.AfterFunc(workCtx, func() {
		phase.set("draining")
		shutdownDone <- srv.Shutdown(context.Background())
	})
	slog.Info("listening", "addr", listener.Addr())
	err = srv.Serve(serviceListener{Listener: listener, lifetime: workCtx})
	stopWorkers()
	shutdownErr := <-shutdownDone
	workers.Wait()
	phase.set("cleanup")
	if !errors.Is(err, http.ErrServerClosed) {
		return errors.Join(err, shutdownErr)
	}
	return shutdownErr
}

// Listen itself accepts TCP handshakes, even before Serve. Finish verifies
// installed state and replays pending activity first. A subsequent bind failure
// leaves the verified installation open, as a successful -migrate would.
func listenAfterRecovery(ctx context.Context, addr string, finish func(context.Context) error) (net.Listener, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := finish(ctx); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("cannot bind FREEFSM_ADDR; check the TCP address, port availability and service permissions")
	}
	return listener, nil
}

func openEntDB(dsn string) (*sql.DB, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	// Ent's database/sql driver does not explicitly prepare statements. Disable
	// pgx's implicit statement/description caches so schema OIDs cannot survive a
	// restore in idle sql.DB connections. QueryExecModeExec keeps bind parameters.
	cfg.DefaultQueryExecMode = pgx.QueryExecModeExec
	cfg.StatementCacheCapacity = 0
	cfg.DescriptionCacheCapacity = 0
	return stdlib.OpenDB(*cfg), nil
}
