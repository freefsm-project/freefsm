// Built only in the v0.7.0 source tree by TestHistoricalPaymentAndDeliveryMigrationModes.
package main

import (
	"context"
	"log"
	"os"

	"github.com/freefsm-project/freefsm/internal/database"
	"github.com/freefsm-project/freefsm/internal/delivery"
	"github.com/freefsm-project/freefsm/internal/settlement"
	"github.com/google/uuid"
)

func main() {
	ctx := context.Background()
	db, err := database.Connect(ctx, os.Getenv("FREEFSM_FIXTURE_DSN"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx, database.MigrationFS()); err != nil {
		log.Fatal(err)
	}
	_, err = db.Pool.Exec(ctx, `UPDATE company_settings SET timezone='UTC',next_invoice_number=73003;
		INSERT INTO users(company_id,email,password_hash,name,role)
			SELECT id,'operator@example.test','x','Operator','admin' FROM companies;
		INSERT INTO customers(company_id,display_name) SELECT id,'Customer' FROM companies;
		INSERT INTO invoices(company_id,customer_id,status_id,invoice_number,title,invoice_date,due_date,line_items,tax_rate)
			SELECT c.company_id,c.id,s.id,73002,'Service','2020-01-01','2020-01-31',
				'[{"title":"Work","unit_price":100,"quantity":1}]','0'
			FROM customers c JOIN statuses s USING(company_id)
			WHERE s.category_key='invoice:invoiced' AND s.is_category_default`)
	if err != nil {
		log.Fatal(err)
	}
	var company, actor, invoice int64
	if err := db.Pool.QueryRow(ctx, `SELECT i.company_id,u.id,i.id FROM invoices i JOIN users u USING(company_id)`).Scan(&company, &actor, &invoice); err != nil {
		log.Fatal(err)
	}
	payment, err := settlement.New(db.Pool).RecordPayment(ctx, settlement.Actor{ID: actor, CompanyID: company, Role: "admin"}, settlement.RecordPaymentRequest{
		Operation: settlement.Operation{Key: uuid.NewString()}, InvoiceID: invoice,
		AmountCents: 2500, Method: settlement.Cash, ReceivedDate: "2020-01-02", Reference: "Deposit",
	})
	if err != nil || payment.State != settlement.PartiallyPaid || payment.AppliedCents != 2500 {
		log.Fatalf("record partial payment: %+v, %v", payment, err)
	}
	// No transport or worker is started. The legacy snapshot has no sender.
	_, err = delivery.New(db.Pool, "").Queue(ctx, delivery.Actor{ID: actor, CompanyID: company, Role: "admin"}, delivery.QueueRequest{
		Key: uuid.New(), Document: delivery.DocumentRef{Type: "invoice", ID: invoice},
		Snapshot: delivery.Snapshot{
			To: []string{"customer@example.test"}, Subject: "Invoice 73002", TextBody: "Balance: $75.00",
			PDF: []byte("%PDF-1.4\n% synthetic invoice 73002\n%%EOF"), PDFFilename: "73002.pdf",
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
