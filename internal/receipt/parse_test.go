package receipt

import (
	"encoding/json"
	"testing"
	"time"

	"pfa/internal/llm"
	"pfa/internal/store"
)

// fixture5217 is the actual google/gemini-2.5-flash extraction of img/IMG_5217.jpg,
// captured during development. Used as a golden parse test.
const fixture5217 = `{
  "store": "REWE Markt GmbH",
  "date": "26.05.2026",
  "total": "20,82",
  "items": [
    {"name":"EIER BODENHALTUN","quantity":"1","unit_price":"2,09","line_total":"2,09","tax_class":"B"},
    {"name":"JOGH. GRIE. ART","quantity":"1","unit_price":"2,15","line_total":"2,15","tax_class":"B"},
    {"name":"EISMEERGARNELEN","quantity":"1","unit_price":"3,29","line_total":"3,29","tax_class":"B"},
    {"name":"TORTELLINI KAESE","quantity":"2","unit_price":"2,79","line_total":"5,58","tax_class":"B"},
    {"name":"KUVERTUERE VM","quantity":"1","unit_price":"1,99","line_total":"1,99","tax_class":"B"},
    {"name":"KUVERTUERE ZB","quantity":"1","unit_price":"1,99","line_total":"1,99","tax_class":"B"},
    {"name":"THUNFISCHFI. WAS","quantity":"1","unit_price":"2,58","line_total":"2,58","tax_class":"B"},
    {"name":"SCHAELTOMATEN","quantity":"2","unit_price":"1,29","line_total":"1,15","tax_class":"B"}
  ]
}`

func TestFromExtractionGolden(t *testing.T) {
	var rr llm.RawReceipt
	if err := json.Unmarshal([]byte(fixture5217), &rr); err != nil {
		t.Fatalf("fixture unmarshal: %v", err)
	}
	res := &llm.Result{Receipt: rr, Model: "google/gemini-2.5-flash"}

	r, ex := FromExtraction(res, "img/IMG_5217.jpg", "Dennis")

	if r.Store != "REWE Markt GmbH" {
		t.Errorf("store = %q", r.Store)
	}
	if r.PurchasedAt == nil {
		t.Fatal("purchased_at not parsed")
	}
	if got := r.PurchasedAt.Format("2006-01-02"); got != "2026-05-26" {
		t.Errorf("date = %q", got)
	}
	if r.TotalCents != 2082 {
		t.Errorf("total = %d, want 2082", r.TotalCents)
	}
	if len(r.Items) != 8 {
		t.Fatalf("items = %d, want 8", len(r.Items))
	}
	if r.SubmittedBy != "Dennis" {
		t.Errorf("submitted_by = %q", r.SubmittedBy)
	}

	// Multi-quantity line: 2 x 2,79 = 5,58
	tortellini := r.Items[3]
	if tortellini.Quantity != 2 || tortellini.UnitPriceCents != 279 || tortellini.LineTotalCents != 558 {
		t.Errorf("tortellini = %+v", tortellini)
	}

	// Line-total sum reconciles exactly to the printed total here.
	if !Reconciles(r, 0) {
		t.Errorf("expected exact reconcile, sum=%d total=%d", ItemsSumCents(r), r.TotalCents)
	}

	if ex.Model != "google/gemini-2.5-flash" {
		t.Errorf("extraction model = %q", ex.Model)
	}
}

func TestParseGermanDate(t *testing.T) {
	cases := map[string]string{
		"26.05.2026":   "2026-05-26",
		"16. 05. 2026": "2026-05-16",
		"2.1.2026":     "2026-01-02",
		"2026-05-26":   "2026-05-26",
	}
	for in, want := range cases {
		got, ok := parseGermanDate(in)
		if !ok {
			t.Errorf("parseGermanDate(%q) failed", in)
			continue
		}
		if g := got.Format("2006-01-02"); g != want {
			t.Errorf("parseGermanDate(%q) = %q, want %q", in, g, want)
		}
	}
	if _, ok := parseGermanDate("garbage"); ok {
		t.Error("expected garbage date to fail")
	}
}

func TestParseQty(t *testing.T) {
	cases := map[string]float64{"1": 1, "2": 2, "": 1, "0": 1, "2 Stk": 2, "1,5": 1.5, "0,750 kg": 0.75}
	for in, want := range cases {
		if got := parseQty(in); got != want {
			t.Errorf("parseQty(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestComputeDedupKey(t *testing.T) {
	base := &store.Receipt{
		Store:       "REWE Markt GmbH",
		PurchasedAt: date("2026-05-28"),
		TotalCents:  2082,
		ReceiptNo:   "6699",
	}
	k := ComputeDedupKey(base)
	if k == "" {
		t.Fatal("expected non-empty dedup key when receipt_no present")
	}

	// Stable: recomputing the same receipt yields the same key.
	if ComputeDedupKey(base) != k {
		t.Error("dedup key not stable across calls")
	}

	// Case/whitespace of store and receipt_no must not change the key.
	variant := *base
	variant.Store = "  rewe markt gmbh "
	variant.ReceiptNo = " 6699 "
	if ComputeDedupKey(&variant) != k {
		t.Error("dedup key should be insensitive to store/receipt_no case & whitespace")
	}

	// Changing any component changes the key.
	for name, mutate := range map[string]func(*store.Receipt){
		"receipt_no": func(r *store.Receipt) { r.ReceiptNo = "6700" },
		"total":      func(r *store.Receipt) { r.TotalCents = 2083 },
		"date":       func(r *store.Receipt) { r.PurchasedAt = date("2026-05-29") },
	} {
		v := *base
		mutate(&v)
		if ComputeDedupKey(&v) == k {
			t.Errorf("dedup key unchanged after mutating %s", name)
		}
	}

	// No receipt_no → falls back to image SHA.
	noNo := &store.Receipt{Store: "REWE", ImageSHA256: "abc123"}
	if got := ComputeDedupKey(noNo); got != "sha256|abc123" {
		t.Errorf("sha fallback key = %q, want sha256|abc123", got)
	}

	// Nothing to key on → empty.
	if got := ComputeDedupKey(&store.Receipt{Store: "REWE"}); got != "" {
		t.Errorf("expected empty key with no receipt_no/sha, got %q", got)
	}
}

func date(s string) *time.Time {
	t, _ := time.Parse("2006-01-02", s)
	return &t
}
