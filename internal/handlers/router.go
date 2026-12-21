package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/config"
	"github.com/freefsm-project/freefsm/internal/conversion"
	"github.com/freefsm-project/freefsm/internal/customfields"
	"github.com/freefsm-project/freefsm/internal/delivery"
	"github.com/freefsm-project/freefsm/internal/ent"
	"github.com/freefsm-project/freefsm/internal/instancecontrol"
	"github.com/freefsm-project/freefsm/internal/middleware"
	"github.com/freefsm-project/freefsm/internal/objectref"
	"github.com/freefsm-project/freefsm/internal/requestlimits"
	"github.com/freefsm-project/freefsm/internal/services"
	"github.com/freefsm-project/freefsm/internal/settlement"
	"github.com/freefsm-project/freefsm/internal/statusflow"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func New(db *pgxpool.Pool, entClient *ent.Client, sessions *services.SessionService, cfg *config.Config, controls ...*instancecontrol.Control) http.Handler {
	return NewWithRequestLimits(db, entClient, sessions, cfg, requestlimits.New(), controls...)
}

func NewWithRequestLimits(db *pgxpool.Pool, entClient *ent.Client, sessions *services.SessionService, cfg *config.Config, limits *requestlimits.Limiter, controls ...*instancecontrol.Control) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.SafeReadFailures)
	authority := authorization.New(db)
	authorization.InstallCustomerBoundary(entClient)
	authorization.InstallItemBoundary(entClient)
	authorization.InstallNavigationReadBoundary(entClient)
	authorityHandler := authorizationHandler{svc: authority}
	var control *instancecontrol.Control
	if len(controls) > 0 {
		control = controls[0]
	}

	userService := services.NewUserService(entClient, db)
	userFn := func(ctx context.Context, userID int64) (*middleware.UserInfo, error) {
		u, err := userService.GetByID(ctx, userID)
		if err != nil {
			if ent.IsNotFound(err) {
				return nil, services.ErrInvalidSession
			}
			return nil, err
		}
		if !u.IsActive {
			return nil, services.ErrInvalidSession
		}
		principal, authErr := authority.Administrator(ctx, authorization.Actor{UserID: userID})
		// A non-administrator still has a valid Principal. Dependency failures
		// must not turn its grants into an empty, apparently authoritative set.
		if authErr != nil && !errors.Is(authErr, authorization.ErrForbidden) && !errors.Is(authErr, authorization.ErrPending) {
			return nil, authErr
		}
		info := &middleware.UserInfo{
			ConfigurationView:      principal.Allows("configuration.company.view", authorization.Configuration) || principal.Allows("configuration.documents.view", authorization.Configuration),
			MailSettingsView:       principal.Allows("configuration.mail.view", authorization.Configuration),
			MapSettingsView:        principal.Allows("configuration.maps.view", authorization.Configuration),
			ID:                     u.ID,
			Name:                   u.Name,
			Email:                  u.Email,
			Role:                   u.Role,
			AuthorizationLoaded:    true,
			AuthorizationReady:     principal.Ready,
			ProtectedAdministrator: authErr == nil && principal.Protected && principal.Ready,
			CustomerView:           principal.Allows("customer.view", authorization.All),
			DirectoryView:          principal.Allows("directory.view", authorization.All),
			CustomerCreate:         principal.Allows("customer.create", authorization.All),
			CustomerEdit:           principal.Allows("customer.edit", authorization.All),
			CustomerArchive:        principal.Allows("customer.archive", authorization.All),
			CustomerFinancial:      principal.Allows("customer.financial.view", authorization.All),
			CustomerContext:        principal.Allows("customer.view", authorization.Context),
			CanReviewAuthorization: authErr == nil && principal.Protected,
			FontSize:               u.FontSize,
			LastScheduleTab:        u.LastScheduleTab,
			LastSchedulePeriod:     u.LastSchedulePeriod,
		}
		if u.CompanyID != nil {
			info.CompanyID = *u.CompanyID
		}
		info.ItemPermissions = make(map[string]bool)
		info.NavigationGrants = make(map[string]bool)
		if principal.Ready {
			for _, grant := range principal.Grants {
				info.NavigationGrants[grant.Permission+"/"+string(grant.Scope)] = true
			}
		}
		for _, permission := range []string{"item.view", "item.create", "item.edit", "item.archive", "item.archived.view", "item.restore", "pricebook.view", "pricebook.create", "pricebook.edit", "cost.view", "cost.edit"} {
			info.ItemPermissions[permission] = principal.Allows(permission, authorization.All)
		}
		return info, nil
	}
	authMW := middleware.Auth(sessions, userFn)

	objects := objectref.NewLeaseDirectory(objectref.NewEntDirectory(entClient), db)
	activeObjectGuard := func(objectType objectref.Type) func(http.Handler) http.Handler {
		return requireActiveObject(objects, objectType)
	}
	customerService := services.NewCustomerService(entClient)
	statusService := services.NewStatusService(entClient)
	jobService := services.NewJobService(entClient)
	itemService := services.NewItemService(entClient)
	contactSvc := services.NewCustomerContactService(entClient)
	projectSvc := services.NewProjectService(entClient)
	locationSvc := services.NewLocationService(entClient)
	tagSvc := services.NewTagService(entClient)
	tagLinkSvc := services.NewTagLinkService(entClient, objects)
	activitySvc := services.NewActivityService(entClient, objects)
	activityResolver := services.NewActivityResolver(entClient)
	depSvc := services.NewDependencyService(entClient)
	policySvc := services.NewPolicyService(entClient, objects)
	estimateService := services.NewEstimateService(entClient)
	invoiceService := services.NewInvoiceService(entClient, db)
	settlementService := settlement.New(db)
	conversionService := conversion.New(db)
	statusflowService := statusflow.New(db)
	deliveryService := delivery.New(db, cfg.PublicURL)
	deliveryService.SetInstanceControl(control)
	commentHandler := NewCommentHandler(objects)
	defSvc := services.NewCustomFieldDefinitionService(entClient)
	cfHandler := NewCustomFieldHandler(defSvc)
	timeEntrySvc := services.NewTimeEntryService(entClient)
	dashboardHandler := NewDashboardHandler(services.NewDashboardService(entClient, db), timeEntrySvc)
	// File service
	fileSvc := services.NewFileService(entClient, objects, cfg.UploadDir, cfg.MaxUploadSize)
	fileHandler := NewFileHandler(fileSvc, activitySvc, policySvc, objects)
	activityHandler := NewActivityHandler(activitySvc, activityResolver, policySvc, conversionService)

	customerHandler := NewCustomerHandler(customerService, contactSvc, locationSvc, tagSvc, tagLinkSvc, defSvc, fileSvc, activitySvc, policySvc, jobService, estimateService, invoiceService, statusService, settlementService)
	customerHandler.statusflow = statusflowService
	itemHandler := NewItemHandler(itemService)
	// Asset services
	assetTypeSvc := services.NewAssetTypeService(entClient)
	assetStatusSvc := services.NewAssetStatusService(entClient)
	assetSvc := services.NewAssetService(entClient)

	jobHandler := NewJobHandler(jobService, customerService, statusService, projectSvc, locationSvc, contactSvc, tagSvc, tagLinkSvc, defSvc, assetSvc, assetTypeSvc, assetStatusSvc, fileSvc, activitySvc, userService, policySvc, timeEntrySvc)
	jobHandler.itemSvc = itemService
	jobHandler.statusflow = statusflowService
	projectHandler := NewProjectHandler(projectSvc, customerService, statusService, locationSvc, jobService, tagSvc, tagLinkSvc, defSvc, activitySvc, policySvc)
	projectHandler.fileSvc = fileSvc
	projectHandler.statusflow = statusflowService
	scheduleHandler := NewScheduleHandler(userService, cfg)
	companySettingsSvc := services.NewCompanySettingsService(entClient)
	emailSvc := services.NewControlledEmailService(companySettingsSvc, control)
	inviteSvc := services.NewInvitationService(entClient, db)
	estimateHandler := NewEstimateHandler(estimateService, customerService, jobService, statusService, itemService, invoiceService, tagSvc, tagLinkSvc, defSvc, fileSvc, deliveryService, activitySvc, policySvc, conversionService)
	invoiceHandler := NewInvoiceHandler(invoiceService, customerService, jobService, assetSvc, statusService, itemService, tagSvc, tagLinkSvc, defSvc, fileSvc, deliveryService, activitySvc, policySvc, settlementService, conversionService)
	estimateHandler.statusflow = statusflowService
	invoiceHandler.statusflow = statusflowService
	tagHandler := NewTagHandler(tagSvc, tagLinkSvc, activitySvc, depSvc)
	settingsHandler := NewSettingsHandler(companySettingsSvc, emailSvc, activitySvc, cfg.UploadDir)
	settingsHandler.control = control
	settingsHandler.authority = authority
	settingsHandler.users = userService
	integrations := &integrationHandler{authority: authority, email: emailSvc, control: control, geocoderDefault: cfg.GeocoderURL}
	statusSettingsHandler := NewStatusSettingsHandler(statusflowService)
	userHandler := NewUserHandler(userService, emailSvc, inviteSvc, companySettingsSvc, activitySvc, cfg)
	timeEntryHandler := NewTimeEntryHandler(timeEntrySvc, userService, jobService, activitySvc)
	authHandler := NewAuthHandler(db, sessions, userService, companySettingsSvc, emailSvc, services.NewPasswordResetService(entClient, db), inviteSvc, activitySvc, cfg)
	userHandler.resetSvc = services.NewPasswordResetService(entClient, db)
	passwordHandler := NewPasswordHandler(userService, companySettingsSvc, activitySvc)

	// Asset handlers
	assetHandler := NewAssetHandler(assetSvc, assetTypeSvc, assetStatusSvc, customerService, locationSvc, tagSvc, tagLinkSvc, defSvc, fileSvc, activitySvc, policySvc)
	assetTypeHandler := NewAssetTypeHandler(assetTypeSvc, assetStatusSvc, activitySvc, depSvc)

	// Public routes
	authPostLimiter := authenticationLimits(cfg.API, limits)
	r.Get("/login", authHandler.ServeHTTP)
	r.With(authPostLimiter).Post("/login", authHandler.ServeHTTP)
	r.Get("/forgot-password", authHandler.ForgotPassword)
	r.With(authPostLimiter).Post("/forgot-password", authHandler.ForgotPassword)
	r.Get("/reset-password", authHandler.ResetPassword)
	r.With(authPostLimiter).Post("/reset-password", authHandler.ResetPassword)
	r.Get("/accept-invite", authHandler.AcceptInvite)
	r.With(authPostLimiter).Post("/accept-invite", authHandler.AcceptInvite)

	setupHandler := NewSetupHandler(db, sessions, userService, companySettingsSvc, cfg)
	r.Get("/setup", setupHandler.ServeHTTP)
	r.With(authPostLimiter).Post("/setup", setupHandler.ServeHTTP)

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"ok"}`))
	})

	searchHandler := NewSearchHandler(services.NewSearchService(entClient, db))

	// Authenticated routes
	rootRouter := r
	r.Group(func(r chi.Router) {
		r.Use(authMW)
		r.Use(presentationContext(authority))
		r.Use(middleware.ForcePasswordChange(userService))
		r.Use(bindAuthorization(authority))
		r.Use(guardedOnlineActions(authority, cfg, rootRouter))
		r.Get("/save-actions/{operation}", saveReceiptHandler(authority, false))
		r.Get("/save-actions/{operation}/review", saveReceiptHandler(authority, true))
		r.Get("/save-actions/{operation}/input-access", saveInputAccessHandler(authority, rootRouter))
		r.Get("/change-password", passwordHandler.ChangePassword)
		r.Post("/change-password", passwordHandler.ChangePassword)
		r.Get("/preferences", presentationPreferences(authority))
		r.Get("/sessions", sessionManagement(authority))
		r.Get("/pair", pairingPage(authority))
		r.With(authPostLimiter).Post("/pair/review", pairingPage(authority))
		r.With(authPostLimiter).Post("/pair/approve", pairingPage(authority))
		r.Post("/sessions/revoke-all", sessionManagement(authority))
		r.Post("/sessions/{sessionID}/revoke", sessionManagement(authority))
		r.Get("/users/{userID}/sessions", sessionManagement(authority))
		r.Post("/users/{userID}/sessions/revoke-all", sessionManagement(authority))
		r.Post("/users/{userID}/sessions/{sessionID}/revoke", sessionManagement(authority))
		r.Post("/preferences", presentationPreferences(authority))
		r.Get("/web-actions/{operation}", authorityHandler.WebReceipt)
		r.Get("/settings/invoice-logo", settingsHandler.InvoiceLogo)
		r.Get("/settings", settingsHandler.Show)
		r.Post("/settings", settingsHandler.Save)
		r.Post("/settings/numbering-review", settingsHandler.ReviewNumber)
		r.Post("/settings/invoice-logo", settingsHandler.UploadInvoiceLogo)
		r.With(collectionRead("")).Get("/", dashboardHandler.Index)
		r.With(collectionRead("")).Get("/dashboard/records", dashboardHandler.Records)
		r.With(collectionRead("")).Get("/dashboard/widgets/{type}/refresh", dashboardHandler.RefreshWidget)
		r.With(collectionRead("")).Get("/dashboard/widgets/new", dashboardHandler.NewWidget)
		r.Post("/dashboard/widgets/add", dashboardHandler.AddWidget)
		r.Post("/dashboard/widgets/{id}/remove", dashboardHandler.RemoveWidget)
		r.Post("/dashboard/widgets/reorder", dashboardHandler.ReorderWidget)
		r.Post("/dashboard/widgets/reset", dashboardHandler.ResetWidgets)
		r.Post("/dashboard/widgets/company-default", dashboardHandler.SaveCompanyDefaultWidgets)
		r.With(listState(authority, "search", searchStateSpec())).Get("/search", searchHandler.Search)
		r.Post("/search/reset", resetListState(authority, "search", searchStateSpec()))
		r.Post("/search/state", saveListState(authority, "search", searchStateSpec(), searchHandler.Search))
		r.With(collectionRead("job")).Get("/schedule", scheduleHandler.Index)
		r.With(collectionRead("job")).Get("/schedule/activity", activityHandler.ListSchedule)
		r.Post("/logout", func(w http.ResponseWriter, r *http.Request) {
			handleLogout(w, r, sessions, activitySvc)
		})
		leaseHandler := &LeaseHandler{authority: authority, files: fileSvc, tags: tagSvc, tagLinks: tagLinkSvc, fields: defSvc}
		r.Post("/leases", leaseHandler.Register)
		registerCollectionList(r, authority, "/leases", "leases", "", leaseHandler.List)
		r.Get("/leases/report", leaseHandler.Report)
		r.Get("/leases/new", leaseHandler.New)
		r.Get("/leases/{id}/history", leaseHandler.History)
		r.Get("/leases/{id}/billing/history", leaseHandler.History)
		r.Get("/leases/{id}", leaseHandler.Show)
		r.Post("/leases/{id}", leaseHandler.Save)
		r.Post("/leases/{id}/delete", leaseHandler.Archive)
		r.Post("/leases/{id}/restore", leaseHandler.Restore)
		r.Post("/leases/{id}/finalize", leaseHandler.Finalize)
		r.Get("/leases/{id}/finalize", leaseHandler.FinalizationReview)
		r.Get("/leases/{id}/coverage", leaseHandler.Coverage)
		r.Get("/leases/{id}/notice", leaseHandler.Notice)
		r.Get("/leases/{id}/correction", leaseHandler.Correction)
		r.Get("/leases/{id}/billing/revisions", leaseHandler.BillingRevisions)
		r.Get("/leases/{id}/billing/adjustments", leaseHandler.Adjustments)
		r.Post("/leases/{id}/billing/adjustments", leaseHandler.Adjustments)
		r.Post("/leases/{id}/billing/revisions", leaseHandler.BillingRevisions)
		r.Post("/leases/{id}/correction", leaseHandler.Correction)
		r.Post("/leases/{id}/notice", leaseHandler.Notice)
		r.Get("/leases/{id}/termination-correction", leaseHandler.Notice)
		r.Post("/leases/{id}/termination-correction", leaseHandler.Notice)
		r.Post("/leases/{id}/coverage", leaseHandler.Coverage)
		r.Get("/leases/{id}/billing/periods/{obligation}", leaseHandler.BillingPeriod)
		r.Post("/leases/{id}/billing/periods/{obligation}/replace", leaseHandler.ReplaceBillingPeriod)
		r.Post("/leases/{id}/billing/periods/{obligation}/retry", leaseHandler.RetryBillingPeriod)
		r.Get("/leases/{id}/billing", leaseHandler.Billing)
		r.Post("/leases/{id}/billing", leaseHandler.Billing)
		registerCollectionList(r, authority, "/projects", "projects", "project", projectHandler.List)
		r.With(collectionRead("project")).Get("/projects/activity", activityHandler.ListByType(objectref.TypeProject))
		r.With(detailPresentation("project", policySvc)).Get("/projects/{id}", projectHandler.Show)
		registerCollectionList(r, authority, "/customers", "customers", "", customerHandler.List)
		r.Get("/customers/activity", activityHandler.ListByType(objectref.TypeCustomer))
		r.Get("/customers/new", customerHandler.Create)
		r.Post("/customers", customerHandler.Create)
		r.Get("/customers/{id}/edit", customerHandler.Update)
		r.Post("/customers/{id}", customerHandler.Update)
		r.Get("/customers/{id}/document-defaults", settingsHandler.CustomerDefaults)
		r.Post("/customers/{id}/document-defaults", settingsHandler.CustomerDefaults)
		r.Post("/customers/{id}/delete", customerHandler.Delete)
		r.Post("/customers/{id}/restore", customerHandler.Restore)
		r.Get("/jobs/{id}/customer-context", authorityHandler.Context)
		r.Get("/jobs/{id}/master-context", authorityHandler.MasterContext)
		r.Get("/settings/authorization", authorityHandler.Show)
		r.Get("/directory", authorityHandler.Directory)
		r.Get("/settings/mail", integrations.settings)
		r.Get("/locations/{id}/coordinates", integrations.coordinates)
		r.Post("/locations/{id}/coordinates", integrations.coordinates)
		r.Post("/locations/{id}/coordinates/lookup", integrations.coordinates)
		r.Post("/settings/mail", integrations.settings)
		r.Get("/settings/maps", integrations.settings)
		r.Post("/settings/maps", integrations.settings)
		r.Get("/settings/open-tracking", integrations.settings)
		r.Post("/settings/open-tracking", integrations.settings)
		r.Post("/settings/test-email", integrations.testMail)
		r.Post("/settings/authorization/roles", authorityHandler.SaveRole)
		r.Post("/settings/authorization/roles/remove", authorityHandler.RemoveRole)
		r.Post("/settings/authorization/assign", authorityHandler.Assign)
		r.Post("/settings/authorization/cutover", authorityHandler.Cutover)
		r.Get("/customers/{id}", customerHandler.Show)
		registerCustomerChildren(r)
		for _, kind := range []string{"contact", "location"} {
			registerCollectionList(r, authority, "/"+kind+"s", kind+"s", "", customerChildren(kind))
		}
		registerExports(r, db)
		registerWorkReports(r)
		registerFinancialReports(r)
		registerAudit(r, db)
		r.With(middleware.DispatcherOrAdmin).Get("/customers/{id}/projects/options", projectHandler.ProjectOptions)
		r.With(collectionRead("asset")).Get("/customers/{id}/assets/options", jobHandler.AssetOptions)
		r.Route("/items", func(r chi.Router) {
			registerCollectionList(r, authority, "/", "items", "", itemHandler.List)
			r.Get("/activity", activityHandler.ListByType(objectref.TypeItem))
			r.Post("/inline", itemHandler.CreateInline)
			r.Post("/", itemHandler.Create)
			r.Get("/{id}", func(w http.ResponseWriter, r *http.Request) {
				if chi.URLParam(r, "id") == "new" {
					itemHandler.Create(w, r)
					return
				}
				itemHandler.Show(w, r)
			})
			r.With(activeObjectGuard(objectref.TypeItem)).Get("/{id}/edit", itemHandler.Update)
			r.With(activeObjectGuard(objectref.TypeItem)).Post("/{id}", itemHandler.Update)
			r.With(activeObjectGuard(objectref.TypeItem)).Post("/{id}/delete", itemHandler.Delete)
			r.Post("/{id}/restore", itemHandler.Restore)
		})
		r.With(collectionRead("time")).Get("/time-entries", timeEntryHandler.List)
		r.Get("/time-entries/new", timeEntryHandler.Create)
		r.Post("/time-entries", timeEntryHandler.Create)
		r.Post("/time-entries/clock-in", timeEntryHandler.ClockIn)
		r.Post("/time-entries/clock-out", timeEntryHandler.ClockOut)
		r.With(collectionRead("time")).Get("/time-entries/activity", activityHandler.ListByType(objectref.TypeTimeEntry))
		r.Get("/time-entries/{id}/edit", timeEntryHandler.Update)
		r.Post("/time-entries/{id}", timeEntryHandler.Update)
		r.Get("/time-entries/{id}", timeEntryHandler.Show)
		r.Post("/time-entries/{id}/delete", timeEntryHandler.Delete)
		r.Post("/time-entries/{id}/void", timeEntryHandler.Void)
		registerCollectionList(r, authority, "/jobs", "jobs", "job", jobHandler.List)
		r.With(collectionRead("job")).Get("/jobs/activity", activityHandler.ListByType(objectref.TypeJob))
		r.Post("/jobs/{id}/status", jobHandler.UpdateStatus)
		r.Post("/jobs/{id}/delete", jobHandler.Delete)
		r.Post("/jobs/{id}/restore", jobHandler.Restore)
		r.Get("/jobs/{id}/field-notes", jobHandler.FieldNotes)
		r.Post("/jobs/{id}/field-notes", jobHandler.FieldNotes)
		r.Get("/jobs/{id}/field-notes/history", jobHandler.FieldNotes)
		r.Get("/job-execution-operations/{operation}", jobHandler.ExecutionReceipt)
		r.Post("/jobs/{id}/field-notes/review", jobHandler.FieldNotes)
		r.Post("/projects/{id}/status", transitionStatus(statusflowService, statusflow.Project))
		r.Post("/estimates/{id}/status", transitionStatus(statusflowService, statusflow.Estimate))
		r.Post("/invoices/{id}/status", transitionStatus(statusflowService, statusflow.Invoice))
		r.Post("/jobs/{id}/clock-in", jobHandler.ClockIn)
		r.Post("/jobs/{id}/clock-out", jobHandler.ClockOut)
		r.With(detailPresentation("job", policySvc)).Get("/jobs/{id}", jobHandler.Show)
		for _, parent := range customfields.ExistingParents() {
			if parent.Type == "lease" {
				continue
			} // revisioned fields live in Lease base details
			typ := parent.Type
			r.Get("/"+typ+"s/{id}/custom-fields", cfHandler.Values(typ))
			r.Post("/"+typ+"s/{id}/custom-fields", cfHandler.Values(typ))
		}
		registerCollectionList(r, authority, "/assets", "assets", "asset", assetHandler.List)
		r.With(collectionRead("asset")).Get("/assets/activity", activityHandler.ListByType(objectref.TypeAsset))
		r.With(detailPresentation("asset", policySvc)).Get("/assets/{id}", assetHandler.Show)
		registerCollectionList(r, authority, "/estimates", "estimates", "estimate", estimateHandler.List)
		r.With(collectionRead("estimate")).Get("/estimates/activity", activityHandler.ListByType(objectref.TypeEstimate))
		r.With(detailPresentation("estimate", policySvc)).Get("/estimates/{id}", estimateHandler.Show)
		registerCollectionList(r, authority, "/invoices", "invoices", "invoice", invoiceHandler.List)
		r.With(collectionRead("invoice")).Get("/invoices/activity", activityHandler.ListByType(objectref.TypeInvoice))
		r.With(detailPresentation("invoice", policySvc)).Get("/invoices/{id}", invoiceHandler.Show)

		// Core operational mutations
		r.With(detailsAccess("project")).Get("/projects/new", projectHandler.Create)
		r.With(detailsAccess("project")).Post("/projects", projectHandler.Create)
		r.With(detailsAccess("project")).Post("/projects/inline", projectHandler.CreateInline)
		r.With(detailsAccess("project")).Get("/projects/{id}/edit", projectHandler.Update)
		r.With(detailsAccess("project")).Post("/projects/{id}", projectHandler.Update)
		r.Post("/projects/{id}/delete", projectHandler.Delete)
		r.Post("/projects/{id}/restore", projectHandler.Restore)
		r.With(detailsAccess("job")).Get("/jobs/new", jobHandler.Create)
		r.With(detailsAccess("job")).Post("/jobs", jobHandler.Create)
		r.With(detailsAccess("job")).Get("/jobs/{id}/edit", jobHandler.Update)
		r.With(detailsAccess("job")).Post("/jobs/{id}", jobHandler.Update)
		r.Get("/jobs/{id}/contacts", jobHandler.Contacts)
		r.Post("/jobs/{id}/contacts", jobHandler.Contacts)
		r.Get("/jobs/{id}/links", jobHandler.Links)
		r.Post("/jobs/{id}/links", jobHandler.Links)
		r.Get("/jobs/{id}/dispatch", jobHandler.Dispatch)
		r.Post("/jobs/{id}/dispatch", jobHandler.Dispatch)
		r.Post("/schedule/dispatch", scheduleHandler.ProposeDispatch)
		r.Post("/schedule/move", scheduleHandler.ProposeDispatch)
		r.Post("/schedule/calendar/move", scheduleHandler.ProposeDispatch)
		r.Get("/jobs/{id}/subtasks", jobHandler.Subtasks)
		r.Post("/jobs/{id}/subtasks", jobHandler.Subtasks)
		r.Post("/jobs/{id}/subtasks/review", jobHandler.ReviewSubtasks)
		r.Get("/subtask-operations/{operation}", jobHandler.SubtaskReceipt)
		r.With(detailsAccess("asset")).Get("/assets/new", assetHandler.Create)
		r.With(detailsAccess("asset")).Post("/assets", assetHandler.Create)
		r.With(detailsAccess("asset")).Post("/assets/inline", assetHandler.CreateInline)
		r.With(detailsAccess("asset")).Get("/assets/{id}/edit", assetHandler.Update)
		r.With(detailsAccess("asset")).Post("/assets/{id}", assetHandler.Update)
		r.Post("/assets/{id}/delete", assetHandler.Delete)
		r.Post("/assets/{id}/restore", assetHandler.Restore)
		r.Get("/assets/{id}/associations", assetHandler.Associations)
		r.Get("/assets/{id}/service-entries", serviceEntryHistory)
		r.Get("/assets/{id}/service-entries/{entryID}/revisions", serviceEntryRevisions)
		r.Get("/service-entry-operations/{operation}", serviceEntryReceipt)
		r.Get("/customers/{id}/assets/{assetID}/service-entries", serviceEntryHistory)
		r.Get("/customers/{id}/asset-history", assetHandler.CustomerHistory)
		r.Get("/jobs/{id}/assets", jobHandler.Assets)
		r.Get("/jobs/{id}/assets/{assetID}/service-entries", serviceEntries)
		r.Post("/jobs/{id}/assets/{assetID}/service-entries", serviceEntries)
		r.Post("/jobs/{id}/assets/{assetID}/service-entries/{entryID}", serviceEntries)
		r.Get("/jobs/{id}/assets/{assetID}/service-entries/{entryID}/revisions", serviceEntryRevisions)
		r.Post("/jobs/{id}/assets", jobHandler.Assets)
		r.Post("/assets/{id}/associations/{action}", assetHandler.Associations)
		r.Get("/assets/locations", assetHandler.GetLocations)
		r.With(detailsAccess("estimate")).Get("/estimates/new", estimateHandler.Create)
		r.With(detailsAccess("estimate")).Post("/estimates", estimateHandler.Create)
		r.With(detailsAccess("invoice")).Get("/invoices/new", invoiceHandler.Create)
		r.With(detailsAccess("invoice")).Post("/invoices", invoiceHandler.Create)
		r.Group(func(r chi.Router) {
			r.Use(middleware.DispatcherOrAdmin)
			r.With(activeObjectGuard(objectref.TypeJob)).Post("/jobs/{id}/create-next-occurrence", jobHandler.CreateNextOccurrence)
			r.With(activeObjectGuard(objectref.TypeJob)).Post("/jobs/{id}/cancel-next-occurrence", jobHandler.CancelNextOccurrence)
		})

		// Assigned technicians may create documents from their Jobs and manage them.
		r.Get("/commercial/tax-preview", commercialTaxPreview)
		r.With(activeObjectGuard(objectref.TypeJob)).Post("/jobs/{id}/create-invoice", invoiceHandler.CreateFromJob)
		r.With(activeObjectGuard(objectref.TypeJob)).Get("/jobs/{id}/create-invoice", invoiceHandler.CreateFromJob)
		r.With(activeObjectGuard(objectref.TypeJob)).Post("/jobs/{id}/invoices", invoiceHandler.CreateForJob)
		r.With(activeObjectGuard(objectref.TypeJob)).Post("/jobs/{id}/create-estimate", estimateHandler.CreateFromJob)
		r.With(activeObjectGuard(objectref.TypeEstimate)).Get("/estimates/{id}/edit", estimateHandler.Update)
		r.With(activeObjectGuard(objectref.TypeEstimate)).Post("/estimates/{id}", estimateHandler.Update)
		r.Post("/estimates/{id}/convert", estimateHandler.ConvertToInvoice)
		r.With(activeObjectGuard(objectref.TypeEstimate)).Get("/estimates/{id}/convert", estimateHandler.ConversionPreview)
		r.Get("/settings/custom-fields/cycles/{cycle}/review", cfHandler.HistoricalReview)
		r.Post("/settings/custom-fields/cycles/{cycle}/review", cfHandler.HistoricalReview)
		r.With(activeObjectGuard(objectref.TypeInvoice)).Get("/invoices/{id}/edit", invoiceHandler.Update)
		r.With(activeObjectGuard(objectref.TypeInvoice)).Post("/invoices/{id}", invoiceHandler.Update)
		r.Post("/invoices/{id}/revert-to-estimate", invoiceHandler.RevertToEstimate)
		r.Get("/invoices/{id}/revert-to-estimate", invoiceHandler.ReversionPreview)
		r.Get("/commercial-operations/{operation}", commercialReceiptWeb)
		r.With(activeObjectGuard(objectref.TypeEstimate)).Get("/estimates/{id}/email", estimateHandler.Email)
		r.With(activeObjectGuard(objectref.TypeEstimate)).Post("/estimates/{id}/email", estimateHandler.Email)
		r.With(activeObjectGuard(objectref.TypeEstimate)).Post("/estimates/{id}/deliveries/{delivery_id}/retry", estimateHandler.RetryDelivery)
		r.Get("/estimates/{id}/pdf", estimateHandler.PDF)
		r.Get("/estimates/{id}/pdf/preview", estimateHandler.PreviewPDF)
		r.With(activeObjectGuard(objectref.TypeInvoice)).Get("/invoices/{id}/email", invoiceHandler.Email)
		r.With(activeObjectGuard(objectref.TypeInvoice)).Post("/invoices/{id}/email", invoiceHandler.Email)
		r.With(activeObjectGuard(objectref.TypeInvoice)).Post("/invoices/{id}/deliveries/{delivery_id}/retry", invoiceHandler.RetryDelivery)
		r.Get("/invoices/{id}/pdf", invoiceHandler.PDF)
		r.Get("/invoices/{id}/pdf/preview", invoiceHandler.PreviewPDF)
		r.Post("/invoices/{id}/pdf/save", invoiceHandler.SavePDF)
		r.Post("/estimates/{id}/pdf/save", estimateHandler.SavePDF)
		r.Post("/invoices/{id}/payments", invoiceHandler.RecordPayment)
		r.Post("/invoices/{id}/payments-with-credit", recordInvoicePaymentWithCredit)
		r.Post("/customers/{id}/payments", recordCustomerPayment)
		r.Post("/customers/{id}/credit/refunds", customerHandler.RefundCredit)
		r.Get("/customers/{id}/refunds", customerRefunds)
		r.Get("/refund-operations/{operation}", refundOperationReceipt)
		r.Post("/customers/{id}/credit/refunds/{refund_id}/reverse", customerHandler.ReverseRefund)
		r.Post("/invoices/{id}/payments/{payment_id}/reverse", invoiceHandler.ReversePayment)
		r.Get("/customers/{id}/payments", customerReceipts)
		r.Post("/customers/{id}/payments/{payment_id}/reverse", reverseUnappliedPayment)
		r.Get("/payment-operations/{operation}", paymentOperationReceipt)
		r.Get("/credit-application-operations/{operation}", applicationOperationReceipt)
		r.Get("/invoices/{id}/credit", creditApplications)
		r.Post("/invoices/{id}/credit-applications", invoiceHandler.ApplyCredit)
		r.Post("/invoices/{id}/credit-applications/{application_id}/reverse", invoiceHandler.ReverseCreditApplication)
		r.Get("/settings/payment-methods", paymentMethodsSettings)
		r.Post("/settings/payment-methods/{method}", paymentMethodsSettings)

		// Commercial lifecycle commands enforce independent All Records grants.
		r.With(activeObjectGuard(objectref.TypeEstimate)).Post("/estimates/{id}/delete", estimateHandler.Delete)
		r.With(activeObjectGuard(objectref.TypeInvoice)).Post("/invoices/{id}/delete", invoiceHandler.Delete)
		r.Post("/estimates/{id}/restore", estimateHandler.Restore)
		r.Post("/invoices/{id}/restore", invoiceHandler.Restore)
		// Office-only billing entry points.
		r.Group(func(r chi.Router) {
			r.Use(middleware.DispatcherOrAdmin)
			r.With(activeObjectGuard(objectref.TypeCustomer)).Get("/customers/{id}/create-invoice", invoiceHandler.CreateFromCustomer)
			r.With(activeObjectGuard(objectref.TypeInvoice)).Post("/invoices/{id}/finalize", invoiceHandler.Finalize)
		})

		// Vocabulary configuration and parent-bounded tagging have independent grants.
		r.With(vocabularyGuard("tags", false)).Get("/tags", tagHandler.List)
		r.With(vocabularyGuard("tags", true)).Get("/tags/new", tagHandler.Create)
		r.With(vocabularyGuard("tags", true)).Get("/tags/{id}/edit", tagHandler.Update)
		r.With(vocabularyGuard("tags", false)).Get("/tags/activity", activityHandler.ListByType(objectref.TypeTag))
		r.With(vocabularyGuard("tags", false)).Get("/tags/history", vocabularyHistory("tags"))
		r.With(vocabularyGuard("assets", false)).Get("/settings/assets/history", vocabularyHistory("assets"))
		r.With(vocabularyGuard("assets", false)).Get("/settings/assets", assetTypeHandler.Show)
		r.With(vocabularyGuard("assets", false)).Get("/settings/assets/activity", activityHandler.ListForAssetSettings)
		for _, v := range []struct{ prefix, kind string }{{"/tags", "tag"}, {"/settings/asset-types", "asset_type"}, {"/settings/asset-statuses", "asset_status"}} {
			r.Post(v.prefix, vocabularyMutation(v.kind, "save"))
			r.Post(v.prefix+"/{id}", vocabularyMutation(v.kind, "save"))
			for _, op := range []string{"delete", "retire", "reactivate"} {
				r.Post(v.prefix+"/{id}/"+op, vocabularyMutation(v.kind, op))
			}
		}
		for _, kind := range []string{"customer", "project", "job", "asset", "estimate", "invoice", "lease"} {
			r.Post("/"+kind+"s/{id}/tags/{tag_id}/attach", tagLinkMutation(kind, true, tagSvc, tagLinkSvc))
			r.Post("/"+kind+"s/{id}/tags/{tag_id}/detach", tagLinkMutation(kind, false, tagSvc, tagLinkSvc))
		}

		// Entity comments (list, create, delete)
		r.Get("/estimates/{id}/commercial-history", commercialHistoryHandler("estimate"))
		r.Get("/invoices/{id}/commercial-history", commercialHistoryHandler("invoice"))
		for _, e := range []struct {
			prefix  string
			objType objectref.Type
		}{
			{"/customers", objectref.TypeCustomer},
			{"/leases", objectref.TypeLease},
			{"/jobs", objectref.TypeJob},
			{"/projects", objectref.TypeProject},
			{"/estimates", objectref.TypeEstimate},
			{"/invoices", objectref.TypeInvoice},
			{"/assets", objectref.TypeAsset},
		} {
			r.Get(e.prefix+"/{id}/comments", commentHandler.List(e.objType))
			r.Post(e.prefix+"/{id}/comments", commentHandler.Create(e.objType))
			r.Post(e.prefix+"/{id}/comments/{cid}/delete", commentHandler.Delete(e.objType))
			r.Get(e.prefix+"/{id}/comments/{cid}/audit", commentHandler.Audit(e.objType))
		}

		// Activity
		r.With(collectionRead("activity")).Get("/activity", activityHandler.ListAll)
		for _, e := range []struct {
			prefix  string
			objType objectref.Type
		}{
			{"/customers", objectref.TypeCustomer},
			{"/jobs", objectref.TypeJob},
			{"/projects", objectref.TypeProject},
			{"/estimates", objectref.TypeEstimate},
			{"/invoices", objectref.TypeInvoice},
			{"/assets", objectref.TypeAsset},
			{"/items", objectref.TypeItem},
			{"/time-entries", objectref.TypeTimeEntry},
			{"/users", objectref.TypeUser},
		} {
			r.Get(e.prefix+"/{id}/activity", activityHandler.ListForObject(e.objType))
		}

		// File uploads
		r.Post("/files", fileHandler.Upload)
		r.Get("/files/limits", fileHandler.Limits)
		r.Get("/files/storage-review", fileHandler.StorageReview)
		r.Get("/files/{id}", fileHandler.Download)
		r.Post("/files/{id}/rename", fileHandler.Rename)
		r.Post("/files/{id}/delete", fileHandler.Delete)

		r.Get("/settings/statuses/{type}", statusSettingsHandler.List)
		r.Post("/settings/statuses/{type}", statusSettingsHandler.Create)
		r.Post("/settings/statuses/{type}/{id}", statusSettingsHandler.Update)
		r.Post("/settings/statuses/{type}/{id}/default", statusSettingsHandler.Default)
		r.Post("/settings/statuses/{type}/{id}/move", statusSettingsHandler.Move)
		r.Post("/settings/statuses/{type}/{id}/delete", statusSettingsHandler.Delete)
		// Admin-only routes
		r.Get("/settings/custom-fields", cfHandler.List)
		r.Get("/settings/custom-fields/new", cfHandler.Create)
		r.Post("/settings/custom-fields", cfHandler.Create)
		r.Get("/settings/custom-fields/{id}/edit", cfHandler.Update)
		r.Post("/settings/custom-fields/{id}", cfHandler.Update)
		r.Post("/settings/custom-fields/{id}/delete", cfHandler.Delete)
		r.Group(func(r chi.Router) {
			r.Use(middleware.AdminOnly)
			// Admin activity feeds
			r.Get("/settings/activity/history", activityHandler.ListAll)
			r.Get("/settings/activity", activityHandler.ListByType(objectref.TypeCompanySettings))
			r.Get("/settings/custom-fields/activity", activityHandler.ListByType(objectref.TypeCustomField))
			r.Get("/users/activity", activityHandler.ListByType(objectref.TypeUser))
			r.Get("/settings/advanced", settingsHandler.Show)
			r.Post("/settings/advanced", settingsHandler.Save)
			r.Get("/setup/company", settingsHandler.Show)
			r.Post("/setup/company", settingsHandler.Save)
			r.Post("/settings/enable-email", integrations.enableEmail)
			r.Post("/settings/enable-email/{operation}/reconcile", integrations.reconcileEmail)
			r.Post("/settings/enable-email/{operation}/retry", integrations.retryEmail)
			r.Get("/users", userHandler.List)
			r.Get("/users/new", userHandler.Create)
			r.Post("/users", userHandler.Create)
			r.Get("/users/{id}", userHandler.Show)
			r.Get("/users/{id}/edit", userHandler.Update)
			r.Post("/users/{id}", userHandler.Update)
			r.Post("/users/{id}/disable", userHandler.Disable)
			r.Post("/users/{id}/resend-welcome", userHandler.ResendWelcome)
			r.Post("/users/{id}/resend-recovery", userHandler.ResendRecovery)
			r.Post("/users/{id}/reset-password", userHandler.ResetPassword)
			r.Post("/users/{id}/require-change", authorityHandler.AccountSecurity)
			r.Post("/users/{id}/revoke-sessions", authorityHandler.AccountSecurity)
		})
	})

	return r
}
