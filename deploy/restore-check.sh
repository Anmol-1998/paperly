#!/bin/sh
# Proves a backup works: restores it into a temporary database, counts what is
# there, and removes the temporary database. The live data is not touched.
# Usage: restore-check.sh [backup file]
set -eu
file=${1:-$(ls -1 "$BACKUP_DIR"/shop-*.dump | sort | tail -n 1)}
check="restore_check_$$"
trap 'dropdb --if-exists "$check"' EXIT
createdb "$check"
pg_restore --exit-on-error --no-owner --dbname="$check" "$file"
echo "restored $file"
psql -v ON_ERROR_STOP=1 -d "$check" -At -c "SELECT 'users ' || (SELECT count(*) FROM users) || ', products ' || (SELECT count(*) FROM products) || ', orders ' || (SELECT count(*) FROM orders) || ', invoices ' || (SELECT count(*) FROM invoices) || ', newest order ' || COALESCE((SELECT max(created_at)::text FROM orders), 'none')"
