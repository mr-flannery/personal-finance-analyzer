package money

import "testing"

func TestParseCents(t *testing.T) {
	cases := map[string]int64{
		"45,53":     4553,
		"0,79":      79,
		"1.234,56":  123456,
		"1.234.567,89": 123456789,
		"5":         500,
		"3.99":      399, // ambiguous dot as decimal
		"4,78 B":    478, // trailing tax class
		"20,82 €":   2082,
		"-2,50":     -250,
	}
	for in, want := range cases {
		got, err := ParseCents(in)
		if err != nil {
			t.Errorf("ParseCents(%q) error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("ParseCents(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestParseCentsErrors(t *testing.T) {
	for _, in := range []string{"", "abc", "€"} {
		if _, err := ParseCents(in); err == nil {
			t.Errorf("ParseCents(%q) expected error, got nil", in)
		}
	}
}

func TestFormatCents(t *testing.T) {
	cases := map[int64]string{
		4553:      "45,53",
		79:        "0,79",
		123456:    "1.234,56",
		123456789: "1.234.567,89",
		500:       "5,00",
		-250:      "-2,50",
		0:         "0,00",
	}
	for in, want := range cases {
		if got := FormatCents(in); got != want {
			t.Errorf("FormatCents(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestRoundTrip(t *testing.T) {
	for _, cents := range []int64{0, 79, 4553, 123456, 123456789} {
		s := FormatCents(cents)
		back, err := ParseCents(s)
		if err != nil {
			t.Fatalf("round trip parse %q: %v", s, err)
		}
		if back != cents {
			t.Errorf("round trip %d -> %q -> %d", cents, s, back)
		}
	}
}

func TestFormatEUR(t *testing.T) {
	if got := FormatEUR(2082); got != "20,82 €" {
		t.Errorf("FormatEUR(2082) = %q", got)
	}
}
