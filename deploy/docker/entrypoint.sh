#!/bin/sh
# Container entrypoint (see README.md beside this file). Without arguments it
# runs the server, setting up the database on the first start. With arguments
# it runs one of the trbillo program's commands on the same database:
#   docker exec -it trbillo trbilloctl -reset-password alice
set -eu
umask 077
fail() { echo "trbillo: $*" >&2; exit 1; }
data=${TRBILLO_DATA:-/data}

# Without a volume, Railway empties the disk at every deploy. Starting anyway
# would look fine until the next one.
if [ -n "${RAILWAY_SERVICE_ID:-}${RAILWAY_ENVIRONMENT_NAME:-}" ]; then
    [ "${RAILWAY_VOLUME_MOUNT_PATH:-}" = "$data" ] || fail "Attach a volume to this service with the mount path $data, then redeploy."
    # Where Railway's proxy puts the visitor's address, by its documentation.
    export CLIENT_IP_HEADER="${CLIENT_IP_HEADER:-X-Real-IP}"
fi

if [ "$(id -u)" = 0 ]; then
    chown trbillo:trbillo "$data"
    exec su-exec trbillo "$0" "$@"
fi
cd "$data" 2>/dev/null && [ -w . ] || fail "Mount a writable volume at $data."

export DB_PATH="$data/trbillo.db"
export STATIC_DIR="${STATIC_DIR:-/usr/local/share/trbillo/static}"
export BIND_HOST="${BIND_HOST:-0.0.0.0}"
export PORT="${PORT:-8080}"

if [ "$#" -gt 0 ]; then
    [ -s "$DB_PATH" ] || fail "There is no database yet. Start the server first."
    exec trbillo "$@"
fi

# First start: make the database aside and move it into place when it is
# complete, so a failure leaves the next start free to try again.
if [ ! -e "$DB_PATH" ]; then
    [ -n "${TRBILLO_ADMIN_PASSWORD:-}" ] || fail "Set TRBILLO_ADMIN_PASSWORD (at least 8 characters) for the admin account."
    [ "${#TRBILLO_ADMIN_PASSWORD}" -ge 8 ] || fail "TRBILLO_ADMIN_PASSWORD must be at least 8 characters."
    # Anyone who knows the PUBLIC team's code can register, so a server on the
    # internet starts with one nobody knows. The admin panel shows it.
    [ -n "${PUBLIC_CODE:-}" ] || PUBLIC_CODE=$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n' | tr a-f A-F)
    export PUBLIC_CODE
    tmp=$(mktemp -d "$data/.init.XXXXXXXX")
    trap 'rm -rf "$tmp"' EXIT
    printf '%s\n' "$TRBILLO_ADMIN_PASSWORD" | DB_PATH="$tmp/trbillo.db" trbillo -set-admin >/dev/null
    mv "$tmp/trbillo.db" "$DB_PATH"
    rm -rf "$tmp"
    trap - EXIT
    echo "Trbillo is set up. Sign in as admin with the password from TRBILLO_ADMIN_PASSWORD."
fi
# The server has no use for these.
unset TRBILLO_ADMIN_PASSWORD PUBLIC_CODE
exec trbillo
