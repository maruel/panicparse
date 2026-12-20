#!/usr/bin/env bash
# Copyright 2020 Marc-Antoine Ruel. All rights reserved.
# Use of this source code is governed under the Apache License, Version 2.0
# that can be found in the LICENSE file.

# Capture panicweb goroutine output and normalize local toolchain paths.

set -euo pipefail

script_dir="$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
readonly script_dir
cd -- "$script_dir/../.."
root="$PWD"
readonly root
goroot="$(go env GOROOT)"
readonly goroot
gopath="$(go env GOPATH)"
readonly gopath
tmp="$(mktemp -d)"
readonly tmp
pid=''
cleanup() {
  if [[ -n $pid ]]; then
    kill "$pid" 2>/dev/null || true
  fi
  rm -rf -- "$tmp"
}
trap cleanup EXIT

go build -o "$tmp/panicweb" ./cmd/panicweb
"$tmp/panicweb" -port 1212 &
pid=$!
sleep 1
# The port is fixed: fail when panicweb could not bind it, instead of recording
# another process.
kill -0 "$pid"
# The runtime only reports how long a goroutine waited after a garbage
# collection recorded when the wait started.
curl -fsS 'http://localhost:1212/debug/pprof/heap?gc=1' >/dev/null
echo "Sleeping 2 minutes..."
sleep 126
kill -0 "$pid"
curl -fsS 'http://localhost:1212/debug/pprof/goroutine?debug=2' >"$tmp/raw.txt"
sed -e "s#\t$goroot/#\t/goroot/#g" \
  -e "s#\t$gopath/#\t/gopath/#g" \
  -e "s#\t$root/#\t/gopath/src/github.com/maruel/panicparse/#g" \
  "$tmp/raw.txt" >"$script_dir/static_panicweb.txt"
echo "Copied $(wc -l <"$script_dir/static_panicweb.txt") lines into static_panicweb.txt."
echo "Add static_panicweb.txt content into static_panicweb.go."
