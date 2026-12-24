#!/usr/bin/env bash
set -e
export PATH=/usr/lib/go/bin:/usr/bin:$PATH
export GOPATH=$HOME/go GOCACHE=$HOME/.cache/go-build
go install github.com/akavel/rsrc@latest 2>&1 | tail -3 || true
if [ -x "$HOME/go/bin/rsrc" ]; then
  echo RSRC_OK
  "$HOME/go/bin/rsrc" -ico /mnt/c/dev/segget/icon.ico -arch amd64 -o /mnt/c/dev/segget/rsrc_windows_amd64.syso
  ls -la /mnt/c/dev/segget/rsrc_windows_amd64.syso && echo SYSO_OK
else
  echo RSRC_FAIL
fi
