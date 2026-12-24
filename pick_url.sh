#!/usr/bin/env bash
for u in \
  "https://speed.hetzner.de/100MB.bin" \
  "https://proof.ovh.net/files/10Mb.dat" \
  "https://ash-speed.hetzner.com/100MB.bin" \
  "https://download.thinkbroadband.com/10MB.zip" \
  "https://github.com/git-lfs/git-lfs/releases/download/v3.5.1/git-lfs-linux-amd64-v3.5.1.tar.gz" ; do
  code=$(curl -s -m 8 -o /dev/null -w "%{http_code}" -r 0-0 "$u" 2>/dev/null || echo ERR)
  len=$(curl -s -m 8 -I "$u" 2>/dev/null | tr -d '\r' | awk -F': ' 'tolower($1)=="content-length"{print $2}' | tail -1)
  ar=$(curl -s -m 8 -I "$u" 2>/dev/null | tr -d '\r' | awk -F': ' 'tolower($1)=="accept-ranges"{print $2}' | tail -1)
  echo "code=$code accept-ranges=${ar:-?} len=${len:-?}  $u"
done
