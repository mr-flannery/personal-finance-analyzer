// Package money handles EUR amounts as integer cents and German-locale formatting.
package money

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ParseCents parses a German-formatted EUR amount (e.g. "1.234,56", "45,53",
// "0,79", "3.99", or "5") into integer cents. It tolerates a trailing currency
// symbol/letter and surrounding whitespace.
func ParseCents(s string) (int64, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, "€")
	s = strings.TrimSpace(s)
	// Drop any trailing tax-class marker or letters (e.g. "4,78 B").
	s = strings.TrimSpace(strings.TrimRight(s, "AaBb "))
	if s == "" {
		return 0, errors.New("empty amount")
	}

	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")

	hasComma := strings.Contains(s, ",")
	hasDot := strings.Contains(s, ".")

	switch {
	case hasComma:
		// German: '.' is thousands sep, ',' is decimal.
		s = strings.ReplaceAll(s, ".", "")
		s = strings.Replace(s, ",", ".", 1)
	case hasDot:
		// Ambiguous dot: treat as decimal point only if it looks like one
		// (<=2 fractional digits). Otherwise it's a thousands separator.
		if i := strings.LastIndex(s, "."); len(s)-i-1 <= 2 && strings.Count(s, ".") == 1 {
			// decimal point, keep as-is
		} else {
			s = strings.ReplaceAll(s, ".", "")
		}
	}

	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("parse amount %q: %w", s, err)
	}
	cents := int64(math.Round(f * 100))
	if neg {
		cents = -cents
	}
	return cents, nil
}

// FormatCents renders integer cents as a German-formatted amount without a
// currency symbol, e.g. 123456 -> "1.234,56".
func FormatCents(cents int64) string {
	neg := cents < 0
	if neg {
		cents = -cents
	}
	euros := cents / 100
	rem := cents % 100

	intStr := strconv.FormatInt(euros, 10)
	// Insert '.' as thousands separator.
	var b strings.Builder
	n := len(intStr)
	for i, c := range intStr {
		if i > 0 && (n-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	out := fmt.Sprintf("%s,%02d", b.String(), rem)
	if neg {
		out = "-" + out
	}
	return out
}

// FormatEUR renders integer cents with a trailing euro sign, e.g. "1.234,56 €".
func FormatEUR(cents int64) string {
	return FormatCents(cents) + " €"
}
