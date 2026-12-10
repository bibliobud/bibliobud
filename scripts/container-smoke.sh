#!/bin/sh
# Smoke-tests a BiblioBud container image: checks --version and the image
# config, runs it on a fresh named volume, signs up, adds a book, imports
# the Goodreads fixture, exports, then restarts the container and checks
# the data survived. CI runs it; run it locally the same way:
#
#   docker build --build-arg VERSION=dev -t bibliobud:dev .
#   sh scripts/container-smoke.sh bibliobud:dev
#
# With SMOKE_URL set (e.g. http://127.0.0.1:8080), it skips Docker and runs
# the HTTP steps against a server that is already running with an empty
# database.
#
# Needs: sh, curl, and docker unless SMOKE_URL is set.
set -eu

image=${1:-bibliobud:dev}
port=${SMOKE_PORT:-18080}
name=bibliobud-smoke-$$
cd "$(dirname "$0")/.."
fixture=internal/importer/goodreads/testdata/goodreads.csv
work=$(mktemp -d)
password=smoke-test-password

step() { echo "--- $*"; }

fail() {
	echo "FAIL: $*" >&2
	if [ -z "${SMOKE_URL:-}" ]; then
		echo "--- container logs" >&2
		docker logs "$name" >&2 2>/dev/null || true
	fi
	exit 1
}

cleanup() {
	if [ -z "${SMOKE_URL:-}" ]; then
		docker rm -f "$name" >/dev/null 2>&1 || true
		docker volume rm "$name" >/dev/null 2>&1 || true
	fi
	rm -rf "$work"
}
trap cleanup EXIT

wait_up() {
	i=0
	until curl -fsS -o /dev/null "$base/login" 2>/dev/null; do
		i=$((i + 1))
		[ "$i" -lt 30 ] || fail "server not answering on $base after 30 s"
		sleep 1
	done
}

# expect STATUS FILE CURL-ARGS... runs curl, saving the body to FILE, and
# fails unless the response status is STATUS.
expect() {
	want=$1 out=$2
	shift 2
	eval "url=\${$#}"
	got=$(curl -sS -o "$out" -w '%{http_code}' "$@") || fail "$url: curl failed"
	[ "$got" = "$want" ] || fail "$url answered $got, want $want: $(cat "$out")"
}

if [ -n "${SMOKE_URL:-}" ]; then
	base=$SMOKE_URL
else
	base=http://127.0.0.1:$port

	step "version"
	v=$(docker run --rm "$image" --version) || fail "--version"
	echo "$v"
	case $v in "bibliobud "*) ;; *) fail "unexpected --version output" ;; esac

	step "image config"
	user=$(docker image inspect -f '{{.Config.User}}' "$image")
	[ "$user" = "65532:65532" ] || fail "image user is '$user', want 65532:65532"
	docker image inspect -f '{{json .Config.Volumes}}' "$image" | grep -q '"/data"' ||
		fail "image has no /data volume"

	step "start on a new volume"
	docker run -d --name "$name" -p "127.0.0.1:$port:8080" -v "$name:/data" "$image" >/dev/null
fi
wait_up

step "sign up (first account, web form)"
expect 303 "$work/signup.html" -d username=smoke -d "password=$password" \
	-d "confirm_password=$password" "$base/signup"

step "API login"
expect 201 "$work/session.json" -H 'Content-Type: application/json' \
	-d "{\"login\":\"smoke\",\"password\":\"$password\"}" "$base/api/v1/session"
token=$(sed -n 's/.*"token":"\([0-9a-f]*\)".*/\1/p' "$work/session.json")
[ -n "$token" ] || fail "no token in $(cat "$work/session.json")"
auth="Authorization: Bearer $token"

step "add a book by hand and put it in the library"
expect 201 "$work/book.json" -H "$auth" -H 'Content-Type: application/json' \
	-d '{"title":"Smoke Test Book","authors":["Tess Ter"]}' "$base/api/v1/books"
id=$(sed -n 's/^{"id":\([0-9]*\),.*/\1/p' "$work/book.json")
[ -n "$id" ] || fail "no book id in $(cat "$work/book.json")"
expect 201 "$work/entry.json" -X PUT -H "$auth" -H 'Content-Type: application/json' \
	-d '{"status":"reading"}' "$base/api/v1/library/$id"

step "import the Goodreads fixture"
expect 200 "$work/import.json" -H "$auth" -F "file=@$fixture;type=text/csv" \
	"$base/api/v1/import/goodreads"
grep -q '"created":6,' "$work/import.json" || fail "import: $(cat "$work/import.json")"

step "export"
expect 200 "$work/export.json" -H "$auth" "$base/api/v1/export"
grep -q '"format":"bibliobud"' "$work/export.json" || fail "export has no format marker"
grep -q '"Smoke Test Book"' "$work/export.json" || fail "export lacks the hand-added book"
entries=$(grep -o '"added_at"' "$work/export.json" | wc -l | tr -d ' ')
[ "$entries" = 7 ] || fail "export has $entries library entries, want 7"

if [ -z "${SMOKE_URL:-}" ]; then
	step "restart and check the data survived"
	docker restart "$name" >/dev/null
	wait_up
	expect 200 "$work/after.json" -H "$auth" "$base/api/v1/library/$id"
	grep -q '"Smoke Test Book"' "$work/after.json" || fail "book missing after restart"
fi

echo "OK: smoke test passed"
