#!/bin/sh
# Saves the database to BACKUP_DIR and removes the oldest copies.
# Uses the usual PostgreSQL variables: PGHOST, PGUSER, PGDATABASE, PGPASSWORD.
set -eu
umask 077
mkdir -p "$BACKUP_DIR"
file="$BACKUP_DIR/shop-$(date -u +%Y%m%dT%H%M%SZ).dump"
pg_dump --format=custom --no-owner --file="$file.part"
# A dump that cannot be read back is not a backup.
pg_restore --list "$file.part" >/dev/null
mv "$file.part" "$file"
echo "saved $file"
ls -1 "$BACKUP_DIR"/shop-*.dump | sort -r | tail -n +"$((${BACKUP_KEEP:-14} + 1))" | while read -r old; do rm -f "$old"; done
