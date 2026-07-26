package store

import (
	"context"
	"os"
	"testing"
	"time"

	"pfa/internal/db"
)

// testStore connects to the local dev/test postgres, or skips if unavailable.
func testStore(t *testing.T) *Store {
	t.Helper()
	url := os.Getenv("PFA_TEST_DATABASE_URL")
	if url == "" {
		url = "postgres://pfa:pfa@localhost:5433/pfa?sslmode=disable"
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, url)
	if err != nil {
		t.Skipf("no test database available: %v", err)
	}
	t.Cleanup(pool.Close)
	return New(pool)
}

func date(s string) *time.Time {
	t, _ := time.Parse("2006-01-02", s)
	return &t
}

// TestReportsRoundTrip inserts two receipts across two months, tags a "cheese"
// item in each, and verifies both report queries sum correctly.
func TestReportsRoundTrip(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	// Unique tag/name suffix so repeated runs don't collide on assertions.
	suffix := time.Now().Format("150405.000")
	cheeseTag := "cheese-" + suffix
	itemName := "GOUDA-" + suffix

	r1 := &Receipt{Store: "REWE", PurchasedAt: date("2026-05-10"), TotalCents: 1000, SubmittedBy: "Dennis",
		Items: []Item{{Name: itemName, Quantity: 1, UnitPriceCents: 300, LineTotalCents: 300}}}
	r2 := &Receipt{Store: "REWE", PurchasedAt: date("2026-06-12"), TotalCents: 1000, SubmittedBy: "Dennis",
		Items: []Item{{Name: itemName, Quantity: 2, UnitPriceCents: 250, LineTotalCents: 500}}}

	id1, err := s.CreateReceipt(ctx, r1, nil)
	if err != nil {
		t.Fatalf("create r1: %v", err)
	}
	id2, err := s.CreateReceipt(ctx, r2, nil)
	if err != nil {
		t.Fatalf("create r2: %v", err)
	}

	// Fetch items to get their IDs, then tag both as cheese.
	for _, id := range []int64{id1, id2} {
		rc, err := s.GetReceipt(ctx, id)
		if err != nil {
			t.Fatalf("get %d: %v", id, err)
		}
		if len(rc.Items) != 1 {
			t.Fatalf("receipt %d expected 1 item, got %d", id, len(rc.Items))
		}
		if err := s.AddTagToItem(ctx, rc.Items[0].ID, cheeseTag); err != nil {
			t.Fatalf("tag item: %v", err)
		}
	}

	// By-item report: two months, 300 + 500 = 800 cents, qty 3.
	byItem, err := s.SpendByItemName(ctx, itemName)
	if err != nil {
		t.Fatalf("SpendByItemName: %v", err)
	}
	if len(byItem) != 2 {
		t.Fatalf("by-item months = %d, want 2: %+v", len(byItem), byItem)
	}
	var itemTotal int64
	var itemQty float64
	for _, m := range byItem {
		itemTotal += m.TotalCents
		itemQty += m.Qty
	}
	if itemTotal != 800 {
		t.Errorf("by-item total = %d, want 800", itemTotal)
	}
	if itemQty != 3 {
		t.Errorf("by-item qty = %v, want 3", itemQty)
	}

	// By-tag report: same 800 cents summed across months.
	byTag, err := s.SpendByTag(ctx, cheeseTag)
	if err != nil {
		t.Fatalf("SpendByTag: %v", err)
	}
	var tagTotal int64
	for _, m := range byTag {
		tagTotal += m.TotalCents
	}
	if tagTotal != 800 {
		t.Errorf("by-tag total = %d, want 800", tagTotal)
	}

	// Tag round-trip: item should report its tag, and removal should clear it.
	rc, _ := s.GetReceipt(ctx, id1)
	if len(rc.Items[0].Tags) != 1 || rc.Items[0].Tags[0] != cheeseTag {
		t.Errorf("expected tag %q on item, got %v", cheeseTag, rc.Items[0].Tags)
	}
	if err := s.RemoveTagFromItem(ctx, rc.Items[0].ID, cheeseTag); err != nil {
		t.Fatalf("remove tag: %v", err)
	}
	rc, _ = s.GetReceipt(ctx, id1)
	if len(rc.Items[0].Tags) != 0 {
		t.Errorf("expected no tags after removal, got %v", rc.Items[0].Tags)
	}
}

// TestDedupLookups verifies FindByDedupKey and FindByImageSHA locate an existing
// receipt by its fingerprint and return 0 for unknown/empty keys.
func TestDedupLookups(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	suffix := time.Now().Format("150405.000")
	key := "no|rewe|2026-05-28|" + suffix + "|2082"
	sha := "sha-" + suffix

	r := &Receipt{
		Store: "REWE", PurchasedAt: date("2026-05-28"), TotalCents: 2082, SubmittedBy: "Dennis",
		ReceiptNo: "6699", ImageSHA256: sha, DedupKey: key,
		Items: []Item{{Name: "EIER", Quantity: 1, UnitPriceCents: 209, LineTotalCents: 209}},
	}
	id, err := s.CreateReceipt(ctx, r, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if got, err := s.FindByDedupKey(ctx, key); err != nil || got != id {
		t.Errorf("FindByDedupKey = %d, %v; want %d", got, err, id)
	}
	if got, err := s.FindByImageSHA(ctx, sha); err != nil || got != id {
		t.Errorf("FindByImageSHA = %d, %v; want %d", got, err, id)
	}
	if got, _ := s.FindByDedupKey(ctx, "no-such-key-"+suffix); got != 0 {
		t.Errorf("unknown key should return 0, got %d", got)
	}
	if got, _ := s.FindByDedupKey(ctx, ""); got != 0 {
		t.Errorf("empty key should return 0, got %d", got)
	}
	if got, _ := s.FindByImageSHA(ctx, ""); got != 0 {
		t.Errorf("empty sha should return 0, got %d", got)
	}
}

