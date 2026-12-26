# Contributing to BiblioBud

## Setup

You need:
- **Go 1.27 or newer.** `go.mod` pins the toolchain (`go1.27.4`), and an
  older `go` command downloads it automatically.
- **Git.**
- **Docker** (optional). You only need it to build and test the
  container image; CI does that on every PR anyway.

There is no Node, no asset build step and no code generation.

```sh
go run ./cmd/bibliobud --signup open   # http://localhost:8080, database in ./data/
```

### Windows

Install Go and Git with winget, from a normal PowerShell:

```powershell
winget install --id GoLang.Go -e
winget install --id Git.Git -e
```

Docker Desktop needs WSL 2. From an **administrator** PowerShell:

```powershell
wsl --install --no-distribution
```

Reboot, then:

```powershell
winget install --id Docker.DockerDesktop -e
```

Start Docker Desktop once, accept its terms and wait for the engine to
start. In a new terminal, check it:

```powershell
docker version
```

Open a new terminal (or restart your editor) after each install, so it
picks up the new `PATH`.

Notes:
- **License:** Docker Desktop is free for personal use, education,
  non-commercial open-source projects and small businesses (under 250
  employees and under $10M revenue). Otherwise it needs a paid plan; see
  Docker's pricing page.
- **Free alternatives:** Rancher Desktop (`winget install --id
  SUSE.RancherDesktop -e`, with the "dockerd (moby)" engine) or Podman
  Desktop. Both also use WSL 2.
- **An existing Linux distro in WSL** works too: install Docker Engine
  inside it and run the docker commands there.
- **`go test -race`** needs cgo and a C compiler, which a plain Windows
  setup lacks. Run the tests without `-race`; CI runs them with it.
- **Line endings:** `gofmt` wants LF. Use `git config core.autocrlf
  false` (or `input`) in this repo, so Git doesn't convert Go files to
  CRLF on checkout.

## Before opening a PR

Run what CI runs:

```sh
gofmt -l .                     # must print nothing
go vet ./...
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
go build ./...
go test ./...                  # CI adds -race
```

If you touched the Dockerfile or anything the container depends on,
build the image and run the smoke test:

```sh
docker build --build-arg VERSION=dev -t bibliobud:dev .
SMOKE_IMAGE=bibliobud:dev go test -count=1 -v ./test/container
```

In PowerShell, set the variable first: `$env:SMOKE_IMAGE = "bibliobud:dev"`.
Without it, the test is skipped. The package comment in
[`test/container`](test/container/container_test.go) lists the other
settings.

Then run the server and try what you changed in a browser.

CI starts by itself for maintainers and approved contributors. On anyone
else's PR it waits until a maintainer approves the run. See
[who can do what](docs/releasing.md#who-can-do-what).

## Conventions

- **Design first.** [`docs/design.md`](docs/design.md) records the
  current decisions. If a change doesn't fit it, argue for changing the
  doc in the PR. Update the doc in the same change.
- **Dependencies.** Standard library first. Third-party Go modules are
  limited to `modernc.org/sqlite` and `golang.org/x/crypto`.
- **Migrations are append-only.** Never edit a file in
  `internal/db/migrations` that has been merged; add a new numbered one.
  A test pins the shipped files' checksums.
- **CI supply chain.** Actions are GitHub-owned and pinned by full commit
  SHA. Container images are pinned by digest. The Dockerfile's build
  image must be the same as the CI container, and that image must match
  the `toolchain` line in `go.mod`; CI checks both. To bump Go, change all
  three together.
- PRs target `main`.
