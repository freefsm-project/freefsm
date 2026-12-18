package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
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

func main() {
	if err := run(); err != nil {
		slog.Error("freefsm stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	configFile := flag.String("config", "", "path to config file (optional)")
	seedFlag := flag.Bool("seed", false, "seed demo data and exit")
	migrateFlag := flag.Bool("migrate", false, "recover, migrate and verify the instance, then exit")
	recoverAdmin := flag.String("recover-admin", "", "reset an existing enabled Admin by email; read password and confirmation from stdin, then exit")
	workflowPreflight := flag.String("workflow-preflight", "", "write pre-044 workflow evidence to a new restricted JSON file and exit")
	var credentialAction string
	flag.Func("credentials", "operator SMTP credential maintenance: inventory, migrate (private JSON stdin), rotate, or verify-active; stop the service first", func(action string) error {
		if action == "" {
			return errors.New("select a credentials operation")
		}
		credentialAction = action
		return nil
	})
	flag.Parse()
	if credentialAction != "" && (*workflowPreflight != "" || *migrateFlag || *seedFlag || *recoverAdmin != "" || flag.NArg() != 0) {
		return errors.New("-credentials cannot be combined with another operation or positional arguments")
	}
	if *workflowPreflight != "" && (*migrateFlag || *seedFlag || *recoverAdmin != "") {
		return errors.New("-workflow-preflight cannot be combined with another operation")
	}
	if (*recoverAdmin != "" && (*seedFlag || *migrateFlag)) || (*seedFlag && *migrateFlag) {
		return errors.New("-recover-admin, -seed and -migrate are mutually exclusive")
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
	if credentialAction != "" {
		logWriter = os.Stderr // Reserve stdout for the secret-free JSON inventory.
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
		logWriter = io.MultiWriter(logWriter, f)
	}

	logger := slog.New(slog.NewTextHandler(logWriter, &slog.HandlerOptions{Level: logLevel}))
	slog.SetDefault(logger)

	slog.Info("starting freefsm", "version", config.Version, "commit", config.Commit)
	control, err := instancecontrol.New(cfg.StateDir)
	if err != nil {
		return err
	}
	if credentialAction == "" && *recoverAdmin == "" && *workflowPreflight == "" && !*seedFlag && !*migrateFlag {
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
	defer manager.Shutdown()
	if credentialAction != "" {
		return runCredentialMaintenance(context.Background(), cfg.DSN(), manager, credentialAction, os.Stdin, os.Stdout)
	}
	if *workflowPreflight != "" {
		return manager.WithOperatorAccess(context.Background(), func(ctx context.Context) error {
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
		if err := checkInitialCredentials(context.Background(), cfg.DSN(), control, manager); err != nil {
			return err
		}
	}
	startup, err := manager.BeginStartup(context.Background())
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
		if err := recoverAdminPassword(cfg, *recoverAdmin); err != nil {
			return err
		}
		if err := startup.Finish(context.Background()); err != nil {
			return err
		}
		slog.Info("existing Admin password recovered; password change required at next browser login; all sessions and recovery links revoked")
		return nil
	}
	startupCtx := context.Background()
	if err := manager.RefreshConnections(); err != nil {
		return err
	}

	db, err := database.Connect(startupCtx, cfg.DSN())
	if err != nil {
		slog.Error("database connect", "error", err)
		return err
	}
	defer db.Close()
	pool = db.Pool
	slog.Info("database connected")
	preflightCtx, preflightCancel := context.WithTimeout(startupCtx, 15*time.Second)
	err = db.CheckCompatibility(preflightCtx)
	preflightCancel()
	if err != nil {
		return err
	}

	integrationWarnings, err := db.IntegrationPreflight(startupCtx)
	if err != nil {
		return err
	}
	for _, warning := range integrationWarnings {
		slog.Warn("integration preflight", "review", warning)
	}
	if err := db.Migrate(startupCtx, database.MigrationFS()); err != nil {
		slog.Error("database migrate", "error", err)
		return err
	}
	slog.Info("database migrations applied")
	policyTx, err := db.Pool.Begin(startupCtx)
	if err != nil {
		return err
	}
	defer policyTx.Rollback(context.Background())
	if err := emailpolicy.Import(startupCtx, policyTx, control.LegacyEmailDisabled); err != nil {
		return err
	}
	if err := policyTx.Commit(startupCtx); err != nil {
		return err
	}
	control.SetEmailPolicy(func(ctx context.Context) (bool, error) {
		if err := manager.RefreshConnections(); err != nil {
			return false, err
		}
		policy, err := emailpolicy.Read(ctx, db.Pool, false)
		return policy.Enabled, err
	})
	if *migrateFlag {
		return startup.Finish(startupCtx)
	}

	if *seedFlag {
		sqldb, err := openEntDB(cfg.DSN())
		if err != nil {
			slog.Error("ent database connect", "error", err)
			return err
		}
		entClient := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, sqldb)))
		defer entClient.Close()
		if err := database.Seed(startupCtx, entClient); err != nil {
			slog.Error("seed demo data", "error", err)
			return err
		}
		slog.Info("demo data seeded successfully")
		return startup.Finish(startupCtx)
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
		instanceRoutes{control: control, refresh: manager.RefreshConnections, backup: backupRouter, apiOrigins: cfg.API.CORSOrigins},
	)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	workerEmail := services.NewControlledEmailService(services.NewCompanySettingsService(entClient), control)
	worker := &delivery.Worker{
		Service: deliveryService,
		Sender:  delivery.NewSMTPSender(workerEmail),
		Hook:    statusflow.NewAcceptanceHook(statusflow.New(db.Pool)),
	}
	srv := newHTTPServer(cfg.Addr, applicationHandler)
	listener, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return errors.New("cannot bind FREEFSM_ADDR; check the TCP address, port availability and service permissions")
	}
	if err := startup.Finish(startupCtx); err != nil {
		listener.Close()
		return err
	}
	workerDone := make(chan struct{})
	recoveryDone := make(chan struct{})
	exportDone := make(chan struct{})
	leaseBillingDone := make(chan struct{})
	go func() {
		defer close(leaseBillingDone)
		if err := authorization.New(db.Pool).RunLeaseBilling(ctx, control, manager.RefreshConnections); err != nil && !errors.Is(err, context.Canceled) {
			slog.Error("Lease billing worker stopped", "error", err)
		}
	}()
	go func() {
		defer close(exportDone)
		if err := exports.Product(db.Pool).Run(ctx, control, manager.RefreshConnections); err != nil && !errors.Is(err, context.Canceled) {
			slog.Error("export worker stopped")
		}
	}()
	go func() {
		defer close(recoveryDone)
		if err := services.NewPasswordResetService(entClient, db.Pool).RunDispatch(ctx, workerEmail, manager.RefreshConnections); err != nil && !errors.Is(err, context.Canceled) {
			slog.Error("recovery worker stopped")
		}
	}()
	go func() {
		defer close(workerDone)
		if err := worker.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			slog.Error("document delivery worker stopped", "error", err)
		}
	}()

	serverErr := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", listener.Addr())
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	select {
	case err := <-serverErr:
		slog.Error("server", "error", err)
		stop()
		serverErr = nil
	case <-ctx.Done():
	}

	slog.Info("shutting down")
	// Cancellation reaches active billing transactions before application pools
	// close; wait for rollback/commit and admission release on every exit path.
	defer func() { stop(); <-leaseBillingDone }()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("server shutdown", "error", err)
		return err
	}
	select {
	case <-workerDone:
	case <-shutdownCtx.Done():
		slog.Warn("document delivery worker drain timed out")
	}
	manager.Shutdown()
	select {
	case <-exportDone:
	case <-shutdownCtx.Done():
		slog.Warn("export worker drain timed out")
	}
	select {
	case <-recoveryDone:
	case <-shutdownCtx.Done():
		slog.Warn("recovery worker drain timed out")
	}
	if serverErr == nil {
		return errors.New("HTTP server stopped unexpectedly")
	}
	return nil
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
