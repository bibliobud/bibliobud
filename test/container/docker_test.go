package container

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

const (
	nonRootUser   = "65532"
	startTimeout  = 30 * time.Second
	dockerTimeout = time.Minute
)

// badLog matches log output that a healthy run never has: errors, panics
// and 5xx answers.
var badLog = regexp.MustCompile(`level=ERROR|panic|status=5\d\d`)

// container runs an image on its own named volume. The volume outlives
// each stop and start, as it does in an upgrade; both go when the test
// ends.
type container struct {
	image   string
	name    string // of the container and the volume
	logDir  string // where to keep logs, or ""
	url     string // set by start
	starts  int
	running bool
}

func newContainer(t *testing.T, image, logDir string) *container {
	c := &container{
		image:  image,
		name:   "bibliobud-smoke-" + strings.ToLower(rand.Text()[:8]),
		logDir: logDir,
	}
	t.Cleanup(func() { c.cleanUp(t) })
	return c
}

// start runs a new container on the volume, with the port published on
// loopback only, and waits until it answers.
func (c *container) start(t *testing.T) {
	c.starts++
	c.running = true // even if run fails: it may leave a container behind
	docker(t, "run", "-d", "--name", c.name, "-p", "127.0.0.1::8080", "-v", c.name+":/data", c.image)
	c.url = "http://" + docker(t, "port", c.name, "8080/tcp")
	c.waitUp(t)
}

func (c *container) waitUp(t *testing.T) {
	t.Helper()
	probe := http.Client{Timeout: time.Second}
	var err error
	for deadline := time.Now().Add(startTimeout); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		var resp *http.Response
		if resp, err = probe.Get(c.url + "/login"); err != nil {
			continue
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return
		}
		err = fmt.Errorf("GET /login answered %s", resp.Status)
	}
	t.Fatalf("server not up after %v: %v", startTimeout, err)
}

// stop shuts the container down and removes it, keeping the volume. It
// checks that the server exited by itself with status 0 and logged no
// errors.
func (c *container) stop(t *testing.T) {
	docker(t, "stop", "-t", "30", c.name)
	if code := docker(t, "inspect", "-f", "{{.State.ExitCode}}", c.name); code != "0" {
		t.Errorf("exit status %s, want 0", code)
	}
	for line := range strings.Lines(c.saveLogs(t)) {
		if badLog.MatchString(line) {
			t.Errorf("bad log line: %s", line)
		}
	}
	if t.Failed() {
		return // cleanUp prints the logs and removes the container
	}
	docker(t, "rm", c.name)
	c.running = false
}

// requireNonRoot checks the user of the running process, not only the one
// the image asks for.
func (c *container) requireNonRoot(t *testing.T) {
	out := docker(t, "top", c.name, "-eo", "uid,pid,comm")
	_, processes, _ := strings.Cut(out, "\n")
	if processes == "" {
		t.Fatalf("no processes in %q", out)
	}
	for line := range strings.Lines(processes) {
		if uid := strings.Fields(line)[0]; uid != nonRootUser {
			t.Errorf("process runs as user %s, want %s: %s", uid, nonRootUser, line)
		}
	}
}

// saveLogs returns the container's logs and keeps a copy in logDir.
func (c *container) saveLogs(t *testing.T) string {
	t.Helper()
	stdout, stderr, err := runDocker("logs", c.name)
	if err != nil {
		t.Errorf("read logs: %v", err)
	}
	logs := stdout + stderr // the server logs to stderr
	if c.logDir != "" {
		path := filepath.Join(c.logDir, fmt.Sprintf("container-%d.log", c.starts))
		if err := os.WriteFile(path, []byte(logs), 0o644); err != nil {
			t.Errorf("save logs: %v", err)
		}
	}
	return logs
}

// cleanUp removes whatever is left. A container still running means a step
// failed, so its logs are printed.
func (c *container) cleanUp(t *testing.T) {
	if c.running {
		t.Logf("container logs:\n%s", c.saveLogs(t))
		if _, _, err := runDocker("rm", "-f", c.name); err != nil {
			t.Errorf("remove container: %v", err)
		}
	}
	if _, _, err := runDocker("volume", "rm", "-f", c.name); err != nil {
		t.Errorf("remove volume: %v", err)
	}
}

func requireImageConfig(t *testing.T, image string) {
	const want = nonRootUser + ":" + nonRootUser + ` {"/data":{}}`
	got := docker(t, "image", "inspect", "-f", "{{.Config.User}} {{json .Config.Volumes}}", image)
	if got != want {
		t.Errorf("image user and volumes = %s, want %s", got, want)
	}
}

// docker runs the docker command and returns its trimmed standard output,
// failing the test on an error.
func docker(t *testing.T, args ...string) string {
	t.Helper()
	stdout, _, err := runDocker(args...)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(stdout)
}

// runDocker is docker for callers that handle the error, or need the exact
// output or standard error, where the CLI also prints warnings.
func runDocker(args ...string) (stdout, stderr string, err error) {
	return runDockerWithInput("", args...)
}

// runDockerWithInput is runDocker with stdin as the command's standard input.
func runDockerWithInput(stdin string, args ...string) (stdout, stderr string, err error) {
	// Not t.Context(): it is already canceled during cleanup.
	ctx, cancel := context.WithTimeout(context.Background(), dockerTimeout)
	defer cancel()
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err = cmd.Run(); err != nil {
		err = fmt.Errorf("docker %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errOut.String()))
	}
	return out.String(), errOut.String(), err
}
