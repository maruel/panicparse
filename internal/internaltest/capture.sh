#!/usr/bin/env bash
# Copyright 2020 Marc-Antoine Ruel. All rights reserved.
# Use of this source code is governed under the Apache License, Version 2.0
# that can be found in the LICENSE file.

# Record the goroutine dumps that tests embed, per platform and flavor, with generic local paths and run-dependent words.

set -euo pipefail

# Each recording is testdata/<goos>_<goarch>[_<flavor>]/<scenario>.txt. The
# flavor names how the binary is built and run; see set_flavor. The scenario
# panicweb serves cmd/panicweb; any other is a subcommand of cmd/panic.
#
# TODO: Record the forms that need another platform, toolchain or mode:
# linux_386, which has no register ABI; Go 1.24.0; GOPATH mode; vendored and
# replaced modules; "go test" output; GORACE settings.
readonly recordings=(
  linux_amd64/args_stale
  linux_amd64/panicweb
  linux_amd64/unnamed_struct
  linux_amd64_crash/sigquit
  linux_amd64_race/race
  linux_amd64_race/race_main
  linux_amd64_race/race_unnamed_struct
  linux_amd64_trimpath/stdlib_and_module
)

usage() {
  echo "usage: $0 [<goos>_<goarch>[_<flavor>][/<scenario>]]..." >&2
  echo "Re-records the recordings named, or all of them:" >&2
  printf '  %s\n' "${recordings[@]}" >&2
  exit 2
}

# set_flavor sets the build environment and flags, the GOTRACEBACK setting,
# the exit status of cmd/panic and whether run-dependent words are made
# generic, for the flavor of the host directory $1, or fails for an unknown
# flavor. Optimization and inlining are disabled in the main package, as
# internaltest.Compile does for the tests that run the scenarios.
set_flavor() {
  local f="${1#"${goos}_${goarch}"}"
  build_env=()
  traceback=all
  generic=0
  case "${f#_}" in
  '')
    build_flags=(-gcflags='-N -l')
    want_status=2
    ;;
  crash)
    # Every thread prints its registers and the goroutine that it runs, then
    # the process ends with SIGABRT, 128+6. The heap starts at the same address
    # in every run; the registers and the words that the runtime marks stale,
    # e.g. thread IDs and times, still vary, so they are made generic.
    build_env=(GOEXPERIMENT=norandomizedheapbase64)
    build_flags=(-gcflags='-N -l')
    traceback=crash
    want_status=134
    generic=1
    ;;
  race)
    build_flags=(-gcflags='-N -l' -race)
    # The race detector exits with 66 after a report: at once with
    # halt_on_error=1, else when the program exits with 0.
    want_status=66
    ;;
  trimpath)
    # A source path starts with the import path of its package instead of a
    # local directory, with "@<version>" after the module path of a module of
    # the module cache.
    build_flags=(-gcflags='-N -l' -trimpath)
    want_status=2
    ;;
  *)
    echo "Unknown flavor of $1." >&2
    exit 1
    ;;
  esac
}

# Select the recordings that an argument names, by directory or in full.
for a in "$@"; do
  found=0
  for r in "${recordings[@]}"; do
    if [[ $a == "$r" || $a == "${r%/*}" ]]; then
      found=1
    fi
  done
  if [[ $found -eq 0 ]]; then
    usage
  fi
done
selected=()
for r in "${recordings[@]}"; do
  if [[ $# -eq 0 ]]; then
    selected+=("$r")
  fi
  for a in "$@"; do
    if [[ $a == "$r" || $a == "${r%/*}" ]]; then
      selected+=("$r")
      break
    fi
  done
done
readonly selected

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
goos="$("${dev_env[@]}" "$go" env GOHOSTOS)"
readonly goos
goarch="$("${dev_env[@]}" "$go" env GOHOSTARCH)"
readonly goarch
# The binaries run here, so a recording is of the host platform. cgo is on,
# since -race needs it.
readonly go_env=(env -i "PATH=$PATH" GOENV=off GOTOOLCHAIN=local
  "GOROOT=$goroot" "GOPATH=$gopath" "GOMODCACHE=$gomodcache" "GOCACHE=$gocache"
  "GOPROXY=$goproxy" "GOOS=$goos" "GOARCH=$goarch" GOAMD64=v1 CGO_ENABLED=1)
for r in "${selected[@]}"; do
  d="${r%/*}"
  if [[ $d != "${goos}_$goarch" && $d != "${goos}_${goarch}_"* ]]; then
    echo "$r is not a recording of this host, ${goos}_$goarch." >&2
    exit 1
  fi
  set_flavor "$d"
done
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
readonly grep_args

# A run of the crash flavor dumps core unless the limit is zero.
ulimit -c 0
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
  "${go_env[@]}" "${build_env[@]}" "$go" build "${build_flags[@]}" -o "$tmp/panicweb" ./cmd/panicweb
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
  kill "$pid"
  wait "$pid" || true
  pid=''
}

# record_panic runs the cmd/panic subcommand $1.
record_panic() {
  "${go_env[@]}" "${build_env[@]}" "$go" build "${build_flags[@]}" -o "$tmp/panic" ./cmd/panic
  local status=0
  env -i "GOTRACEBACK=$traceback" "$tmp/panic" "$1" >"$tmp/raw.txt" 2>&1 || status=$?
  if [[ $status -ne $want_status ]]; then
    echo "panic $1 exited with $status, want $want_status:" >&2
    cat -- "$tmp/raw.txt" >&2
    exit 1
  fi
}

for r in "${selected[@]}"; do
  d="${r%/*}"
  scenario="${r#*/}"
  set_flavor "$d"
  if [[ $scenario == panicweb ]]; then
    record_panicweb
  else
    record_panic "$scenario"
  fi
  # Replace the local prefix of each indented source path. The order is the
  # checkout, GOROOT, the module cache, then GOPATH, since each can be below
  # the next one. With generic set, replace each register value with 0x0 and
  # each argument word that the runtime marks stale, "0x...?", with 0x0?.
  ROOT="$root" GOROOT_DIR="$goroot" GOMODCACHE_DIR="$gomodcache" GOPATH_DIRS="$gopath" GENERIC="$generic" awk '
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
  ENVIRON["GENERIC"] == 1 {
    if ($0 ~ /^[a-z][a-z0-9]* +0x[0-9a-f]+(\t[a-z][a-z0-9]* +0x[0-9a-f]+)?$/) {
      gsub(/0x[0-9a-f]+/, "0x0")
    } else {
      gsub(/0x[0-9a-f]+\?/, "0x0?")
    }
  }
  { print }
  ' "$tmp/raw.txt" >"$tmp/out.txt"
  if grep -n -F "${grep_args[@]}" -- "$tmp/out.txt" >&2; then
    echo "The recording above still holds a local path." >&2
    exit 1
  fi
  mkdir -p -- "$script_dir/testdata/$d"
  mv -- "$tmp/out.txt" "$script_dir/testdata/$r.txt"
  echo "Wrote $(wc -l <"$script_dir/testdata/$r.txt") lines to testdata/$r.txt with $("${go_env[@]}" "$go" env GOVERSION)."
done
