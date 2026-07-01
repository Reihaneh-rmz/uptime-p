#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."

backup_dir="${1:-/opt/backups/uptime-kuma}"
keep="${2:-14}"
stamp="$(date +%Y%m%d-%H%M%S)"
archive="$backup_dir/uptime-kuma-$stamp.tar.gz"

mkdir -p "$backup_dir"

docker compose stop uptime-kuma
tar -czf "$archive" -C . uptime-kuma
docker compose start uptime-kuma

echo "Wrote $archive"

ls -1t "$backup_dir"/uptime-kuma-*.tar.gz 2>/dev/null | tail -n "+$((keep + 1))" | xargs -r rm -f
