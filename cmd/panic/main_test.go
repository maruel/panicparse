// Copyright 2017 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Tests panic scenarios and trusted executable restart behavior.

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"testing"

	"github.com/maruel/panicparse/v2/internal/internaltest"
)

func TestMain(t *testing.T) {
	t.Parallel()
	if !testing.Verbose() {
		stdErr = io.Discard
		t.Cleanup(func() {
			stdErr = os.Stderr
		})
	}
	for name, l := range types {
		if name == "simple" {
			// It's safe.
			l.f()
			continue
		}
		if name == "goroutine_1" || name == "asleep" || name == "goroutine_ancestors" || name == "args_stale" || name == "sigquit" {
			// goroutine_1 panics in a separate goroutine, so it's tricky to catch.
			// asleep will just hang because there are other goroutine.
			// goroutine_ancestors, args_stale and sigquit run the test binary
			// again and exit.
			continue
		}
		if internaltest.NeedsRace(name) {
			if raceEnabled {
				// It's not safe, it'll crash the program in a way that cannot be trapped.
				continue
			}
			// It's safe.
			l.f()
			continue
		}

		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if runtime.GOOS == "windows" && (name == "stdlib_and_module" || name == "unnamed_struct") {
				growStack(32)
			}
			defer func() {
				if err := recover(); err == nil {
					t.Fatal("expected error")
				}
			}()
			l.f()
		})
	}
}

// TestRerunWith verifies that restart uses the executable rather than argv[0],
// and that it exits with 128 plus the signal number when a signal kills the
// restarted process, as a shell reports it.
func TestRerunWith(t *testing.T) {
	t.Parallel()
	// The test binary that a subtest starts, or that rerunWith restarts, has
	// one of these roles.
	switch os.Getenv("PANICPARSE_REEXEC_TEST") {
	case "argv0":
		if os.Getenv("GORACE") == "log_path=stderr halt_on_error=1" {
			fmt.Fprintln(os.Stderr, "trusted restart")
			return
		}
		os.Args[0] = "missing-panicparse-executable"
		rerunWith("GORACE=log_path=stderr halt_on_error=1")
		return
	case "signal":
		rerunWith("PANICPARSE_REEXEC_TEST=kill")
		return
	case "kill":
		p, err := os.FindProcess(os.Getpid())
		if err != nil {
			t.Fatal(err)
		}
		// On Unix, the kernel ends the process with SIGKILL before Kill returns.
		if err := p.Kill(); err != nil {
			t.Fatal(err)
		}
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Run("Argv0", func(t *testing.T) {
		t.Parallel()
		cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestRerunWith$")
		cmd.Env = append(os.Environ(), "PANICPARSE_REEXEC_TEST=argv0", "GORACE=")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("restart failed: %v\n%s", err, out)
		}
		if !bytes.Contains(out, []byte("trusted restart")) {
			t.Fatalf("restarted process did not run: %s", out)
		}
	})
	t.Run("Signal", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" {
			t.Skip("a signal does not end a process on Windows")
		}
		cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestRerunWith$")
		cmd.Env = append(os.Environ(), "PANICPARSE_REEXEC_TEST=signal")
		out, err := cmd.CombinedOutput()
		// SIGKILL is 9 on every Unix.
		if e, ok := errors.AsType[*exec.ExitError](err); !ok || e.ExitCode() != 128+9 {
			t.Fatalf("want exit status 137, got %v\n%s", err, out)
		}
	})
}
