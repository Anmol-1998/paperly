#!/bin/sh
# Films the demo against an EMPTY local database. Usage: DATABASE_URL=postgres://... demo/run.sh output-folder
# Needs Python with playwright, pillow, fonttools and brotli, and ffmpeg.
set -eu
: "${DATABASE_URL:?Set DATABASE_URL to an empty local database}"
case "$DATABASE_URL" in *@127.0.0.1*|*@localhost*) ;; *) echo "Refusing to use a database that is not local" >&2; exit 1 ;; esac
out=$(mkdir -p "$1" && cd "$1" && pwd)
cd "$(dirname "$0")/.."
work=$(mktemp -d); pid=
trap 'kill $pid 2>/dev/null || true; rm -rf "$work"' EXIT
random() { od -An -tx1 -N12 /dev/urandom | tr -d ' \n'; }
export HTTP_ADDR=127.0.0.1:18080 E2E_BASE=http://127.0.0.1:18080 ADMIN_EMAIL=owner@example.com ADMIN_NAME="Shop owner" ADMIN_PASSWORD="$(random)"
export PAYMENT_MODE=razorpay RAZORPAY_API_URL=http://127.0.0.1:18081 RAZORPAY_KEY_ID="rzp_test_$(random)" RAZORPAY_KEY_SECRET="$(random)" RAZORPAY_WEBHOOK_SECRET="$(random)"
go run ./cmd/migrate up >/dev/null
go build -o "$work/web" ./cmd/web
"$work/web" >"$work/web.log" 2>&1 & pid=$!
n=0; until curl -fs "$E2E_BASE/readyz" >/dev/null 2>&1; do n=$((n+1)); [ $n -lt 50 ] || { cat "$work/web.log"; exit 1; }; sleep 0.2; done
python3 demo/demo.py "$out" || { grep ERROR "$work/web.log" || true; exit 1; }
