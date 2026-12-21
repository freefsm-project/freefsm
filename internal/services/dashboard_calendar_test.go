package services

import (
	"testing"
	"time"
)

func TestDashboardSkippedMidnight(t *testing.T) {
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	// The clock moves from Sep 5 23:59:59 to Sep 6 01:00:00.
	for _, tc := range []struct{ instant, start, end string }{
		{"2026-09-06T03:59:59Z", "2026-09-05T04:00:00Z", "2026-09-06T04:00:00Z"},
		{"2026-09-06T04:00:00Z", "2026-09-06T04:00:00Z", "2026-09-07T03:00:00Z"},
		{"2026-09-07T02:59:59Z", "2026-09-06T04:00:00Z", "2026-09-07T03:00:00Z"},
		{"2026-09-07T03:00:00Z", "2026-09-07T03:00:00Z", "2026-09-08T03:00:00Z"},
	} {
		instant, err := time.Parse(time.RFC3339, tc.instant)
		if err != nil {
			t.Fatal(err)
		}
		period := dashboardPaymentPeriod(instant.In(loc))
		if period.todayStart.UTC().Format(time.RFC3339) != tc.start || period.tomorrowStart.UTC().Format(time.RFC3339) != tc.end {
			t.Errorf("%s: got [%s, %s), want [%s, %s)", tc.instant, period.todayStart, period.tomorrowStart, tc.start, tc.end)
		}
	}
}

func TestDashboardSkippedMonthStart(t *testing.T) {
	loc, err := time.LoadLocation("America/Asuncion")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2023, 10, 15, 12, 0, 0, 0, loc)
	period := dashboardPaymentPeriod(now)
	if period.monthStart.UTC().Format(time.RFC3339) != "2023-10-01T04:00:00Z" ||
		period.nextMonthStart.UTC().Format(time.RFC3339) != "2023-11-01T03:00:00Z" {
		t.Errorf("October cash range [%s, %s)", period.monthStart, period.nextMonthStart)
	}
	starts := dashboardMonthStarts(now)
	if starts[10].Format(time.DateTime) != "2023-09-01 00:00:00" || starts[11].Format(time.DateTime) != "2023-10-01 01:00:00" {
		t.Errorf("September and October chart boundaries: %v", starts[10:])
	}
}
