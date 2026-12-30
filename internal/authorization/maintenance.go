package authorization

import "context"

type maintenanceCredential struct {
	id, revision int64
	identity     string
}

type maintenanceKey struct{}

// AuthenticateMaintenance brackets product authentication with checks of
// the non-reused user identity and monotonic credential revision. No browser
// session is issued, and no secret is carried into the command context.
func (s *Service) AuthenticateMaintenance(ctx context.Context, users interface {
	Authenticate(context.Context, string, string) error
}, email, password string) (context.Context, Actor, error) {
	if email == "" || password == "" {
		return ctx, Actor{}, ErrForbidden
	}
	var proof maintenanceCredential
	err := s.Pool.QueryRow(ctx, `SELECT id,credential_revision,audit_identity::text FROM users
		WHERE email=$1 AND is_active AND NOT force_password_change`, email).Scan(&proof.id, &proof.revision, &proof.identity)
	if err != nil || users.Authenticate(ctx, email, password) != nil {
		return ctx, Actor{}, ErrForbidden
	}
	return context.WithValue(ctx, maintenanceKey{}, proof), Actor{UserID: proof.id, Channel: "maintenance"}, nil
}

func checkMaintenanceCredential(ctx context.Context, q queryer, a Actor) error {
	proof, ok := ctx.Value(maintenanceKey{}).(maintenanceCredential)
	if !ok || proof.id != a.UserID {
		return ErrForbidden
	}
	var current bool
	if err := q.QueryRow(ctx, `SELECT credential_revision=$2 AND audit_identity::text=$3 FROM users WHERE id=$1`, a.UserID, proof.revision, proof.identity).Scan(&current); err != nil || !current {
		return ErrForbidden
	}
	return nil
}
