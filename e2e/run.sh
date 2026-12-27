#!/bin/sh
# Runs the browser tests against a local test database, several times over.
# Usage: DATABASE_URL=postgres://... e2e/run.sh [times]
# Needs Python with Playwright: pip install playwright && playwright install chromium
set -eu
: "${DATABASE_URL:?Set DATABASE_URL to a local test database}"
case "$DATABASE_URL" in *@127.0.0.1*|*@localhost*) ;; *) echo "Refusing to test against a database that is not local" >&2; exit 1 ;; esac
cd "$(dirname "$0")/.."
work=$(mktemp -d); pid=; fakes=
trap 'kill $pid $fakes 2>/dev/null || true; rm -rf "$work"' EXIT
export HTTP_ADDR=127.0.0.1:18080 E2E_BASE=http://127.0.0.1:18080
export ADMIN_EMAIL="e2e-admin-$$@example.com" ADMIN_PASSWORD="$(od -An -tx1 -N12 /dev/urandom | tr -d ' \n')"
random() { od -An -tx1 -N12 /dev/urandom | tr -d ' \n'; }
export PAYMENT_MODE=razorpay RAZORPAY_API_URL=http://127.0.0.1:18081
export RAZORPAY_KEY_ID="rzp_test_$(random)" RAZORPAY_KEY_SECRET="$(random)" RAZORPAY_WEBHOOK_SECRET="$(random)"
export SMTP_HOST=127.0.0.1 SMTP_PORT=18082 SMTP_FROM=shop@example.com
python3 e2e/fakes.py & fakes=$!
go run ./cmd/migrate up >/dev/null
go build -o "$work/web" ./cmd/web
i=1
while [ "$i" -le "${1:-1}" ]; do
	echo "run $i"
	for flow in e2e/*_flow.py; do
		# A fresh start for each flow, because sign-ups are limited per visitor.
		"$work/web" >"$work/web.log" 2>&1 & pid=$!
		n=0; until curl -fs "$E2E_BASE/readyz" >/dev/null 2>&1; do n=$((n+1)); [ $n -lt 50 ] || { cat "$work/web.log"; exit 1; }; sleep 0.2; done
		python3 "$flow" || { grep ERROR "$work/web.log" || true; exit 1; }
		kill "$pid"; wait "$pid" 2>/dev/null || true; pid=
	done
	i=$((i + 1))
done
