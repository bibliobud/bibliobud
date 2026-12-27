# Self-hosting BiblioBud

BiblioBud is one binary with one SQLite file. Run it as a container or
straight from a binary; either way it needs no other service. It talks to
the internet only to look books up on Open Library.

- [Docker](#docker)
- [Docker Compose](#docker-compose)
- [HTTPS](#https): reverse proxy or built-in TLS
- [Users](#users)
- [Backups](#backups)
- [Upgrades](#upgrades)
- [Settings](#settings)

## Docker

Images are published for amd64 and arm64 (Raspberry Pi, Apple silicon).

```sh
docker run -d --name bibliobud --restart unless-stopped \
  -p 8080:8080 -v bibliobud-data:/data ghcr.io/bibliobud/bibliobud:latest
```

Open <http://localhost:8080> and sign up: the first account can always
sign up, and it owns the server. After that, signups are closed, and the
owner [adds users](#users).

The image:
- is a static Go binary on `gcr.io/distroless/static` (no shell), with
  every base image pinned by digest;
- runs as the non-root user 65532;
- keeps its database at `/data/bibliobud.db` (`BIBLIOBUD_DB`) and listens
  on `:8080` (`BIBLIOBUD_ADDR`). Mount a volume on `/data`, or you lose
  your library with the container.

### Choose a version

Use `latest` unless you want to choose when to upgrade; then use `vX.Y.Z`.
Neither upgrades by itself: see [Upgrades](#upgrades).

- `latest` is the newest stable release, never a pre-release or unreleased
  code.
- `vX.Y.Z` is one release, with the same name as on the
  [releases page](https://github.com/bibliobud/bibliobud/releases). Once
  released, its image doesn't change. `v0.1.0` came before published images
  and has none.

### Check where an image came from

Optional. Each image has a signed record of the workflow and tag that
published it. With the [GitHub CLI](https://cli.github.com), logged in, and
the version you use in both places:

```sh
gh attestation verify oci://ghcr.io/bibliobud/bibliobud:vX.Y.Z \
  --repo bibliobud/bibliobud \
  --signer-workflow bibliobud/bibliobud/.github/workflows/release.yml \
  --source-ref refs/tags/vX.Y.Z
```

### Build the image yourself

From a checkout of this repository. A fresh clone is the newest, unreleased
code; for a release, run `git switch --detach vX.Y.Z` first.

```sh
docker build --build-arg VERSION=$(git describe --tags --always) -t bibliobud:local .
```

Then use `bibliobud:local` instead of `ghcr.io/bibliobud/bibliobud:latest`
in every command here. `VERSION` only labels the build (`--version` and the
startup log). It defaults to `dev`.

### Data and logs

**Bind mounts.** To keep the data in a host directory instead of a named
volume, give the directory to user 65532 first:

```sh
mkdir -p /srv/bibliobud && sudo chown 65532:65532 /srv/bibliobud
docker run -d --name bibliobud --restart unless-stopped \
  -p 8080:8080 -v /srv/bibliobud:/data ghcr.io/bibliobud/bibliobud:latest
```

Rootless Docker and Podman map user ids differently. There, use a named
volume, or chown the directory to the mapped id (`podman unshare chown
65532:65532 /srv/bibliobud`).

On startup the server warns that it is serving plain HTTP on a network
address. That's expected inside a container. Put HTTPS in front before
you log in from another machine (see [HTTPS](#https)).

Logs go to stderr: `docker logs bibliobud`.

## Docker Compose

BiblioBud behind Caddy, which gets and renews Let's Encrypt certificates
by itself. Only Caddy publishes ports; BiblioBud is reachable only on the
compose network.

`compose.yaml`:

```yaml
services:
  bibliobud:
    image: ghcr.io/bibliobud/bibliobud:latest   # or one version, vX.Y.Z
    restart: unless-stopped
    stop_grace_period: 30s   # the server waits up to 10 s for requests
    environment:
      # Believe X-Forwarded-For and -Proto from Caddy only (see below).
      BIBLIOBUD_TRUSTED_PROXIES: 172.30.0.10
    volumes:
      - bibliobud-data:/data
    networks: [web]

  caddy:
    image: caddy:2      # pin a digest: caddy:2@sha256:…
    restart: unless-stopped
    ports: ["80:80", "443:443"]
    volumes:
      - ./Caddyfile:/etc/caddy/Caddyfile:ro
      - caddy-data:/data
    networks:
      web:
        ipv4_address: 172.30.0.10

networks:
  web:
    ipam:
      config:
        - subnet: 172.30.0.0/24

volumes:
  bibliobud-data:
  caddy-data:
```

`Caddyfile`:

```
books.example.com {
	reverse_proxy bibliobud:8080
}
```

Then run `docker compose up -d`.

## HTTPS

Passwords and session tokens must not cross a network in plain text. Use
one of the two setups below. Phones also need HTTPS to scan barcodes:
browsers only give the camera to secure pages.

### Behind a reverse proxy (recommended)

The proxy terminates TLS and forwards plain HTTP to BiblioBud. BiblioBud
believes the proxy's `X-Forwarded-For` (client address, used for login
rate limits) and `X-Forwarded-Proto` (whether the request was HTTPS, used
for `Secure` cookies) only from addresses in `--trusted-proxies` /
`BIBLIOBUD_TRUSTED_PROXIES`.

- **Proxy on the same host as a plain binary:** listen on loopback
  (`--addr 127.0.0.1:8080`). The default, `127.0.0.0/8,::1`, already
  trusts it.
- **Proxy on the host, BiblioBud in a container:** the proxy's
  connections reach the container from the Docker network's gateway
  (`172.17.0.1` on the default bridge), not loopback. Publish the port
  on loopback only, and trust the gateway:

  ```sh
  docker network inspect bridge -f '{{(index .IPAM.Config 0).Gateway}}'   # e.g. 172.17.0.1
  docker run -d --name bibliobud --restart unless-stopped \
    -p 127.0.0.1:8080:8080 -v bibliobud-data:/data \
    -e BIBLIOBUD_TRUSTED_PROXIES=172.17.0.1 ghcr.io/bibliobud/bibliobud:latest
  ```

  This is safe only while the port is published on `127.0.0.1` alone.
  Published on every interface, remote clients also arrive from the
  gateway and could forge their address. Alternatively, run with
  `--network host -e BIBLIOBUD_ADDR=127.0.0.1:8080`, where the proxy is
  plain loopback and the default applies.
- **Proxy in another container or on another host:** list the proxy's
  address (as in the compose example, which gives Caddy a fixed address
  for this). Unlisted, every client shares the proxy's login rate-limit
  bucket, and cookies lose `Secure`.
- **Trust only the proxy itself, never a range that also holds clients.**
  A trusted client can forge its address. Avoid trusting a whole Docker
  subnet: when a container's port is published, Docker's port forwarding
  can make remote clients arrive from the network's gateway address,
  which is inside the subnet.
- With a proxy in front, don't also publish BiblioBud's port. Otherwise
  clients can bypass the proxy over plain HTTP.
- IPv4 proxies need IPv4 entries; `::/0` matches no IPv4 peer.
  `BIBLIOBUD_TRUSTED_PROXIES=none` trusts nobody.

Caddy sets both headers by default. nginx must set them, or the client's
own headers pass through and are believed:

```nginx
server {
    listen 443 ssl;
    server_name books.example.com;
    # ssl_certificate … ;

    client_max_body_size 16m;   # imports are up to 16 MiB

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
```

The proxy owns HTTP-to-HTTPS redirects and HSTS.

### Built-in TLS

Without a proxy, BiblioBud can serve HTTPS itself from a PEM certificate
and key. It also sends HSTS.

```sh
docker run -d --name bibliobud --restart unless-stopped \
  -p 8443:8443 -v bibliobud-data:/data \
  -v /etc/bibliobud/tls:/tls:ro \
  -e BIBLIOBUD_ADDR=:8443 \
  -e BIBLIOBUD_TLS_CERT=/tls/fullchain.pem \
  -e BIBLIOBUD_TLS_KEY=/tls/privkey.pem \
  ghcr.io/bibliobud/bibliobud:latest
```

User 65532 must be able to read the key. A renewed certificate takes
effect on restart. There is no HTTP-to-HTTPS redirect and no automatic
certificate (ACME) support; for those, use Caddy.

## Users

The first account to sign up is the server's **owner**. Only the owner can
add users: open **Settings**, then **add a user**. You choose the new user's
first password and pass it on yourself, because BiblioBud doesn't send email.
Ask them to change it in Settings.

To let anyone who can reach the server sign up, set `BIBLIOBUD_SIGNUP=open`.

If you upgraded from v0.2.0 or older, the oldest account became the owner.
Settings shows **add a user** only to the owner.

### Change the owner

You need this when the wrong account is the owner, or when the owner's
password is lost. BiblioBud can't reset a password: in that case, first start
the server with `BIBLIOBUD_SIGNUP=open`, sign up a new account, and close
signups again. The old account keeps its library, but nobody can log in to it.

There is one owner at a time. Changing it means editing the database, here to
make the user `ada` the owner. First [back up](#backups) and stop the server.

With a **named volume**, as in [Docker](#docker) above, run this. It opens the
database from a temporary container. It needs a Unix-style shell, such as the
ones on Linux and macOS, or WSL on Windows: PowerShell doesn't have `<<'SQL'`.

```sh
docker run --rm -i -v bibliobud-data:/data alpine:3 \
  sh -c 'apk add -q sqlite && sqlite3 /data/bibliobud.db' <<'SQL'
BEGIN;
UPDATE users SET is_owner = FALSE;
UPDATE users SET is_owner = TRUE WHERE username = 'ada';
COMMIT;
SELECT username FROM users WHERE is_owner;
SQL
```

With a **bind mount**, or without Docker, use the `sqlite3` command on the
file itself (as root for a bind mount):

```sh
sqlite3 /srv/bibliobud/bibliobud.db "
  BEGIN;
  UPDATE users SET is_owner = FALSE;
  UPDATE users SET is_owner = TRUE WHERE username = 'ada';
  COMMIT;
  SELECT username FROM users WHERE is_owner;"
```

Both print the new owner's name. **If nothing is printed, the server now has no
owner:** no user has exactly that name, including upper and lower case. Run it
again with the right name. Then start the server.

## Backups

Back up the database: it holds everything, for every user. Keep copies on
another machine, and private: they contain everyone's notes and password hashes.

### Make a backup

`bibliobud backup` copies the database while the server runs. Nobody has to stop
using it. The copy is one file, as the database was at one moment, and the
command checks it before it says that it worked. With the
[Docker](#docker) setup above, in a Unix-style shell (Linux, macOS, or WSL on
Windows):

```sh
(umask 077; docker exec bibliobud /bibliobud backup - > bibliobud.db.part) &&
  mv bibliobud.db.part "bibliobud-$(date +%F).db"
```

With compose, use `docker compose exec -T bibliobud` instead of `docker exec
bibliobud`, in the folder with `compose.yaml`.

- `-` writes to standard output, so the copy lands on the host. The image has no
  shell, so you couldn't delete a copy inside the container again.
- `umask 077` makes the copy readable only by you.
- The file gets its final name only if the backup worked. Don't keep a `.part`
  file.

Without Docker, give a new file name and the database:

```sh
bibliobud backup "/backups/bibliobud-$(date +%F).db" --db /srv/bibliobud/bibliobud.db
```

The exit code is for scripts:

| Code | Meaning |
|---|---|
| 0 | The copy is written and checked |
| 1 | It failed, and the reason is printed: no space, a file that already exists, a damaged database. There is no file under the name you gave |
| 2 | Wrong command line or setting |

While it works, the command needs free space for one more copy of the database,
next to the new file, or next to the database for `-`. If it is killed there, it
leaves a file named `.bibliobud-backup-…`, which you can delete.

**v0.2.0 and older don't have this command.** A newer image can back up their
database, and doesn't change it, also while the old server runs:

```sh
(umask 077; docker run --rm --volumes-from bibliobud \
  ghcr.io/bibliobud/bibliobud:latest backup - > bibliobud.db.part) &&
  mv bibliobud.db.part "bibliobud-$(date +%F).db"
```

With compose, use `"$(docker compose ps -aq bibliobud)"` instead of `bibliobud`
after `--volumes-from`.

**Don't copy `bibliobud.db` from a running server.** Recent changes can still be
in `bibliobud.db-wal`. To do without the command, stop the server first, which
writes them into the main file: `docker stop -t 30 bibliobud`, then
`docker cp bibliobud:/data/bibliobud.db .`, then `docker start bibliobud`.

### Restore a backup

This replaces everything on the server with the backup, for every user. It also
works on a new machine: make a new container there first, and stop it.

With compose, run these in the folder with `compose.yaml`, and replace:

| Below | With compose |
|---|---|
| `docker stop -t 30 bibliobud` | `docker compose stop bibliobud` |
| `--volumes-from bibliobud` | `--volumes-from "$(docker compose ps -aq bibliobud)"` |
| `docker start bibliobud` | `docker compose start bibliobud` |
| `docker logs bibliobud` | `docker compose logs bibliobud` |

1. Stop the server: `docker stop -t 30 bibliobud`. Don't remove the container:
   the next step finds the data through it, in a volume or a bind mount.
2. Put the backup in place, with its name in the last line. This needs a
   Unix-style shell, as above.

   ```sh
   docker run --rm -i --volumes-from bibliobud alpine:3 sh -ec '
     cat > /data/restored.db
     [ -s /data/restored.db ] || { echo "the backup is empty" >&2; exit 1; }
     old=/data/before-restore-$(date +%F-%H%M%S)
     mkdir "$old"
     for f in /data/bibliobud.db*; do [ ! -e "$f" ] || mv "$f" "$old"; done
     mv /data/restored.db /data/bibliobud.db
     chown 65532:65532 /data /data/bibliobud.db
   ' < bibliobud-2026-12-27.db
   ```

   It moves the old `bibliobud.db` away together with its `-wal` and `-shm`
   files. If those stayed, they could damage the restored database. It gives the
   new file to the server's user, who otherwise couldn't write to it.
3. Start the server: `docker start bibliobud`. `docker logs bibliobud` should end
   with `listening`. Log in with a password from the time of the backup.
4. When all is well, delete the old files:

   ```sh
   docker run --rm --volumes-from bibliobud alpine:3 sh -c 'rm -r /data/before-restore-*'
   ```

Without Docker: stop the server, move `bibliobud.db` and any `bibliobud.db-wal`
and `bibliobud.db-shm` to another directory, copy the backup to `bibliobud.db`
as the user that runs the server, and start it.

A backup from an older version is upgraded when the server starts. One from a
newer version is refused.

### JSON export

Each user can download their whole library from **Settings → Export everything**,
or from `GET /api/v1/export` with a token. It holds that user's library,
copies, shelves and tags. It doesn't hold their password or other users.
**BiblioBud can't read it back yet**
([#51](https://github.com/bibliobud/bibliobud/issues/51)), so it is a readable
extra, not a replacement for backing up the database.

## Upgrades

1. [Back up the database](#make-a-backup).
2. Get the new image and recreate the container on the same volume. The data
   is on the volume, so removing the container doesn't touch it. If you use one
   version, or an image you built, put the new image name in both the `pull` and
   the `run`: `:latest`, or the `:vX.Y.Z` you want. Otherwise the old version
   starts again. Use your own `docker run` command, with every `-p`, `-v` and
   `-e` you had before.

   ```sh
   docker pull ghcr.io/bibliobud/bibliobud:latest
   docker stop -t 30 bibliobud
   docker rm bibliobud
   docker run -d --name bibliobud --restart unless-stopped \
     -p 8080:8080 -v bibliobud-data:/data ghcr.io/bibliobud/bibliobud:latest
   ```

   With compose, change the version in `compose.yaml` if you use one, then run
   `docker compose pull` and `docker compose up -d`.
3. Check the version that is running: `docker exec bibliobud /bibliobud
   --version`, or `docker compose exec bibliobud /bibliobud --version`.

To keep building the image yourself, [build it](#build-the-image-yourself) from
the newer code instead of pulling: `git pull` on `main`, or `git fetch --tags`
and `git switch --detach vX.Y.Z` for a release.

**After upgrading from v0.2.0 or earlier:** several editions of a book can now
share one library entry. Your books stay as they were, each on its own. To find
the ones that are here twice, the server's owner opens **Settings → possible
duplicates**. Back up the database before joining many: a person with both
books gets one entry, and separating them later doesn't split it again.

Database migrations run at startup, forward only. Watch `docker logs`
for `database ready … schema_version=N`. An older binary refuses to
start on a database that a newer one migrated.

**To roll back:**

1. Create the container again as in step 2 above, but with the old version, such
   as `:v0.2.0`, instead of `:latest`. With compose, put it in `compose.yaml`.
   The old version can't open the newer database, so it keeps stopping.
2. [Restore](#restore-a-backup) the backup taken before the upgrade. This starts
   the old version on the old database. Everything added since is lost.

If a migration fails, the server logs the error and stops, and the database
stays as it was. The old version still opens it.

**From v0.2.0 or older:** this upgrade rebuilds the library tables, so it needs
free disk space of about twice the size of the database while it runs. All data
is kept.

## Settings

Every setting is a flag and a `BIBLIOBUD_*` environment variable (flag
over variable over default). In a container, use the variables. Run
`docker run --rm ghcr.io/bibliobud/bibliobud:latest --help` for the full list with
defaults. The meaning of each is in
[design.md → Configuration](design.md#configuration). The image changes
only two defaults: `BIBLIOBUD_DB=/data/bibliobud.db` and
`BIBLIOBUD_ADDR=:8080`.

A misspelled `BIBLIOBUD_*` variable is logged as a warning at startup.
An invalid value stops the server with exit status 2 and a message
naming the variable.
