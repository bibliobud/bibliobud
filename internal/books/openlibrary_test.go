package books

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestOLIDs(t *testing.T) {
	for in, want := range map[string]string{
		`[{"key": "/authors/OL1A"}, {"key": "/authors/OL2A"}]`: `["OL1A" "OL2A"]`,
		`["/authors/OL1A", {"key": 5}, {"key": "OL2A"}]`:       `["" "" "OL2A"]`,
		`"eng"`: `[""]`,
		`null`:  `[]`,
		`[]`:    `[]`,
	} {
		var ids olIDs
		if err := json.Unmarshal([]byte(in), &ids); err != nil || fmt.Sprintf("%q", ids) != want {
			t.Errorf("%s = %q, %v, want %s", in, ids, err, want)
		}
	}
}
