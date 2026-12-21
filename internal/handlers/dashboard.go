package handlers

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/ent"
	"github.com/freefsm-project/freefsm/internal/middleware"
	"github.com/freefsm-project/freefsm/internal/services"
	"github.com/freefsm-project/freefsm/internal/templates"
	"github.com/go-chi/chi/v5"
)

type DashboardHandler struct {
	dashboardSvc *services.DashboardService
	timeEntrySvc *services.TimeEntryService
}

func NewDashboardHandler(dashboardSvc *services.DashboardService, timeEntrySvc *services.TimeEntryService) *DashboardHandler {
	return &DashboardHandler{dashboardSvc: dashboardSvc, timeEntrySvc: timeEntrySvc}
}

func (h *DashboardHandler) Index(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user, ok := middleware.UserFromContext(ctx)
	if !ok || user == nil {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	edit := r.URL.Query().Get("edit_dashboard") == "1"
	load := h.dashboardSvc.Widgets
	if edit {
		load = h.dashboardSvc.EditableWidgets
	}
	widgets, err := load(ctx, dashboardUser(user))
	if err != nil {
		internalServerError(w, r, "load dashboard layout", err)
		return
	}
	page := templates.DashboardData{EditMode: edit}
	for _, widget := range widgets {
		if h.dashboardSvc.WidgetAllowed(ctx, widget.Type) {
			page.Cards = append(page.Cards, h.loadWidget(r, user, widget))
		}
	}
	templates.DashboardPage(page).Render(ctx, w)
}

func (h *DashboardHandler) Records(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "private, no-store")
	user, ok := middleware.UserFromContext(ctx)
	if !ok || user == nil {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["metric"]) != 1 || len(query["period"]) > 1 || len(query["page"]) > 1 {
		http.Error(w, "Invalid dashboard filter", http.StatusBadRequest)
		return
	}
	page := 1
	if query.Has("page") {
		page, err = strconv.Atoi(query.Get("page"))
		if err != nil || page < 1 {
			http.Error(w, "Invalid page", http.StatusBadRequest)
			return
		}
	}
	const size = 25
	loc, err := middleware.CheckedCompanyLocation(ctx)
	if err != nil {
		internalServerError(w, r, "load dashboard records timezone", err)
		return
	}
	records, err := h.dashboardSvc.Drilldown(ctx, query.Get("metric"), query.Get("period"), page, size, user.CompanyID, loc)
	if errors.Is(err, services.ErrDashboardFilter) {
		http.Error(w, "Invalid dashboard filter", http.StatusBadRequest)
		return
	}
	if err != nil {
		internalServerError(w, r, "load dashboard records", err)
		return
	}
	last := max(1, (records.Total+size-1)/size)
	if page > last {
		query.Set("page", strconv.Itoa(last))
		http.Redirect(w, r, "/dashboard/records?"+query.Encode(), http.StatusSeeOther)
		return
	}
	templates.DashboardRecords(records, templates.PaginationData{
		CurrentPage: page, TotalPages: last,
		BaseURL: "/dashboard/records", Query: query,
	}).Render(ctx, w)
}

