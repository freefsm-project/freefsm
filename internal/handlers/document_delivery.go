package handlers

import (
	"errors"
	"fmt"
	"html"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/delivery"
	"github.com/freefsm-project/freefsm/internal/ent"
	"github.com/freefsm-project/freefsm/internal/instancecontrol"
	"github.com/freefsm-project/freefsm/internal/middleware"
	"github.com/freefsm-project/freefsm/internal/services"
	"github.com/freefsm-project/freefsm/internal/templates"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func safeEmailHTML(body string) string {
	return "<!doctype html><html><body><p>" + strings.ReplaceAll(html.EscapeString(body), "\n", "<br>\n") + "</p></body></html>"
}

func composeHTMLDefault(svc *delivery.Service, r *http.Request, kind string, doc documentPDF, cs *ent.CompanySettings) (string, error) {
	u, ok := middleware.UserFromContext(r.Context())
	if !ok || u == nil {
		return "", delivery.ErrForbidden
	}
	raw, err := svc.HTMLTemplate(r.Context(), u.CompanyID, kind)
	if err != nil {
		return "", err
	}
	values := documentEmailValues(doc, cs)
	for k, v := range values {
		values[k] = html.EscapeString(v)
	}
	return services.RenderEmailTemplate(raw, values), nil
}

func selectedEmailHTML(text, htmlBody string) string {
	if htmlBody != "" {
		return htmlBody
	}
	return safeEmailHTML(text)
}

func writeDeliveryError(w http.ResponseWriter, r *http.Request, err error, data templates.DocumentEmailData) {
	switch {
	case errors.Is(err, instancecontrol.ErrEmailDisabled), errors.Is(err, instancecontrol.ErrEmailUnavailable), errors.Is(err, instancecontrol.ErrMaintenance):
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	case errors.Is(err, delivery.ErrForbidden):
		http.Error(w, "Forbidden", http.StatusForbidden)
	case errors.Is(err, delivery.ErrNotFound):
		http.NotFound(w, r)
	case errors.Is(err, delivery.ErrIdempotencyConflict):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, delivery.ErrInvalid):
		data.Error = err.Error()
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = templates.DocumentEmailCompose(data).Render(r.Context(), w)
	default:
		internalServerError(w, r, "queue document delivery", err)
	}
}

func deliveryHistoryRows(r *http.Request, svc *delivery.Service, company int64, ref delivery.DocumentRef) ([]templates.DeliveryHistoryRow, error) {
	items, err := svc.History(r.Context(), company, ref)
	if err != nil {
		return nil, err
	}
	var candidates []int64
	for _, item := range items {
		if item.SenderRecorded && (item.State == "failed" || item.State == "bounced") {
			candidates = append(candidates, item.ID)
		}
	}
	var retry map[int64]bool
	if req, ok := authorization.FromContext(r.Context()); ok && len(candidates) > 0 {
		retry, err = req.Service.DeliveryRetryOptions(r.Context(), req.Actor, ref.Type, ref.ID, candidates)
		if err != nil {
			return nil, err
		}
	}
	rows := make([]templates.DeliveryHistoryRow, 0, len(items))
	for _, item := range items {
		rows = append(rows, templates.DeliveryHistoryRow{ID: item.ID, State: item.State, Recipients: strings.Join(item.To, ", "), QueuedAt: deliveryTime(item.CreatedAt), AcceptedAt: deliveryTime(item.AcceptedAt), DeliveredAt: deliveryTime(item.DeliveredAt), BouncedAt: deliveryTime(item.BouncedAt), FailedAt: deliveryTime(item.FailedAt), OpenedAt: deliveryTime(item.LastOpenAt), OpenCount: item.OpenCount, Attempts: item.LifetimeAttemptCount, LastError: item.LastError, CanRetry: retry[item.ID], RetryKey: uuid.NewString()})
		row := &rows[len(rows)-1]
		row.NextAttemptAt, row.FirstOpenAt, row.TrackingEnabled = deliveryTime(item.NextAttemptAt), deliveryTime(item.FirstOpenAt), item.TrackingEnabled
		for _, e := range item.Events {
			row.Events = append(row.Events, templates.DeliveryEventRow{At: deliveryTime(&e.At), Kind: e.Kind, State: e.State, Reason: e.Reason, Provider: e.Provider, Attempt: e.Attempt, Evidence: e.Evidence})
		}
	}
	return rows, nil
}

func deliveryTime(value *time.Time) string {
	if value == nil {
		return ""
	}
	return value.Format("2006-01-02 15:04")
}

func retryDocumentDelivery(svc *delivery.Service, objectType string, w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	deliveryID, deliveryErr := strconv.ParseInt(chi.URLParam(r, "delivery_id"), 10, 64)
	if err != nil || deliveryErr != nil {
		http.NotFound(w, r)
		return
	}
	if err = r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	key, err := uuid.Parse(r.FormValue("idempotency_key"))
	if err != nil {
		http.Error(w, "valid idempotency UUID is required", http.StatusUnprocessableEntity)
		return
	}
	u, ok := middleware.UserFromContext(r.Context())
	if !ok || u == nil {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	history, err := svc.History(r.Context(), u.CompanyID, delivery.DocumentRef{Type: objectType, ID: id})
	if err != nil {
		internalServerError(w, r, "load delivery", err)
		return
	}
	found := false
	for _, item := range history {
		if item.ID == deliveryID {
			found = true
			break
		}
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	err = svc.ManualRetry(r.Context(), delivery.Actor{ID: u.ID, CompanyID: u.CompanyID, Role: u.Role}, deliveryID, r.FormValue("reason"), key)
	if err != nil {
		switch {
		case errors.Is(err, authorization.ErrForbidden), errors.Is(err, authorization.ErrNotFound), errors.Is(err, authorization.ErrPending):
			authorizationError(w, r, err)
		case errors.Is(err, instancecontrol.ErrEmailDisabled), errors.Is(err, instancecontrol.ErrEmailUnavailable), errors.Is(err, instancecontrol.ErrMaintenance):
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
		case errors.Is(err, delivery.ErrForbidden):
			http.Error(w, "Forbidden", http.StatusForbidden)
		case errors.Is(err, delivery.ErrNotFound):
			http.NotFound(w, r)
		case errors.Is(err, delivery.ErrInvalid):
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		case errors.Is(err, delivery.ErrIdempotencyConflict):
			http.Error(w, err.Error(), http.StatusConflict)
		default:
			internalServerError(w, r, "retry delivery", err)
		}
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/%ss/%d?flash=Delivery+retry+request+recorded.+Check+Delivery+History+for+the+current+state", objectType, id), http.StatusSeeOther)
}
