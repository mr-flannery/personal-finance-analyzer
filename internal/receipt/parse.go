// Package receipt maps raw LLM extraction output into domain records.
package receipt

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"pfa/internal/llm"
	"pfa/internal/money"
	"pfa/internal/store"
)

// FromExtraction converts a raw LLM extraction into a store.Receipt plus a
// store.Extraction trace. imagePath and submittedBy are attached to the receipt.
func FromExtraction(res *llm.Result, imagePath, submittedBy string) (*store.Receipt, *store.Extraction) {
	rr := res.Receipt

	r := &store.Receipt{
		Store:       strings.TrimSpace(rr.Store),
		SubmittedBy: submittedBy,
		ImagePath:   imagePath,
		Status:      "extracted",
		ReceiptNo:   strings.TrimSpace(rr.ReceiptNo),
		TraceNo:     strings.TrimSpace(rr.TraceNo),
	}
	if d, ok := parseGermanDate(rr.Date); ok {
		r.PurchasedAt = &d
	}
	if c, err := money.ParseCents(rr.Total); err == nil {
		r.TotalCents = c
	}

	for _, ri := range rr.Items {
		it := store.Item{
			Name:     strings.TrimSpace(ri.Name),
			Quantity: parseQty(ri.Quantity),
			TaxClass: strings.TrimSpace(ri.TaxClass),
		}
		if c, err := money.ParseCents(ri.UnitPrice); err == nil {
			it.UnitPriceCents = c
		}
		if c, err := money.ParseCents(ri.LineTotal); err == nil {
			it.LineTotalCents = c
		}
		// If the model gave a unit price but no/zero line total, derive it.
		if it.LineTotalCents == 0 && it.UnitPriceCents != 0 {
			it.LineTotalCents = int64(float64(it.UnitPriceCents)*it.Quantity + 0.5)
		}
		r.Items = append(r.Items, it)
	}

	ex := &store.Extraction{
		Model:            res.Model,
		RawResponse:      res.RawResponse,
		PromptTokens:     res.PromptTokens,
		CompletionTokens: res.CompletionTokens,
		CostUSD:          res.CostUSD,
	}
	return r, ex
}

// ComputeImageSHA returns the hex-encoded SHA-256 of the image file at path.
func ComputeImageSHA(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ComputeDedupKey builds a stable fingerprint for a receipt. When the printed
// receipt number is present it is combined with store, purchase date, and total
// (the receipt-no alone is not globally unique — REWE resets it per store/day).
// Otherwise it falls back to the image content hash. Returns "" if neither is
// available (caller then relies on the image-SHA short-circuit only).
func ComputeDedupKey(r *store.Receipt) string {
	if no := strings.TrimSpace(r.ReceiptNo); no != "" {
		date := ""
		if r.PurchasedAt != nil {
			date = r.PurchasedAt.Format("2006-01-02")
		}
		return fmt.Sprintf("no|%s|%s|%s|%d",
			strings.ToLower(strings.TrimSpace(r.Store)), date, strings.ToLower(no), r.TotalCents)
	}
	if r.ImageSHA256 != "" {
		return "sha256|" + r.ImageSHA256
	}
	return ""
}

// ItemsSumCents returns the sum of all item line totals.
func ItemsSumCents(r *store.Receipt) int64 {
	var sum int64
	for _, it := range r.Items {
		sum += it.LineTotalCents
	}
	return sum
}

// Reconciles reports whether the item line-total sum matches the receipt total
// within the given cent tolerance (REWE receipts occasionally round).
func Reconciles(r *store.Receipt, toleranceCents int64) bool {
	diff := ItemsSumCents(r) - r.TotalCents
	if diff < 0 {
		diff = -diff
	}
	return diff <= toleranceCents
}

func parseQty(s string) float64 {
	s = strings.TrimSpace(s)
	s = strings.Replace(s, ",", ".", 1)
	// Strip unit suffixes like "Stk", "x", "kg".
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return 1
	}
	f, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || f == 0 {
		return 1
	}
	return f
}

// parseGermanDate parses common German receipt date formats.
func parseGermanDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	// Some receipts print dates with spaces around separators ("16. 05. 2026").
	s = strings.ReplaceAll(s, " ", "")
	layouts := []string{"02.01.2006", "2.1.2006", "02.01.06", "2006-01-02", "02/01/2006"}
	for _, l := range layouts {
		if t, err := time.Parse(l, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// FormatQty renders a quantity without a trailing ".0" when it's whole.
func FormatQty(q float64) string {
	if q == float64(int64(q)) {
		return strconv.FormatInt(int64(q), 10)
	}
	return fmt.Sprintf("%g", q)
}
