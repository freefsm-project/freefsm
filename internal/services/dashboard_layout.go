package services

import (
	"context"
	"slices"

	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/protectedaudit"
	"github.com/freefsm-project/freefsm/internal/saveaction"
	"github.com/jackc/pgx/v5"
)

type layoutWidget struct {
	id                  int64
	kind, title, config string
	hidden              bool
}

type dashboardLayout struct {
	id      int64
	scope   string
	widgets []layoutWidget
}

type layoutReader interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

// Resolve the layout and all its rows in one statement. An intentionally
// empty layout is distinct from absence, even during a concurrent reset.
func (s *DashboardService) layout(ctx context.Context, q layoutReader, p authorization.Principal) (dashboardLayout, error) {
	var l dashboardLayout
	rows, err := q.Query(ctx, `WITH selected AS (
		SELECT id,scope FROM dashboard_layouts
		WHERE (scope='user' AND user_id=$1 AND (company_id=$2 OR company_id IS NULL))
		   OR (scope='company_default' AND is_default AND company_id=$2 AND user_id IS NULL)
		ORDER BY (scope='user') DESC, id DESC LIMIT 1
	)
	SELECT l.id,l.scope,coalesce(w.id,0),coalesce(w.widget_type,''),coalesce(w.title,''),coalesce(w.config,'{}'),coalesce(w.hidden,false)
	FROM selected l LEFT JOIN dashboard_widgets w ON w.layout_id=l.id ORDER BY w.position,w.id`, p.UserID, p.CompanyID)
	if err != nil {
		return l, err
	}
	defer rows.Close()
	for rows.Next() {
		var w layoutWidget
		if err := rows.Scan(&l.id, &l.scope, &w.id, &w.kind, &w.title, &w.config, &w.hidden); err != nil {
			return l, err
		}
		if w.id != 0 {
			l.widgets = append(l.widgets, w)
		}
	}
	if err := rows.Err(); err != nil {
		return l, err
	}
	if l.id == 0 {
		// Built-ins use negative IDs so the editor never needs to persist a
		// personal layout merely to display its controls. Keep this order stable.
		for i, d := range s.allWidgetDefinitions() {
			l.widgets = append(l.widgets, layoutWidget{id: -int64(i + 1), kind: d.Type, title: d.Title, config: "{}"})
		}
	}
	return l, nil
}

func (s *DashboardService) readLayout(ctx context.Context, u DashboardUser) (dashboardLayout, authorization.Principal, error) {
	req, ok := dashboardRequest(ctx)
	if !ok || req.Actor.UserID != u.ID {
		return dashboardLayout{}, authorization.Principal{}, authorization.ErrForbidden
	}
	p, err := req.Service.Principal(ctx, req.Actor)
	if err != nil {
		return dashboardLayout{}, p, err
	}
	if p.CompanyID != u.CompanyID {
		return dashboardLayout{}, p, authorization.ErrForbidden
	}
	l, err := s.layout(ctx, req.Service.Pool, p)
	return l, p, err
}

func (s *DashboardService) Widgets(ctx context.Context, u DashboardUser) ([]DashboardWidgetView, error) {
	l, p, err := s.readLayout(ctx, u)
	if err != nil {
		return nil, err
	}
	var views []DashboardWidgetView
	for _, w := range l.widgets {
		if w.hidden || !dashboardWidgetAllowed(p, w.kind) {
			continue
		}
		def, ok := s.widgetDefinition(w.kind)
		if !ok {
			continue
		}
		if w.title == "" {
			w.title = def.Title
		}
		views = append(views, DashboardWidgetView{ID: w.id, Type: w.kind, Title: w.title, Position: len(views), Persisted: l.id != 0, Definition: def})
	}
	return views, nil
}

func (s *DashboardService) EditableWidgets(ctx context.Context, u DashboardUser) ([]DashboardWidgetView, error) {
	return s.Widgets(ctx, u)
}

