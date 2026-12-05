#!/usr/bin/env bash
# Daily dump of the trilhas database, run from cron on the Docker host.
# A dump only gets its final name when pg_dump succeeded and the gzip file
# is intact, so a failed run never leaves a backup that looks valid.
set -euo pipefail

cd "$(dirname "$0")/.."
dir="${BACKUP_DIR:-backups}"
keep_days="${BACKUP_KEEP_DAYS:-14}"
mkdir -p "$dir"

out="$dir/trilhas-$(date +%F).sql.gz"
tmp="$out.partial"
trap 'rm -f "$tmp"' EXIT

docker compose exec -T db pg_dump -U trilhas --no-owner trilhas | gzip > "$tmp"
gzip -t "$tmp"
mv "$tmp" "$out"

find "$dir" -name 'trilhas-*.sql.gz' -mtime +"$keep_days" -delete
echo "backup ok: $out"
