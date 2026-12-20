# Pending panicparse release notes

- Building now requires Go 1.27.5 or later.
- `pp` prints a blank line after each goroutine or bucket.
- `stack.DefaultOpts` sets `LocalGOROOT` from `go/build.Default.GOROOT` instead
  of `runtime.GOROOT()`. Set `Opts.LocalGOROOT` when the standard library
  sources are elsewhere.
- Standard library frames are recognized when the Go toolchain was downloaded
  into the module cache.
- Source analysis supports the generic methods added in Go 1.27.
- `Args.Processed` and the `pp` output decode more arguments from the sources:
  - A value receiver is the first argument, e.g. `crashy.die(crashy{}, 42)`.
  - A variadic argument is a slice instead of one element per value.
  - Zero-size arguments are kept, e.g. `struct{}{}` and `[0]int{}`.
  - Channel, map, func, byte, rune and uintptr arguments no longer shift the
    following ones.
  - A partly elided aggregate ends with `...`, e.g. `T{...}`.
