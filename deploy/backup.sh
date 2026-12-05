#!/usr/bin/env bash
# Daily backup of trilhas, run from cron on the Docker host: a dump of the
# database and an archive of the uploaded files, as a pair named by the
# same timestamp. Both are written and checked before either gets its final
# name, so a failed run leaves nothing that could pass for a backup.
set -euo pipefail

cd "$(dirname "$0")/.."
dir="${BACKUP_DIR:-backups}"
keep_days="${BACKUP_KEEP_DAYS:-14}"
mkdir -p "$dir"
stamp="$(date +%F-%H%M%S)"

db_out="$dir/trilhas-$stamp.sql.gz"
files_out="$dir/trilhas-files-$stamp.tar.gz"
trap 'rm -f "$db_out.partial" "$files_out.partial"' EXIT

docker compose exec -T db pg_dump -U trilhas --no-owner trilhas | gzip > "$db_out.partial"
# Files after the dump: the file of a material deleted in between stays on
# disk for a day (the app's sweep), so the archive has every file the dump
# references.
# Temp files of uploads in progress are left out: they are not referenced
# yet and may vanish while tar reads them.
docker compose exec -T app tar --exclude './.upload-*' -C /data/files -cf - . | gzip > "$files_out.partial"
gzip -t "$db_out.partial"
gzip -t "$files_out.partial"
mv "$files_out.partial" "$files_out"
mv "$db_out.partial" "$db_out"

find "$dir" \( -name 'trilhas-*.sql.gz' -o -name 'trilhas-files-*.tar.gz' \) -mtime +"$keep_days" -delete
echo "backup ok: $db_out $files_out"
