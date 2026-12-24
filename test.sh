#!/usr/bin/env bash
set -e
URL="https://proof.ovh.net/files/10Mb.dat"
cd /tmp
rm -f dl.dat dl.dat.segget ref.dat
echo "=== multi-segment download (8 conns) ==="
time /tmp/segget -o dl.dat -c 8 "$URL"
echo "--- reference single-stream (curl) ---"
curl -s -o ref.dat "$URL"
a=$(sha256sum dl.dat | cut -d' ' -f1); b=$(sha256sum ref.dat | cut -d' ' -f1)
echo "segget: $a  size $(stat -c%s dl.dat)"
echo "curl  : $b  size $(stat -c%s ref.dat)"
[ "$a" = "$b" ] && echo "RESULT: MATCH (assembly correct)" || echo "RESULT: MISMATCH"

echo
echo "=== resume test: kill mid-download, restart ==="
rm -f r.dat r.dat.segget
/tmp/segget -o r.dat -c 8 "$URL" & pid=$!
sleep 0.35; kill -9 $pid 2>/dev/null || true
sleep 0.2
echo "-- partial sidecar present: $([ -f r.dat.segget ] && echo yes || echo no); partial bytes: $(stat -c%s r.dat 2>/dev/null)"
echo "-- restarting (should resume) --"
/tmp/segget -o r.dat -c 8 "$URL"
c=$(sha256sum r.dat | cut -d' ' -f1)
echo "resumed: $c"
[ "$c" = "$b" ] && echo "RESUME RESULT: MATCH" || echo "RESUME RESULT: MISMATCH"