func (s *DashboardService) AvailableWidgets(ctx context.Context, u DashboardUser) ([]DashboardWidgetDefinition, error) {
	l, p, err := s.readLayout(ctx, u)
	if err != nil {
		return nil, err
	}
	visible := map[string]bool{}
	for _, w := range l.widgets {
		visible[w.kind] = !w.hidden
	}
	var available []DashboardWidgetDefinition
	for _, def := range s.allWidgetDefinitions() {
		if !visible[def.Type] && dashboardWidgetAllowed(p, def.Type) {
			available = append(available, def)
		}
	}
	return available, nil
}

// WithinActor serializes authority changes and layout commands, including
// concurrent first edits and publications where there is no row to lock yet.
func (s *DashboardService) changeLayout(ctx context.Context, u DashboardUser, action string, change func(pgx.Tx, authorization.Principal, dashboardLayout) (int64, error)) error {
	req, ok := dashboardRequest(ctx)
	if !ok || req.Actor.UserID != u.ID {
		return authorization.ErrForbidden
	}
	return req.Service.WithinActor(ctx, req.Actor, func(tx pgx.Tx, p authorization.Principal) error {
		if p.CompanyID != u.CompanyID {
			return authorization.ErrForbidden
		}
		scope := authorization.Own
		if action == "dashboard.defaults" {
			scope = authorization.Sealed
			if !p.Allows(action, scope) {
				return authorization.ErrForbidden
			}
		}
		l, err := s.layout(ctx, tx, p)
		if err != nil {
			return err
		}
		id, err := change(tx, p, l)
		if err != nil {
			return err
		}
		if id == 0 {
			return saveaction.ConfirmNoChange(ctx, tx)
		}
		channel := req.Actor.Channel
		if channel == "" {
			channel = "web"
		}
		rows, err := tx.Query(ctx, `SELECT widget_type FROM dashboard_widgets WHERE layout_id=$1 AND NOT hidden ORDER BY position,id`, id)
		if err != nil {
			return err
		}
		visible, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		return protectedaudit.RecordProduct(ctx, tx, protectedaudit.ProductAction{
			ActorID: p.UserID, RoleID: p.RoleID, Action: action, Scope: string(scope), TargetType: "dashboard_layout", TargetID: id,
			Channel: channel, SessionHash: req.Actor.SessionHash, Detail: map[string]any{"stored_visible_order": visible},
		})
	})
}

func saveLayoutRows(ctx context.Context, tx pgx.Tx, id int64, widgets []layoutWidget) error {
	var batch pgx.Batch
	for i, w := range widgets {
		batch.Queue(`INSERT INTO dashboard_widgets(layout_id,widget_type,title,config,hidden,position)
			VALUES($1,$2,$3,$4,$5,$6)
			ON CONFLICT(layout_id,widget_type) DO UPDATE SET hidden=excluded.hidden,position=excluded.position,updated_at=now()
			WHERE (dashboard_widgets.hidden,dashboard_widgets.position) IS DISTINCT FROM (excluded.hidden,excluded.position)`, id, w.kind, w.title, w.config, w.hidden, i)
	}
	return tx.SendBatch(ctx, &batch).Close()
}

func (l dashboardLayout) savePersonal(ctx context.Context, tx pgx.Tx, p authorization.Principal) (int64, error) {
	if l.scope != DashboardScopeUser {
		err := tx.QueryRow(ctx, `INSERT INTO dashboard_layouts(company_id,user_id,scope,name) VALUES($1,$2,'user','My Dashboard') RETURNING id`, p.CompanyID, p.UserID).Scan(&l.id)
		if err != nil {
			return 0, err
		}
	}
	return l.id, saveLayoutRows(ctx, tx, l.id, l.widgets)
}

