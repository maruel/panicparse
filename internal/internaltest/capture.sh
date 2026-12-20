#!/usr/bin/env bash
# Copyright 2020 Marc-Antoine Ruel. All rights reserved.
# Use of this source code is governed under the Apache License, Version 2.0
# that can be found in the LICENSE file.

# Record the panicweb or race detector dump that tests embed, with generic local paths.

set -euo pipefail

usage() {
  echo "usage: $0 panicweb|race" >&2
  exit 2
}
if [[ $# -ne 1 ]]; then
  usage
fi
case "$1" in
panicweb) out=panicweb.txt ;;
race) out=panic_race.txt ;;
*) usage ;;
esac
readonly out

script_dir="$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
readonly script_dir
cd -- "$script_dir/../.."
root="$PWD"
readonly root
curl="$(command -v curl)"
readonly curl

# Resolve once the toolchain that go.mod pins and the caches of the developer,
# then run the toolchain with only these settings.
dev_env=(env -i "PATH=$PATH" "HOME=$HOME")
gover="$("${dev_env[@]}" go list -m -f '{{.GoVersion}}')"
dev_env+=("GOTOOLCHAIN=go$gover")
readonly dev_env
goroot="$("${dev_env[@]}" go env GOROOT)"
readonly goroot
gopath="$("${dev_env[@]}" go env GOPATH)"
readonly gopath
gomodcache="$("${dev_env[@]}" go env GOMODCACHE)"
readonly gomodcache
gocache="$("${dev_env[@]}" go env GOCACHE)"
readonly gocache
goproxy="$("${dev_env[@]}" go env GOPROXY)"
readonly goproxy
readonly go="$goroot/bin/go"
# The recordings are linux/amd64 with cgo, which -race needs.
readonly go_env=(env -i "PATH=$PATH" GOENV=off GOTOOLCHAIN=local
  "GOROOT=$goroot" "GOPATH=$gopath" "GOMODCACHE=$gomodcache" "GOCACHE=$gocache"
  "GOPROXY=$goproxy" GOOS=linux GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=1)
host="$("${go_env[@]}" "$go" env GOHOSTOS)/$("${go_env[@]}" "$go" env GOHOSTARCH)"
readonly host
if [[ $host != linux/amd64 ]]; then
  echo "The recordings are linux/amd64; this host is $host." >&2
  exit 1
fi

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

record_panicweb() {
  "${go_env[@]}" "$go" build -o "$tmp/panicweb" ./cmd/panicweb
  env -i "$tmp/panicweb" -port 1212 &
  pid=$!
  sleep 1
  # The port is fixed: fail when panicweb could not bind it, instead of
  # recording another process.
  kill -0 "$pid"
  # The runtime only reports how long a goroutine waited after a garbage
  # collection recorded when the wait started.
  env -i "$curl" -q -fsS 'http://localhost:1212/debug/pprof/heap?gc=1' >/dev/null
  echo "Sleeping 2 minutes..."
  sleep 126
  kill -0 "$pid"
  env -i "$curl" -q -fsS 'http://localhost:1212/debug/pprof/goroutine?debug=2' >"$tmp/raw.txt"
}

record_race() {
  "${go_env[@]}" "$go" build -race -o "$tmp/panic" ./cmd/panic
  # halt_on_error=1 makes the race detector exit with 66 after its first report.
  local status=0
  env -i GOTRACEBACK=all "$tmp/panic" race >"$tmp/raw.txt" 2>&1 || status=$?
  if [[ $status -ne 66 ]]; then
    echo "panic race exited with $status, want 66:" >&2
    cat -- "$tmp/raw.txt" >&2
    exit 1
  fi
}

"record_$1"
# Replace the local prefix of each indented source path. The order is the
# checkout, GOROOT, the module cache, then GOPATH, since each can be below the
# next one.
ROOT="$root" GOROOT_DIR="$goroot" GOMODCACHE_DIR="$gomodcache" GOPATH_DIRS="$gopath" awk '
BEGIN {
  n = 0
  from[++n] = ENVIRON["ROOT"]; to[n] = "/gopath/src/github.com/maruel/panicparse"
  from[++n] = ENVIRON["GOROOT_DIR"]; to[n] = "/goroot"
  from[++n] = ENVIRON["GOMODCACHE_DIR"]; to[n] = "/gopath/pkg/mod"
  m = split(ENVIRON["GOPATH_DIRS"], dirs, ":")
  for (i = 1; i <= m; i++) {
    if (dirs[i] != "") {
      from[++n] = dirs[i]; to[n] = "/gopath"
    }
  }
}
match($0, /^[ \t]+\//) {
  indent = substr($0, 1, RLENGTH - 1)
  path = substr($0, RLENGTH)
  for (i = 1; i <= n; i++) {
    p = from[i] "/"
    if (substr(path, 1, length(p)) == p) {
      $0 = indent to[i] "/" substr(path, length(p) + 1)
      break
    }
  }
}
{ print }
' "$tmp/raw.txt" >"$tmp/out.txt"

# Fail instead of publishing a local path.
local_dirs=("$root" "$goroot" "$gomodcache")
IFS=: read -ra gopath_dirs <<<"$gopath"
local_dirs+=("${gopath_dirs[@]}")
if [[ -n ${HOME:-} && $HOME != / ]]; then
  local_dirs+=("$HOME")
fi
grep_args=()
for d in "${local_dirs[@]}"; do
  if [[ -n $d ]]; then
    grep_args+=(-e "$d/")
  fi
done
if grep -n -F "${grep_args[@]}" -- "$tmp/out.txt" >&2; then
  echo "The recording above still holds a local path." >&2
  exit 1
fi
mv -- "$tmp/out.txt" "$script_dir/testdata/$out"
echo "Wrote $(wc -l <"$script_dir/testdata/$out") lines to testdata/$out with $("${go_env[@]}" "$go" env GOVERSION)."
