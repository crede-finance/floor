package venue

import (
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"

	"github.com/crede-finance/floor/keeper/internal/store"
)

// CSV, pricing and new executions must agree on one instant for each equity expiry.
func TestSimulatedEquitySchedule(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		at   string
		want bool
	}{
		{"2026-10-30T20:00:00Z", true},
		{"2026-11-13T20:00:00Z", true}, // Listed before the rule change.
		{"2026-11-13T21:00:00Z", false},
		{"2026-11-20T20:00:00Z", false},
		{"2026-11-20T21:00:00Z", true},
		{"2026-12-17T16:00:00-05:00", true},
		{"2026-12-25T20:00:00Z", true},
		{"2026-12-25T21:00:00Z", false},
		{"2027-03-12T21:00:00Z", true},
		{"2027-03-15T20:00:00Z", true},
		{"2027-03-15T21:00:00Z", false},
	} {
		t.Run(tc.at, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			at, err := time.Parse(time.RFC3339, tc.at)
			if err != nil {
				t.Fatal(err)
			}
			spec := PutSpec{"NVDA", big.NewInt(90), at, big.NewInt(10)}
			dir := t.TempDir()
			path := filepath.Join(dir, "quotes.csv")
			if err := os.WriteFile(path, []byte("underlying,strike,expiry,quantity,premium\nNVDA,90,"+tc.at+",10,7\n"), 0600); err != nil {
				t.Fatal(err)
			}
			book, csvErr := LoadQuotes([]string{path})
			v := SimulatedVenue{Store: store.New(filepath.Join(dir, "floor.bolt")), Relay: common.Address{1},
				Quotes: book, Now: func() time.Time { return at.Add(-time.Hour) }, QuoteTTL: time.Minute}
			q, quoteErr := v.Quote(ctx, spec)
			if !tc.want {
				// An otherwise valid saved quote must not bypass the execution check.
				q = Quote{Premium: big.NewInt(7), ValidUntil: at, SettlementRelay: v.Relay}
			}
			fill, buyErr := v.Buy(ctx, PurchaseID{1}, spec, q, at)
			for op, err := range map[string]error{"CSV": csvErr, "Quote": quoteErr, "Buy": buyErr} {
				if tc.want && err != nil || !tc.want && !errors.Is(err, ErrExpiryNotListed) {
					t.Errorf("%s: %v, want listed=%t", op, err, tc.want)
				}
			}
			if tc.want && buyErr == nil && (!fill.Expiry.Equal(at) || fill.Premium.Cmp(big.NewInt(7)) != 0) {
				t.Fatalf("changed expiry or ignored CSV premium: %+v", fill)
			}
		})
	}
}

func TestLegacySimulatedFillRetainsItsExpiry(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "floor.bolt")
	expiry := time.Date(2026, 11, 20, 20, 0, 0, 0, time.UTC)
	id, relay := PurchaseID{1}, common.Address{1}
	ref := id.SimulatedSettlementRef()
	old := simulatedExecution{Relay: relay, Fill: Fill{Venue: SimulatedVenueTag, Ref: ref, ExecutionID: ref,
		Underlying: "NVDA", OptionType: OptionTypePut, Strike: big.NewInt(90), Quantity: big.NewInt(1), Expiry: expiry,
		Premium: big.NewInt(7), FilledAt: expiry.Add(-time.Hour)}}
	v := SimulatedVenue{Store: store.New(path)}
	if err := v.Store.Update(ctx, func(tx store.Tx) error { return tx.Put(v.bucket(), ref, old) }); err != nil {
		t.Fatal(err)
	}
	restarted := SimulatedVenue{Store: store.New(path), Marks: relayHistory{observations: map[common.Address][]Observation{
		relay: {{Price: big.NewInt(70), Timestamp: expiry, IncludedAt: expiry}},
	}}}
	if fill, err := restarted.LookupPurchase(ctx, id); err != nil || !fill.Expiry.Equal(expiry) {
		t.Fatalf("recover legacy fill: %+v, %v", fill, err)
	}
	spec := PutSpec{"NVDA", old.Fill.Strike, expiry, old.Fill.Quantity}
	for _, q := range []Quote{{Premium: big.NewInt(8), ValidUntil: expiry, SettlementRelay: common.Address{2}}, {}} {
		fill, err := restarted.Buy(ctx, id, spec, q, expiry)
		if err != nil || fill.Ref != ref || fill.ExecutionID != ref || fill.SettlementRelay != relay ||
			!fill.Expiry.Equal(expiry) || !fill.FilledAt.Equal(old.Fill.FilledAt) || fill.Premium.Cmp(old.Fill.Premium) != 0 {
			t.Fatalf("retry must return the original execution: %+v, %v", fill, err)
		}
	}
	if s, err := restarted.Settlement(ctx, ref); err != nil || !s.SettledAt.Equal(expiry) || s.Price.Int64() != 70 {
		t.Fatalf("settle legacy fill at original instant: %+v, %v", s, err)
	}
}
