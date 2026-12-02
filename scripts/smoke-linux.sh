#!/usr/bin/env bash
set -euo pipefail

root=$(cd -- "$(dirname -- "$0")/.." && pwd)
bin=$root/bin
work=$(mktemp -d)
export WATERMARK_RUNTIME_DIR="$work/run"
export WATERMARK_CRYPTO_KEY
WATERMARK_CRYPTO_KEY=$("$bin/wm-crypto" keygen)
cleanup() {
    "$bin/wmctl" stop >/dev/null || true
    rm -rf -- "$work"
}
trap cleanup EXIT

printf 'File watermark demo\n' > "$work/original.txt"
"$bin/wmctl" start
"$bin/wm-file" embed --id demo-001 "$work/original.txt" "$work/issued.txt" >/dev/null
"$bin/wm-file" extract "$work/issued.txt" | grep -q '"source_id":"demo-001"'
"$bin/wm-flow" embed --from A --to B "$work/issued.txt" "$work/b.txt" >/dev/null
"$bin/wm-flow" embed --from B --to C "$work/b.txt" "$work/c.txt" >/dev/null
"$bin/wm-flow" embed --from B --to D "$work/b.txt" "$work/d.txt" >/dev/null
"$bin/wm-file" extract "$work/c.txt" | grep -q '"source_id":"demo-001"'
"$bin/wm-flow" extract "$work/c.txt" | tee "$work/c.json"
"$bin/wm-flow" extract "$work/d.txt" | tee "$work/d.json"
grep -q '"step":2,"from":"B","to":"C"' "$work/c.json"
grep -q '"step":2,"from":"B","to":"D"' "$work/d.json"

if "$bin/wm-flow" embed --from X --to C "$work/b.txt" "$work/broken.txt" > /dev/null 2> "$work/error"; then
    echo 'accepted an invalid transfer' >&2
    exit 1
fi
grep -q '"code":"chain_mismatch"' "$work/error"
test ! -e "$work/broken.txt"
if "$bin/wm-file" extract "$work/original.txt" > "$work/unmarked.json"; then
    echo 'reported a watermark on the untouched original' >&2
    exit 1
else
    test "$?" -eq 1
fi
grep -q '"status":"rejected"' "$work/unmarked.json"
printf 'File watermark demo\n' | cmp -s - "$work/original.txt"
"$bin/wmctl" stop
echo 'File marker, transfer branches, rejection and graceful shutdown passed.'
