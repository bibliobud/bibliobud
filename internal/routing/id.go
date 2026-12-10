package routing

import "strconv"

// ParseID parses a row id from a path value or query parameter: a
// positive int64 in canonical form, with no sign and no leading zeros, so
// each id has one spelling. Callers write their own error response when
// it reports false.
func ParseID(s string) (int64, bool) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != s {
		return 0, false
	}
	return id, true
}
