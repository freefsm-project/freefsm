package middleware

import (
	"context"
	"net/http"
	"time"

	"github.com/freefsm-project/freefsm/internal/ent"
	"github.com/freefsm-project/freefsm/internal/services"
)

type companyKeyType string

const companyKey companyKeyType = "company"
const companyReadErrorKey companyKeyType = "companyReadError"

func Company(svc *services.CompanySettingsService) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cs, err := svc.Get(r.Context())
			ctx := context.WithValue(r.Context(), companyKey, cs)
			if err != nil && !ent.IsNotFound(err) {
				ctx = context.WithValue(ctx, companyReadErrorKey, err)
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func CompanyFromContext(ctx context.Context) *ent.CompanySettings {
	cs, _ := ctx.Value(companyKey).(*ent.CompanySettings)
	return cs
}

func CompanyLocation(ctx context.Context) *time.Location {
	loc, err := CheckedCompanyLocation(ctx)
	if err != nil {
		return time.UTC
	}
	return loc
}

// CheckedCompanyLocation distinguishes an unconfigured installation (UTC)
// from a failed settings read or an invalid configured timezone.
func CheckedCompanyLocation(ctx context.Context) (*time.Location, error) {
	if err, ok := ctx.Value(companyReadErrorKey).(error); ok {
		return nil, err
	}
	cs := CompanyFromContext(ctx)
	if cs != nil && cs.Timezone != "" {
		return time.LoadLocation(cs.Timezone)
	}
	return time.UTC, nil
}
