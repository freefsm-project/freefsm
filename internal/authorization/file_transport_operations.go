package authorization

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type FileTransportCommand struct {
	FileOperation
	TransferID string
	Kind       string
	Intent     any
	Validate   func() error
}

type FileTransportReceipt struct {
	OperationID string    `json:"operation_id"`
	TransferID  string    `json:"transfer_id,omitempty"`
	Code        string    `json:"code"`
	AcceptedAt  time.Time `json:"accepted_at"`
}

func fileTransportCode(err error) string {
	var validation *FileValidationError
	var conflict *JobExecutionConflict
	switch {
	case err == nil:
		return "accepted"
	case errors.Is(err, ErrNotFound):
		return "not_found"
	case errors.Is(err, ErrForbidden):
		return "forbidden"
	case errors.Is(err, ErrConflict):
		return "file_conflict"
	case errors.Is(err, ErrFileOperation):
		return "invalid_file"
	case errors.As(err, &validation):
		return "invalid_file"
	case errors.As(err, &conflict):
		if conflict.Code == "invalid_dependency" || conflict.Code == "failed_dependency" || conflict.Code == "invalid_occurrence" {
			return conflict.Code
		}
		return ""
	default:
		return ""
	}
}

func fileTransportError(code string) error {
	switch code {
	case "accepted":
		return nil
	case "not_found":
		return ErrNotFound
	case "forbidden":
		return ErrForbidden
	case "file_conflict":
		return ErrConflict
	case "invalid_file":
		return &FileValidationError{Message: "Invalid file input"}
	case "invalid_dependency", "failed_dependency", "invalid_occurrence":
		return &JobExecutionConflict{code}
	default:
		return ErrFileOperation
	}
}

func (s *Service) FileTransportReceipt(ctx context.Context, a Actor, id string) (FileTransportReceipt, error) {
	return s.fileTransportReceipt(ctx, a, id, false)
}

func (s *Service) LookupFileTransportReceipt(ctx context.Context, a Actor, id string) (FileTransportReceipt, error) {
	return s.fileTransportReceipt(ctx, a, id, true)
}

func (s *Service) fileTransportReceipt(ctx context.Context, a Actor, id string, readOnly bool) (FileTransportReceipt, error) {
	r := FileTransportReceipt{OperationID: id}
	if _, err := uuid.Parse(id); err != nil {
		return r, ErrNotFound
	}
	err := s.transaction(ctx, a, false, func(tx pgx.Tx, p Principal) error {
		clientKey := operationClientKey(a)
		var err error
		if readOnly {
			clientKey, err = receiptClientKey(ctx, tx, a, id)
			if err != nil {
				return err
			}
		}
		err = tx.QueryRow(ctx, `SELECT transfer_id,code,accepted_at FROM file_transport_receipts WHERE operation_id=$1 AND user_id=$2 AND client_key=$3`, id, a.UserID, clientKey).Scan(&r.TransferID, &r.Code, &r.AcceptedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return r, err
}

// Transport effects and receipts share the same transaction. A transfer ID is
// only an effect identity; every start/chunk carries its own operation UUID.
func fileTransportOperation(ctx context.Context, tx pgx.Tx, a Actor, in FileTransportCommand, apply func(pgx.Tx) error) error {
	if err := admitOperation(ctx, tx, a, in.OperationID, "file.transport."+in.Kind, in.Intent); err != nil {
		return err
	}
	var code string
	err := tx.QueryRow(ctx, `SELECT code FROM file_transport_receipts WHERE operation_id=$1`, in.OperationID).Scan(&code)
	if err == nil {
		return fileTransportError(code)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	err = in.Validate()
	if err == nil {
		err = apply(sp)
	}
	code = fileTransportCode(err)
	if err != nil {
		_ = sp.Rollback(ctx)
		if code == "" {
			return err
		}
	} else if err = sp.Commit(ctx); err != nil {
		return err
	}
	effect := ""
	if code == "accepted" {
		effect = in.TransferID
	}
	_, err = tx.Exec(ctx, `INSERT INTO file_transport_receipts(operation_id,user_id,client_key,transfer_id,code) VALUES($1,$2,$3,$4,$5)`, in.OperationID, a.UserID, a.Channel+":"+a.SessionHash, effect, code)
	return err
}
