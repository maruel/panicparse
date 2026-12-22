// Copyright 2020 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Compile and run panic fixtures and retrieve recorded goroutine snapshots.

// Package internaltest builds the panic fixtures used by integration tests.
package internaltest

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"iter"
	"os"
	"os/exec"
	"path"
	"runtime"
	"slices"
	"strings"
	"sync"
)

// PanicwebOutput returns the output of panicweb with inlining disabled.
//
// The function panics if any internal error occurs.
func PanicwebOutput() []byte {
	return bytes.Clone(panicwebOutput())
}

// PanicOutputs returns the output of every subcommand of panic that does not
// need the race detector, keyed by subcommand.
//
// panic is built with inlining disabled and without the race detector; in
// particular "asleep" doesn't work with it.
//
// The function panics if any internal error occurs.
func PanicOutputs() map[string][]byte {
	return clone(panicOutputs())
}

// PanicRaceOutputs returns the output of every subcommand of panic that needs
// the race detector, keyed by subcommand. panic is built with inlining
// disabled and the race detector.
//
// It returns the compile error of the -race build, e.g. when the race detector
// is unavailable on the platform or without cgo. It panics if any other
// internal error occurs.
func PanicRaceOutputs() (map[string][]byte, error) {
	o, err := panicRaceOutputs()
	if err != nil {
		return nil, err
	}
	return clone(o), nil
}

// PanicTrimpathOutputs returns the output of every subcommand of panic that
// capture.sh records in the trimpath flavor, keyed by subcommand. panic is
// built with inlining disabled and -trimpath.
//
// The function panics if any internal error occurs.
func PanicTrimpathOutputs() map[string][]byte {
	return clone(panicTrimpathOutputs())
}

// NeedsRace reports whether the subcommand cmd of panic needs the race
// detector: it is "race" or starts with "race_".
func NeedsRace(cmd string) bool {
	return cmd == "race" || strings.HasPrefix(cmd, "race_")
}

// Recording returns the recording of scenario in dir, the directory
// <goos>_<goarch>[_<flavor>] that capture.sh writes, e.g.
// Recording("linux_amd64_race", "race").
//
// It panics when capture.sh does not record this pair.
func Recording(dir, scenario string) []byte {
	b, err := recordings.ReadFile("testdata/" + dir + "/" + scenario + ".txt")
	if err != nil {
		panic(err)
	}
	return b
}

// Recordings returns the directory and the scenario of each recording, as
// [Recording] takes them.
func Recordings() iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		files, err := fs.Glob(recordings, "testdata/*/*.txt")
		if err != nil {
			panic(err)
		}
		for _, f := range files {
			dir, file := path.Split(strings.TrimPrefix(f, "testdata/"))
			if !yield(strings.TrimSuffix(dir, "/"), strings.TrimSuffix(file, ".txt")) {
				return
			}
		}
	}
}

// Compile compiles the package in into the executable exe from directory cwd,
// with optimization and inlining disabled and the go build flags flags, e.g.
// "-race".
func Compile(in, exe, cwd string, flags ...string) error {
	// Disable optimization (-N) and inlining (-l) otherwise the inlining varies
	// between local execution and remote execution. This can be observed as
	// Elided being true without any argument.
	args := append([]string{"build", "-o", exe, "-gcflags", "-N -l"}, flags...)
	// The helper API has no caller context and waits for compilation.
	c := exec.Command("go", append(args, in)...) //nolint:noctx // Synchronous fixture helper.
	c.Dir = cwd
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("compile failure: %w\n%s", err, out)
	}
	return nil
}

//

var (
	//go:embed testdata
	recordings embed.FS

	panicwebOutput = sync.OnceValue(func() []byte {
		p := mustBuild("panicweb")
		defer mustRemove(p)
		return execRun(p)
	})

	panicOutputs = sync.OnceValue(func() map[string][]byte {
		p := mustBuild("panic")
		defer mustRemove(p)
		return runPanic(p, panicCommands(p, false))
	})

	panicRaceOutputs = sync.OnceValues(func() (map[string][]byte, error) {
		p, err := build("panic", "-race")
		if err != nil {
			return nil, err
		}
		defer mustRemove(p)
		return runPanic(p, panicCommands(p, true)), nil
	})

	panicTrimpathOutputs = sync.OnceValue(func() map[string][]byte {
		// The recordings of every platform, <goos>_<goarch>_trimpath.
		var cmds []string
		for dir, scenario := range Recordings() {
			if strings.HasSuffix(dir, "_trimpath") && !slices.Contains(cmds, scenario) {
				cmds = append(cmds, scenario)
			}
		}
		p := mustBuild("panic", "-trimpath")
		defer mustRemove(p)
		return runPanic(p, cmds)
	})
)

// panicCommands returns the subcommands of the panic executable p that need
// the race detector when race is set, or the other ones.
func panicCommands(p string, race bool) []string {
	var cmds []string
	for cmd := range strings.SplitSeq(strings.TrimSpace(string(execRun(p, "dump_commands"))), "\n") {
		if NeedsRace(cmd) == race {
			cmds = append(cmds, cmd)
		}
	}
	return cmds
}

// runPanic runs the subcommands cmds of the panic executable p and returns
// their outputs.
func runPanic(p string, cmds []string) map[string][]byte {
	out := make(map[string][]byte, len(cmds))
	for _, cmd := range cmds {
		if out[cmd] = execRun(p, cmd); len(out[cmd]) == 0 {
			panic("no output for " + cmd)
		}
	}
	return out
}

// clone returns a copy of m and of its values.
func clone(m map[string][]byte) map[string][]byte {
	out := make(map[string][]byte, len(m))
	for k, v := range m {
		out[k] = bytes.Clone(v)
	}
	return out
}

// build builds the command tool with the go build flags to a temporary
// file and returns the path to it, or the compile error. It panics on any other
// error.
func build(tool string, flags ...string) (string, error) {
	s := "panicparse*"
	if runtime.GOOS == "windows" {
		s = "panicparse*.exe"
	}
	f, err := os.CreateTemp("", s)
	if err != nil {
		panic(err)
	}
	p := f.Name()
	if err = f.Close(); err != nil {
		panic(err)
	}
	if err = Compile("github.com/maruel/panicparse/v2/cmd/"+tool, p, "", flags...); err != nil {
		_ = os.Remove(p)
		return "", err
	}
	return p, nil
}

// mustBuild is build that panics on a compile error.
func mustBuild(tool string, flags ...string) string {
	p, err := build(tool, flags...)
	if err != nil {
		panic(err)
	}
	return p
}

func mustRemove(p string) {
	if err := os.Remove(p); err != nil {
		panic(err)
	}
}

// execRun runs a command and returns the combined output.
//
// It ignores the exit code, since it's meant to run panic, which crashes by
// design. A binary built with the race detector exits without the second that
// the race detector otherwise sleeps, e.g. after "panic dump_commands"; a
// subcommand that sets GORACE overrides it.
func execRun(cmd ...string) []byte {
	// The helper API has no caller context and waits for the fixture.
	c := exec.Command(cmd[0], cmd[1:]...) //nolint:noctx // Synchronous fixture helper.
	c.Env = append(os.Environ(), "GOTRACEBACK=all", "GORACE=atexit_sleep_ms=0")
	out, _ := c.CombinedOutput()
	return out
}
