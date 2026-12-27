package library

import (
	"encoding/base64"
	"strconv"
	"strings"
	"time"
)

// cursor is a position in the library list, which is ordered by
// (added_at, work_id), newest first. A page continues with the entries
// strictly before it. Keyset paging stays correct when entries are added
// or removed between pages, which offset paging does not.
type cursor struct {
	addedAt time.Time
	workID  int64
}

// encode returns the cursor as an opaque, URL-safe string:
// base64url("<added_at RFC 3339, UTC>|<work_id>").
func (c cursor) encode() string {
	raw := c.addedAt.UTC().Format(time.RFC3339Nano) + "|" + strconv.FormatInt(c.workID, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeCursor(s string) (cursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return cursor{}, ErrInvalidCursor
	}
	ts, id, ok := strings.Cut(string(raw), "|")
	if !ok {
		return cursor{}, ErrInvalidCursor
	}
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return cursor{}, ErrInvalidCursor
	}
	workID, err := strconv.ParseInt(id, 10, 64)
	if err != nil || workID <= 0 {
		return cursor{}, ErrInvalidCursor
	}
	return cursor{addedAt: t.UTC(), workID: workID}, nil
}
