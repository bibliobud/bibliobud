package books

import (
	"errors"
	"testing"
)

func TestNormalizeISBN(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"9780140328721", "9780140328721"},
		{"978-0-14-032872-1", "9780140328721"},
		{" 978 0140328721 ", "9780140328721"},
		{"0140328726", "9780140328721"},
		{"0-14-032872-6", "9780140328721"},
		{"080442957X", "9780804429573"},
		{"080442957x", "9780804429573"},
		{"9791032305690", "9791032305690"},
	}
	for _, tt := range tests {
		got, err := NormalizeISBN(tt.in)
		if err != nil || got != tt.want {
			t.Errorf("NormalizeISBN(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
		}
	}

	bad := []string{
		"",
		"9780140328722",  // bad check digit
		"0140328727",     // bad check digit
		"9770140328723",  // not 978/979
		"X140328726",     // X not last
		"978014032872X",  // X in an ISBN-13
		"97801403287",    // too short
		"97801403287211", // too long
		"978014032872١",  // non-ASCII digit
		"isbn 0140328726",
	}
	for _, in := range bad {
		if got, err := NormalizeISBN(in); !errors.Is(err, ErrInvalidISBN) {
			t.Errorf("NormalizeISBN(%q) = %q, %v; want ErrInvalidISBN", in, got, err)
		}
	}
}

func TestISBN10(t *testing.T) {
	tests := []struct {
		in, want string
		ok       bool
	}{
		{"9780140328721", "0140328726", true},
		{"9780804429573", "080442957X", true},
		{"9791032305690", "", false},
	}
	for _, tt := range tests {
		got, ok := ISBN10(tt.in)
		if got != tt.want || ok != tt.ok {
			t.Errorf("ISBN10(%q) = %q, %v; want %q, %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func TestLooseInt(t *testing.T) {
	for in, want := range map[string]int{`96`: 96, `"96"`: 96, `96.0`: 96, `" 12 "`: 12, `"xii"`: 0, `null`: 0, `-3`: 0, `1e12`: 0} {
		var n looseInt
		if err := n.UnmarshalJSON([]byte(in)); err != nil || int(n) != want {
			t.Errorf("looseInt(%s) = %d, %v; want %d", in, n, err, want)
		}
	}
}
