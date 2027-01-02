package settlement

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// NewHistoricalFixture is for cross-package Go tests that seed and inspect
// installed history (including non-UUID keys and pre-admission receipts).
// Keep these operations off Service and reject any bound request, even in tests.
func NewHistoricalFixture(db *pgxpool.Pool) *historicalFixture {
	if !testing.Testing() {
		panic("settlement fixtures require a Go test binary")
	}
	return &historicalFixture{New(db)}
}

// Do not embed Service: a fixture must not satisfy the handler interface.
type historicalFixture struct{ service *Service }

func checkFixture(ctx context.Context, a Actor) error {
	if _, bound := authorization.FromContext(ctx); bound || a.ID <= 0 || a.CompanyID <= 0 {
		return ErrForbidden
	}
	return nil
}

func (s *historicalFixture) InvoiceSettlement(ctx context.Context, actor Actor, invoiceID int64) (InvoiceSettlement, error) {
	if err := checkFixture(ctx, actor); err != nil {
		return InvoiceSettlement{}, err
	}
	return s.service.invoiceSettlement(ctx, actor, invoiceID)
}

func (s *historicalFixture) CustomerSettlement(ctx context.Context, actor Actor, customerID int64) (CustomerSettlement, error) {
	if err := checkFixture(ctx, actor); err != nil {
		return CustomerSettlement{}, err
	}
	return s.service.customerSettlement(ctx, actor, customerID)
}

func (s *historicalFixture) RecordPayment(ctx context.Context, actor Actor, req RecordPaymentRequest) (Result, error) {
	if err := checkFixture(ctx, actor); err != nil {
		return Result{}, err
	}
	if req.AmountCents <= 0 || !validMethod(req.Method) {
		return Result{}, ErrInvalidAmount
	}
	return s.transact(ctx, actor, "record_payment", req.Operation, req, func(tx pgx.Tx, today time.Time) (Result, error) {
		return writePayment(ctx, tx, actor, req, today, false)
	})
}

func (s *historicalFixture) transact(ctx context.Context, a Actor, operation string, op Operation, request any, fn func(pgx.Tx, time.Time) (Result, error)) (Result, error) {
	if strings.TrimSpace(op.Key) == "" {
		return Result{}, errors.New("idempotency key is required")
	}
	canonical, err := semanticJSON(request)
	if err != nil {
		return Result{}, err
	}
	sum := sha256.Sum256(canonical)
	fingerprint := hex.EncodeToString(sum[:])
	tx, err := s.service.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback(ctx)
	// Commercial and Job-anchor writers share this fence before taking any
	// Customer/Invoice row locks; settlement cannot invert their lock order.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(190019)`); err != nil {
		return Result{}, err
	}
	// Serialize contenders before checking/inserting the key. Unlike a bare unique
	// constraint, the loser can replay the committed result instead of surfacing 23505.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, fmt.Sprintf("%d:%s:%s", a.CompanyID, operation, op.Key)); err != nil {
		return Result{}, err
	}
	var existing string
	var resultID *uuid.UUID
	var resultJSON []byte
	err = tx.QueryRow(ctx, `SELECT request_fingerprint,result_id,result_json FROM settlement_idempotency WHERE company_id=$1 AND operation=$2 AND idempotency_key=$3 FOR UPDATE`, a.CompanyID, operation, op.Key).Scan(&existing, &resultID, &resultJSON)
	if err == nil {
		if existing != fingerprint {
			return Result{}, ErrIdempotencyConflict
		}
		if resultID == nil {
			return Result{}, errors.New("idempotent operation incomplete")
		}
		var replay Result
		if err := json.Unmarshal(resultJSON, &replay); err != nil {
			return Result{}, err
		}
		return replay, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Result{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO settlement_idempotency(company_id,operation,idempotency_key,request_fingerprint) VALUES($1,$2,$3,$4)`, a.CompanyID, operation, op.Key, fingerprint); err != nil {
		return Result{}, err
	}
	var zone string
	if err = tx.QueryRow(ctx, `SELECT timezone FROM company_settings WHERE company_id=$1`, a.CompanyID).Scan(&zone); err != nil {
		return Result{}, err
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return Result{}, fmt.Errorf("invalid company timezone: %w", err)
	}
	result, err := fn(tx, s.service.now().In(loc))
	if err != nil {
		return Result{}, err
	}
	resultJSON, err = json.Marshal(result)
	if err != nil {
		return Result{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE settlement_idempotency SET result_id=$1,result_json=$2 WHERE company_id=$3 AND operation=$4 AND idempotency_key=$5`, result.ID, resultJSON, a.CompanyID, operation, op.Key); err != nil {
		return Result{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Result{}, err
	}
	return result, nil
}

func (s *historicalFixture) ApplyCredit(ctx context.Context, actor Actor, req ApplyCreditRequest) (Result, error) {
	if err := checkFixture(ctx, actor); err != nil {
		return Result{}, err
	}
	if req.RequestedCents <= 0 {
		return Result{}, ErrInvalidAmount
	}
	return s.transact(ctx, actor, "apply_credit", req.Operation, req, func(tx pgx.Tx, today time.Time) (Result, error) {
		return writeCreditApplication(ctx, tx, actor, req, today)
	})
}

func (s *historicalFixture) RefundCredit(ctx context.Context, actor Actor, req RefundCreditRequest) (Result, error) {
	if err := checkFixture(ctx, actor); err != nil {
		return Result{}, err
	}
	if req.AmountCents <= 0 || !validMethod(req.Method) || strings.TrimSpace(req.Reason) == "" {
		return Result{}, ErrInvalidAmount
	}
	return s.transact(ctx, actor, "refund_credit", req.Operation, req, func(tx pgx.Tx, today time.Time) (Result, error) {
		return writeRefund(ctx, tx, actor, req, today)
	})
}

func (s *historicalFixture) ReverseCreditApplication(ctx context.Context, a Actor, r ReverseRequest) (Result, error) {
	return s.reverse(ctx, a, "credit_application", r, false)
}
func (s *historicalFixture) reverse(ctx context.Context, actor Actor, kind string, req ReverseRequest, checkDeps bool) (Result, error) {
	if err := checkFixture(ctx, actor); err != nil {
		return Result{}, err
	}
	if strings.TrimSpace(req.Reason) == "" {
		return Result{}, errors.New("reversal reason is required")
	}
	return s.transact(ctx, actor, "reverse_"+kind, req.Operation, req, func(tx pgx.Tx, today time.Time) (Result, error) {
		return reverseSettlement(ctx, tx, actor, kind, req, today, checkDeps)
	})
}

func (s *historicalFixture) ReversePayment(ctx context.Context, a Actor, r ReverseRequest) (Result, error) {
	return s.reverse(ctx, a, "payment", r, true)
}

func (s *historicalFixture) ReverseRefund(ctx context.Context, a Actor, r ReverseRequest) (Result, error) {
	return s.reverse(ctx, a, "credit_refund", r, false)
}