func (h *DashboardHandler) RefreshWidget(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	w.Header().Set("Cache-Control", "private, no-store")
	user, ok := middleware.UserFromContext(ctx)
	if !ok || user == nil {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	typ := chi.URLParam(r, "type")
	if !h.dashboardSvc.WidgetAllowed(ctx, typ) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	widgets, err := h.dashboardSvc.Widgets(ctx, dashboardUser(user))
	if err != nil {
		internalServerError(w, r, "load dashboard layout", err)
		return
	}
	for _, widget := range widgets {
		if widget.Type == typ {
			templates.DashboardWidget(h.loadWidget(r, user, widget), r.URL.Query().Get("edit_dashboard") == "1").Render(ctx, w)
			return
		}
	}
	http.NotFound(w, r)
}

func (h *DashboardHandler) loadWidget(r *http.Request, user *middleware.UserInfo, widget services.DashboardWidgetView) templates.DashboardWidgetData {
	ctx := r.Context()
	loc, zoneErr := middleware.CheckedCompanyLocation(ctx)
	if zoneErr != nil {
		// Only elapsed time, exact clock actions and creation links are
		// independent of the company calendar. Label their timestamps UTC.
		if widget.Type != services.WidgetClock && widget.Type != services.WidgetQuickActions {
			return templates.DashboardWidgetData{Widget: widget, Unavailable: true}
		}
		loc = time.UTC
	}
	card := templates.DashboardWidgetData{Widget: widget}
	var err error
	switch widget.Type {
	case services.WidgetClock:
		entry, loadErr := h.timeEntrySvc.GetActiveByUserForCompany(ctx, user.CompanyID, user.ID)
		if loadErr != nil && !ent.IsNotFound(loadErr) {
			err = loadErr
		} else if entry != nil {
			elapsed := time.Since(entry.ClockIn)
			card.ClockWidget = templates.ClockWidgetData{
				EntryID:     entry.ID,
				IsClockedIn: true,
				Duration:    services.TimeEntryDuration(entry.ClockIn, time.Time{}),
				ElapsedMS:   elapsed.Milliseconds(),
				ClockInTime: displayDateTime(ctx, entry.ClockIn) + " " + loc.String(),
			}
		}
	case services.WidgetAssignedWork, services.WidgetTodaySchedule:
		card.Work, err = h.dashboardSvc.DashboardWork(ctx, dashboardUser(user), loc, widget.Type)
	case services.WidgetQuickActions:
		// Creation links come from this request's effective grants.
	default:
		card.Stats, err = h.dashboardSvc.WidgetStats(ctx, widget.Type, user.CompanyID, loc, middleware.CompanyFromContext(ctx))
	}
	if err != nil {
		slog.Error("load dashboard widget", "type", widget.Type, "error", err)
		return templates.DashboardWidgetData{Widget: widget, Unavailable: true}
	}
	card.UpdatedAt = time.Now().In(loc)
	return card
}

func (h *DashboardHandler) NewWidget(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.UserFromContext(r.Context())
	if !ok || user == nil {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	widgets, err := h.dashboardSvc.AvailableWidgets(r.Context(), dashboardUser(user))
	if err != nil {
		internalServerError(w, r, "dashboard layout", err)
		return
	}
	templates.DashboardAddWidgetPage(templates.DashboardAddWidgetData{Widgets: widgets}).Render(r.Context(), w)
}

func (h *DashboardHandler) AddWidget(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.UserFromContext(r.Context())
	if !ok || user == nil {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	if err := h.dashboardSvc.AddWidget(r.Context(), dashboardUser(user), r.FormValue("widget_type")); err != nil {
		internalServerError(w, r, "dashboard layout", err)
		return
	}
	http.Redirect(w, r, "/?edit_dashboard=1", http.StatusSeeOther)
}

func (h *DashboardHandler) RemoveWidget(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.UserFromContext(r.Context())
	if !ok || user == nil {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id == 0 {
		http.Error(w, "Invalid widget", http.StatusBadRequest)
		return
	}
	if err := h.dashboardSvc.RemoveWidget(r.Context(), dashboardUser(user), id); err != nil {
		internalServerError(w, r, "dashboard layout", err)
		return
	}
	http.Redirect(w, r, "/?edit_dashboard=1", http.StatusSeeOther)
}

func (h *DashboardHandler) ReorderWidget(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.UserFromContext(r.Context())
	if !ok || user == nil {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	id, err := strconv.ParseInt(r.FormValue("widget_id"), 10, 64)
	direction := r.FormValue("direction")
	if err != nil || id == 0 || (direction != "up" && direction != "down") {
		http.Error(w, "Invalid widget", http.StatusBadRequest)
		return
	}
	if err := h.dashboardSvc.ReorderWidget(r.Context(), dashboardUser(user), id, direction); err != nil {
		internalServerError(w, r, "dashboard layout", err)
		return
	}
	http.Redirect(w, r, "/?edit_dashboard=1", http.StatusSeeOther)
}

func (h *DashboardHandler) ResetWidgets(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.UserFromContext(r.Context())
	if !ok || user == nil {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if err := h.dashboardSvc.ResetWidgets(r.Context(), dashboardUser(user)); err != nil {
		internalServerError(w, r, "dashboard layout", err)
		return
	}
	http.Redirect(w, r, "/?flash="+url.QueryEscape("Dashboard reset"), http.StatusSeeOther)
}

func (h *DashboardHandler) SaveCompanyDefaultWidgets(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.UserFromContext(r.Context())
	if !ok || user == nil {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if !user.ProtectedAdministrator {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if err := h.dashboardSvc.SaveCompanyDefaultWidgets(r.Context(), dashboardUser(user)); err != nil {
		internalServerError(w, r, "dashboard layout", err)
		return
	}
	http.Redirect(w, r, "/?edit_dashboard=1&flash="+url.QueryEscape("Company dashboard default saved"), http.StatusSeeOther)
}

func dashboardUser(user *middleware.UserInfo) services.DashboardUser {
	return services.DashboardUser{ID: user.ID, Role: user.Role, CompanyID: user.CompanyID}
}

func handleLogout(w http.ResponseWriter, r *http.Request, sessions *services.SessionService, activitySvc *services.ActivityService) {
	cookie, err := r.Cookie("session")
	if err == nil {
		var logoutErr error
		if req, ok := authorization.FromContext(r.Context()); ok {
			logoutErr = req.Service.Logout(r.Context(), req.Actor)
		} else {
			logoutErr = sessions.Delete(r.Context(), cookie.Value)
		}
		if logoutErr != nil {
			internalServerError(w, r, "logout", logoutErr)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name: "session", Value: "", Path: "/", MaxAge: -1,
	})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
