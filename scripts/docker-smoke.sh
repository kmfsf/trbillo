#!/usr/bin/env bash
# Tests a built image: refusals, first start, sign-in, and a second start on
# the same volume.   scripts/docker-smoke.sh trbillo:test
set -euo pipefail
image=${1:-trbillo:test}
name=trbillo-test-$$
docker volume create "$name" >/dev/null
trap 'docker rm -f "$name" >/dev/null 2>&1 || true; docker volume rm "$name" >/dev/null' EXIT
fail() { echo "FAILED: $*" >&2; docker logs "$name" >&2 2>/dev/null || true; exit 1; }
start() {
    docker run -d --name "$name" -v "$name:/data" -p 127.0.0.1:8181:8181 -e PORT=8181 "$@" "$image" >/dev/null
    for _ in {1..30}; do
        curl -fsS http://127.0.0.1:8181/healthz 2>/dev/null | grep -qx ok && return
        sleep 1
    done
    fail "the server did not answer"
}
post() { # post PATH JSON: the status, as a browser on a public name would get it
    curl -s -o /dev/null -w '%{http_code}' -H 'Host: boards.example.com' -H 'Origin: https://boards.example.com' \
        -H 'Content-Type: application/json' -d "$2" "http://127.0.0.1:8181$1"
}
login() { post /api/auth/login "{\"username_or_email\":\"admin\",\"password\":\"$1\"}"; }

if docker run --rm -v "$name:/data" "$image" 2>/dev/null; then fail "started without a password"; fi
if docker run --rm -v "$name:/data" -e TRBILLO_ADMIN_PASSWORD=short "$image" 2>/dev/null; then fail "took a short password"; fi
if docker run --rm -v "$name:/data" -e RAILWAY_SERVICE_ID=x -e TRBILLO_ADMIN_PASSWORD=first-password "$image" 2>/dev/null; then fail "started on Railway without a volume"; fi

start -e TRBILLO_ADMIN_PASSWORD=first-password
docker exec "$name" grep -q '^Uid:[[:space:]]*10001' /proc/1/status || fail "the server runs as root"
docker logs "$name" 2>&1 | grep -q first-password && fail "the password is in the log"
[[ $(login first-password) == 200 ]] || fail "admin can't sign in"
[[ $(post /api/auth/register '{"username":"x","email":"x@example.com","password":"long-enough","invite_code":"PUBLIC"}') == 400 ]] || fail "strangers can register with PUBLIC"
curl -fsS http://127.0.0.1:8181/ | grep -q agent-command-copy || fail "the page is missing"
curl -fsS -o /dev/null http://127.0.0.1:8181/static/js/app.js || fail "the scripts are missing"
echo second-password | docker exec -i "$name" trbilloctl -set-admin >/dev/null
docker stop "$name" >/dev/null
docker rm "$name" >/dev/null

# An upgrade: a new container on the old volume. The password variable, still
# set, must not bring the first password back.
start -e TRBILLO_ADMIN_PASSWORD=first-password
[[ $(login first-password) == 401 ]] || fail "the first password came back"
[[ $(login second-password) == 200 ]] || fail "the volume was not reused"
echo "Image passed: refusals, first start, sign-in, and reuse of the volume."
