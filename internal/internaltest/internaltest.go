// Copyright 2020 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Compile and run panic fixtures and retrieve recorded goroutine snapshots.

// Package internaltest builds the panic fixtures used by integration tests.
package internaltest

import (
	"bytes"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

// PanicwebOutput returns the output of panicweb with inlining disabled.
//
// The function panics if any internal error occurs.
func PanicwebOutput() []byte {
	return bytes.Clone(panicwebOutput())
}

// PanicOutputs returns the output of every subcommand of panic but "race",
// keyed by subcommand.
//
// panic is built with inlining disabled and without the race detector; in
// particular "asleep" doesn't work with it.
//
// The function panics if any internal error occurs.
func PanicOutputs() map[string][]byte {
	o := panicOutputs()
	out := make(map[string][]byte, len(o))
	for k, v := range o {
		out[k] = bytes.Clone(v)
	}
	return out
}

// PanicRaceOutput returns the output of 'panic race', with panic built with
// inlining disabled and the race detector.
//
// It returns the compile error of the -race build, e.g. when the race detector
// is unavailable on the platform or without cgo. It panics if any other
// internal error occurs.
func PanicRaceOutput() ([]byte, error) {
	b, err := panicRaceOutput()
	return bytes.Clone(b), err
}

// StaticPanicwebOutput returns a recorded panicweb goroutine dump for use in
// benchmarks.
//
// capture.sh panicweb records it.
func StaticPanicwebOutput() []byte {
	return []byte(staticPanicweb)
}

// StaticPanicRaceOutput returns a recorded 'panic race' output.
//
// capture.sh race records it.
func StaticPanicRaceOutput() []byte {
	return []byte(staticPanicRace)
}

// Compile compiles the package in into the executable exe from directory cwd,
// with optimization and inlining disabled.
func Compile(in, exe, cwd string, race bool) error {
	// Disable optimization (-N) and inlining (-l) otherwise the inlining varies
	// between local execution and remote execution. This can be observed as
	// Elided being true without any argument.
	args := []string{"build", "-o", exe, "-gcflags", "-N -l"}
	if race {
		args = append(args, "-race")
	}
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
	//go:embed testdata/panicweb.txt
	staticPanicweb string
	//go:embed testdata/panic_race.txt
	staticPanicRace string

	panicwebOutput = sync.OnceValue(func() []byte {
		p := mustBuild("panicweb")
		defer mustRemove(p)
		return execRun(p)
	})

	panicOutputs = sync.OnceValue(func() map[string][]byte {
		p := mustBuild("panic")
		defer mustRemove(p)
		out := map[string][]byte{}
		for cmd := range strings.SplitSeq(strings.TrimSpace(string(execRun(p, "dump_commands"))), "\n") {
			if cmd == "race" {
				continue
			}
			if out[cmd] = execRun(p, cmd); len(out[cmd]) == 0 {
				panic("no output for " + cmd)
			}
		}
		return out
	})

	panicRaceOutput = sync.OnceValues(func() ([]byte, error) {
		p, err := build("panic", true)
		if err != nil {
			return nil, err
		}
		defer mustRemove(p)
		out := execRun(p, "race")
		if len(out) == 0 {
			panic("no output for race")
		}
		return out, nil
	})
)

// build builds the command tool to a temporary file and returns the path to
// it, or the compile error. It panics on any other error.
func build(tool string, race bool) (string, error) {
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
	if err = Compile("github.com/maruel/panicparse/v2/cmd/"+tool, p, "", race); err != nil {
		_ = os.Remove(p)
		return "", err
	}
	return p, nil
}

// mustBuild builds the command tool without the race detector.
func mustBuild(tool string) string {
	p, err := build(tool, false)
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
// design.
func execRun(cmd ...string) []byte {
	// The helper API has no caller context and waits for the fixture.
	c := exec.Command(cmd[0], cmd[1:]...) //nolint:noctx // Synchronous fixture helper.
	c.Env = append(os.Environ(), "GOTRACEBACK=all")
	out, _ := c.CombinedOutput()
	return out
}
