package container

import (
	"os"
	"strings"
	"testing"
)

// shellImage runs restoreScript: the BiblioBud image has no shell. It is
// alpine:3, as in the guide.
const shellImage = "alpine:3@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e"

// restoreScript is the command from "Restore a backup" in
// docs/self-hosting.md. TestRestoreScriptIsInGuide keeps them the same.
const restoreScript = `
cat > /data/restored.db
old=/data/before-restore-$(date +%F-%H%M%S)
mkdir "$old"
for f in /data/bibliobud.db*; do [ ! -e "$f" ] || mv "$f" "$old"; done
mv /data/restored.db /data/bibliobud.db
chown 65532:65532 /data /data/bibliobud.db
`

// backup returns a backup of the running server, made as the guide says.
func (c *container) backup(t *testing.T) string {
	db, _, err := runDocker("exec", c.name, "/bibliobud", "backup", "-")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(db, "SQLite format 3\x00") {
		t.Fatalf("backup of %d bytes is not a database", len(db))
	}
	return db
}

// restore puts a backup on the container's volume, before it starts.
func (c *container) restore(t *testing.T, db string) {
	if _, _, err := runDockerWithInput(db, "run", "--rm", "-i", "-v", c.name+":/data", shellImage, "sh", "-ec", restoreScript); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreScriptIsInGuide(t *testing.T) {
	guide, err := os.ReadFile("../../docs/self-hosting.md")
	if err != nil {
		t.Fatal(err)
	}
	// Indentation differs: there it is inside a list.
	unindent := func(s string) string {
		var lines []string
		for line := range strings.Lines(s) {
			lines = append(lines, strings.TrimSpace(line))
		}
		return strings.Join(lines, "\n")
	}
	if !strings.Contains(unindent(string(guide)), unindent(restoreScript)) {
		t.Error("docs/self-hosting.md has another restore command than restoreScript; change both")
	}
}
