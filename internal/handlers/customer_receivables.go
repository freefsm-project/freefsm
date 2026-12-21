package handlers

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/services"
	"github.com/freefsm-project/freefsm/internal/templates"
)

func customerReceivables(ctx context.Context, request authorization.Request, id int64, loc *time.Location) (templates.CustomerReceivables, error) {
	result := templates.CustomerReceivables{Buckets: []templates.ReceivableBucket{{Label: "Current"}, {Label: "1–30"}, {Label: "31–60"}, {Label: "61–90"}, {Label: "91+"}, {Label: "No Due Date"}}}
	rows, err := request.Service.CustomerReceivableSources(ctx, request.Actor, id)
	if err != nil {
		return templates.CustomerReceivables{}, err
	}
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	for _, row := range rows {
		totals, err := services.FinancialTotals(row.Financial, row.LineItems, row.TaxRate)
		if err != nil {
			return templates.CustomerReceivables{}, err
		}
		total := totals.Total.MinorUnits()
		if row.SettledCents < 0 || row.SettledCents > total {
			return templates.CustomerReceivables{}, errors.New("inconsistent Invoice settlement amounts")
		}
		due := total - row.SettledCents
		if due == 0 {
			continue
		}
		// Every bucket is a nonnegative subset of the outstanding total.
		if result.TotalCents > math.MaxInt64-due {
			return templates.CustomerReceivables{}, errors.New("customer receivables exceed monetary range")
		}
		bucket := 5
		if row.DueDate != nil && !row.DueDate.IsZero() {
			// PostgreSQL DATE already represents the company calendar day.
			// Converting midnight UTC to a western timezone would move it back a day.
			year, month, day := row.DueDate.Date()
			date := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
			days := int(today.Sub(date) / (24 * time.Hour))
			switch {
			case days <= 0:
				bucket = 0
			case days <= 30:
				bucket = 1
			case days <= 60:
				bucket = 2
			case days <= 90:
				bucket = 3
			default:
				bucket = 4
			}
		}
		result.Buckets[bucket].Cents += due
		result.Buckets[bucket].Count++
		result.TotalCents += due
		result.Count++
	}
	return result, nil
}
