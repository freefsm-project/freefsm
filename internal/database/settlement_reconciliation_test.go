package database

import (
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

type syntheticSettlementRows struct {
	pgx.Rows
	digests [][]byte
	err     error
}

func (r *syntheticSettlementRows) Next() bool { return len(r.digests) != 0 }
func (r *syntheticSettlementRows) Err() error { return r.err }
func (r *syntheticSettlementRows) Scan(dest ...any) error {
	*dest[0].(*[]byte) = r.digests[0]
	r.digests = r.digests[1:]
	return nil
}

func TestSettlementFingerprintPreservesMultiplicity(t *testing.T) {
	a := sha256.Sum256([]byte("first"))
	b := sha256.Sum256([]byte("second"))
	fingerprint := func(digests ...[]byte) settlementFingerprint {
		t.Helper()
		got, err := readSettlementFingerprint(&syntheticSettlementRows{digests: digests})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := fingerprint(a[:], b[:])
	if want != fingerprint(a[:], b[:]) {
		t.Fatal("identical stream changed fingerprint")
	}
	for _, other := range []settlementFingerprint{
		fingerprint(), fingerprint(a[:]), fingerprint(a[:], a[:]), fingerprint(a[:], b[:], b[:]),
	} {
		if want == other {
			t.Fatal("missing, substituted or additional fact went undetected")
		}
	}
}

func TestSettlementFingerprintRejectsIncompleteStream(t *testing.T) {
	digest := sha256.Sum256(nil)
	for _, rows := range []*syntheticSettlementRows{
		{digests: [][]byte{nil}},
		{digests: [][]byte{digest[:31]}},
		{digests: [][]byte{digest[:]}, err: errors.New("incomplete result")},
	} {
		if _, err := readSettlementFingerprint(rows); err == nil {
			t.Fatal("accepted incomplete settlement evidence")
		}
	}
}