func (s *DashboardService) AddWidget(ctx context.Context, u DashboardUser, widgetType string) error {
	return s.changeLayout(ctx, u, "dashboard.show", func(tx pgx.Tx, p authorization.Principal, l dashboardLayout) (int64, error) {
		def, ok := s.widgetDefinition(widgetType)
		if !ok || !dashboardWidgetAllowed(p, widgetType) {
			return 0, authorization.ErrForbidden
		}
		w := layoutWidget{kind: widgetType, title: def.Title, config: "{}"}
		for i, existing := range l.widgets {
			if existing.kind != widgetType {
				continue
			}
			if !existing.hidden {
				return 0, nil
			}
			w = existing
			w.hidden = false
			l.widgets = slices.Delete(l.widgets, i, i+1)
			break
		}
		l.widgets = append(l.widgets, w)
		return l.savePersonal(ctx, tx, p)
	})
}

func (s *DashboardService) RemoveWidget(ctx context.Context, u DashboardUser, widgetID int64) error {
	return s.changeLayout(ctx, u, "dashboard.hide", func(tx pgx.Tx, p authorization.Principal, l dashboardLayout) (int64, error) {
		for i, w := range l.widgets {
			if w.id == widgetID && !w.hidden && dashboardWidgetAllowed(p, w.kind) {
				l.widgets[i].hidden = true
				return l.savePersonal(ctx, tx, p)
			}
		}
		return 0, authorization.ErrNotFound
	})
}

func (s *DashboardService) ReorderWidget(ctx context.Context, u DashboardUser, widgetID int64, direction string) error {
	return s.changeLayout(ctx, u, "dashboard.reorder", func(tx pgx.Tx, p authorization.Principal, l dashboardLayout) (int64, error) {
		step := 1
		if direction == "up" {
			step = -1
		} else if direction != "down" {
			return 0, authorization.ErrConflict
		}
		for i, w := range l.widgets {
			if w.id != widgetID || w.hidden || !dashboardWidgetAllowed(p, w.kind) {
				continue
			}
			for j := i + step; j >= 0 && j < len(l.widgets); j += step {
				other := l.widgets[j]
				if other.hidden || !dashboardWidgetAllowed(p, other.kind) {
					continue
				}
				l.widgets[i], l.widgets[j] = other, w
				return l.savePersonal(ctx, tx, p)
			}
			return 0, nil
		}
		return 0, authorization.ErrNotFound
	})
}

func (s *DashboardService) ResetWidgets(ctx context.Context, u DashboardUser) error {
	return s.changeLayout(ctx, u, "dashboard.reset", func(tx pgx.Tx, p authorization.Principal, l dashboardLayout) (int64, error) {
		if l.scope != DashboardScopeUser {
			return 0, nil
		}
		_, err := tx.Exec(ctx, `DELETE FROM dashboard_layouts WHERE id=$1 AND user_id=$2`, l.id, p.UserID)
		return l.id, err
	})
}

func (s *DashboardService) SaveCompanyDefaultWidgets(ctx context.Context, u DashboardUser) error {
	return s.changeLayout(ctx, u, "dashboard.defaults", func(tx pgx.Tx, p authorization.Principal, l dashboardLayout) (int64, error) {
		if l.scope == DashboardScopeCompanyDefault {
			return 0, nil
		}
		var id int64
		err := tx.QueryRow(ctx, `WITH existing AS (
			SELECT id FROM dashboard_layouts WHERE scope='company_default' AND company_id=$1 AND is_default AND user_id IS NULL ORDER BY id DESC LIMIT 1
		), created AS (
			INSERT INTO dashboard_layouts(company_id,scope,name,is_default)
			SELECT $1,'company_default','Company Dashboard',true WHERE NOT EXISTS(SELECT FROM existing) RETURNING id
		) SELECT id FROM existing UNION ALL SELECT id FROM created`, p.CompanyID).Scan(&id)
		if err != nil {
			return 0, err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM dashboard_widgets WHERE layout_id=$1`, id); err != nil {
			return 0, err
		}
		return id, saveLayoutRows(ctx, tx, id, l.widgets)
	})
}
