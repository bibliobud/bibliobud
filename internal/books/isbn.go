package books

import (
	"errors"
	"strings"
)

// ErrInvalidISBN means a string is not a valid ISBN-10 or ISBN-13.
var ErrInvalidISBN = errors.New("not a valid ISBN-10 or ISBN-13")

// NormalizeISBN validates an ISBN-10 or ISBN-13 and returns it as an
// ISBN-13. Spaces and hyphens are ignored, and an ISBN-10 may end in X or
// x. Both forms must have a correct check digit, and an ISBN-13 must start
// with 978 or 979.
func NormalizeISBN(s string) (string, error) {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == ' ' || r == '-':
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == 'X' || r == 'x':
			b.WriteByte('X')
		default:
			return "", ErrInvalidISBN
		}
	}
	d := b.String()
	switch len(d) {
	case 10:
		if !validISBN10(d) {
			return "", ErrInvalidISBN
		}
		return isbn13From10(d), nil
	case 13:
		if strings.ContainsRune(d, 'X') || !(strings.HasPrefix(d, "978") || strings.HasPrefix(d, "979")) {
			return "", ErrInvalidISBN
		}
		if isbn13Check(d[:12]) != d[12] {
			return "", ErrInvalidISBN
		}
		return d, nil
	}
	return "", ErrInvalidISBN
}

// ISBN10 returns the ISBN-10 form of a valid ISBN-13. Only 978 ISBNs have
// one; for 979 ISBNs it returns false.
func ISBN10(isbn13 string) (string, bool) {
	if len(isbn13) != 13 || !strings.HasPrefix(isbn13, "978") {
		return "", false
	}
	body := isbn13[3:12]
	sum := 0
	for i := range 9 {
		sum += int(body[i]-'0') * (10 - i)
	}
	check := (11 - sum%11) % 11
	if check == 10 {
		return body + "X", true
	}
	return body + string(rune('0'+check)), true
}

func validISBN10(d string) bool {
	sum := 0
	for i := range 10 {
		var v int
		switch {
		case d[i] == 'X' && i == 9:
			v = 10
		case d[i] >= '0' && d[i] <= '9':
			v = int(d[i] - '0')
		default:
			return false
		}
		sum += v * (10 - i)
	}
	return sum%11 == 0
}

func isbn13From10(d string) string {
	body := "978" + d[:9]
	return body + string(isbn13Check(body))
}

// isbn13Check returns the check digit for the first 12 digits of an ISBN-13.
func isbn13Check(body string) byte {
	sum := 0
	for i := range 12 {
		v := int(body[i] - '0')
		if i%2 == 1 {
			v *= 3
		}
		sum += v
	}
	return byte('0' + (10-sum%10)%10)
}
