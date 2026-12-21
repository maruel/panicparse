// Copyright 2015 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Tests CLI options, snapshot processing, and consecutive snapshots.

package internal

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/maruel/panicparse/v2/internal/internaltest"
	"github.com/maruel/panicparse/v2/stack"
)

func TestProcess(t *testing.T) {
	t.Parallel()
	d, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	simple := string(internaltest.PanicOutputs()["simple"])
	// Captured from go1.27.5 with GODEBUG=tracebackancestors=2.
	ancestors := strings.Join([]string{
		"panic: boom",
		"",
		"goroutine 9 [running]:",
		"main.c()",
		"\t/gopath/src/probe/main.go:21 +0x2b",
		"created by main.b in goroutine 8",
		"\t/gopath/src/probe/main.go:25 +0x1a",
		"[originating from goroutine 8]:",
		"main.b(...)",
		"\t/gopath/src/probe/main.go:26 +0x1a",
		"created by main.a",
		"\t/gopath/src/probe/main.go:30 +0x1a",
		"[originating from goroutine 7]:",
		"main.a(...)",
		"\t/gopath/src/probe/main.go:31 +0x1a",
		"created by main.main",
		"\t/gopath/src/probe/main.go:44 +0xc5",
		"",
		"goroutine 1 [select (no cases)]:",
		"main.main()",
		"\t/gopath/src/probe/main.go:45 +0xca",
		"",
	}, "\n")
	// Captured from go1.27.5 built with -gcflags=-trimpath=<source file>.
	unknownFile := strings.Join([]string{
		"panic: 42",
		"",
		"goroutine 1 [running]:",
		"main.crash(0x2a)",
		"\t??:4 +0x2c",
		"main.main()",
		"\t??:8 +0x18",
		"",
	}, "\n")
	data := []struct {
		name    string
		in      string
		palette *Palette
		simil   stack.Similarity
		path    pathFormat
		filter  *regexp.Regexp
		match   *regexp.Regexp
		want    string
	}{
		{
			name:    "BasePath",
			in:      simple,
			palette: testPalette,
			simil:   stack.AnyPointer,
			path:    basePath,
			want:    "GOTRACEBACK=all\npanic: simple\n\nC1: runningA\n    Emain Fmain.go:76 GmainR()A\n\n",
		},
		{
			name:    "FullPath",
			in:      simple,
			palette: testPalette,
			simil:   stack.AnyValue,
			path:    fullPath,
			// "/" is used even on Windows.
			want: fmt.Sprintf("GOTRACEBACK=all\npanic: simple\n\nC1: runningA\n    Emain F%s:76 GmainR()A\n\n", strings.ReplaceAll(filepath.Join(filepath.Dir(d), "cmd", "panic", "main.go"), "\\", "/")),
		},
		{
			name:    "NoColor",
			in:      simple,
			palette: &Palette{},
			simil:   stack.AnyValue,
			path:    basePath,
			want:    "GOTRACEBACK=all\npanic: simple\n\n1: running\n    main main.go:76 main()\n\n",
		},
		{
			name:    "Match",
			in:      simple,
			palette: testPalette,
			simil:   stack.AnyValue,
			path:    basePath,
			match:   regexp.MustCompile(`notpresent`),
			want:    "GOTRACEBACK=all\npanic: simple\n\n",
		},
		{
			name:    "Filter",
			in:      simple,
			palette: testPalette,
			simil:   stack.AnyValue,
			path:    basePath,
			filter:  regexp.MustCompile(`notpresent`),
			want:    "GOTRACEBACK=all\npanic: simple\n\nC1: runningA\n    Emain Fmain.go:76 GmainR()A\n\n",
		},
		{
			name:    "Ancestors",
			in:      ancestors,
			palette: &Palette{},
			simil:   stack.AnyPointer,
			path:    basePath,
			want: "panic: boom\n\n" +
				"1: running [Created by main.b in goroutine 8 @ main.go:25]\n" +
				"    main main.go:21 c()\n" +
				"  Originating from goroutine 8 [Created by main.a @ main.go:30]\n" +
				"    main main.go:26 b(...)\n" +
				"  Originating from goroutine 7 [Created by main.main @ main.go:44]\n" +
				"    main main.go:31 a(...)\n" +
				"\n" +
				"1: select (no cases)\n" +
				"    main main.go:45 main()\n" +
				"\n",
		},
		{
			name: "TwoSnapshots",
			in: "Ya\n" + simple +
				"Ye\n" + string(internaltest.PanicOutputs()["int"]) +
				"Yo\n",
			palette: &Palette{},
			simil:   stack.AnyPointer,
			path:    basePath,
			// This is a change detector on cmd/panic/main.go.
			want: "Ya\n" +
				"GOTRACEBACK=all\n" +
				"panic: simple\n\n" +
				"1: running\n" +
				"    main main.go:76 main()\n\n" +
				"Ye\n" +
				"GOTRACEBACK=all\n" +
				"panic: 42\n\n" +
				"1: running\n" +
				"    main main.go:95  panicint(0x2a)\n" +
				"    main main.go:924 init.func10()\n" +
				"    main main.go:78  main()\n\n" +
				"Yo\n",
		},
		{
			name:    "UnknownFileBasePath",
			in:      unknownFile,
			palette: &Palette{},
			simil:   stack.AnyPointer,
			path:    basePath,
			want:    "panic: 42\n\n1: running\n    main ??:4 crash(0x2a)\n    main ??:8 main()\n\n",
		},
		{
			name:    "UnknownFileFullPath",
			in:      unknownFile,
			palette: &Palette{},
			simil:   stack.AnyPointer,
			path:    fullPath,
			want:    "panic: 42\n\n1: running\n    main ??:4 crash(0x2a)\n    main ??:8 main()\n\n",
		},
	}
	for i, line := range data {
		t.Run(fmt.Sprintf("%d-%s", i, line.name), func(t *testing.T) {
			t.Parallel()
			out := bytes.Buffer{}
			r := strings.NewReader(line.in)
			if err := process(r, &out, line.palette, line.simil, line.path, false, true, "", line.filter, line.match); err != nil {
				t.Fatal(err)
			}
			compareString(t, line.want, out.String())
		})
	}
}

func TestMainFn(t *testing.T) {
	t.Parallel()
	// It doesn't do anything since stdin is closed.
	if err := Main(); err != nil {
		t.Fatal(err)
	}
}

//

func TestMain(m *testing.M) {
	flag.Parse()
	if !testing.Verbose() {
		log.SetOutput(io.Discard)
	}
	// Set the environment variable so the stack doesn't include the info header.
	if err := os.Setenv("GOTRACEBACK", "all"); err != nil {
		log.Fatal(err)
	}
	os.Exit(m.Run())
}

func compareString(t *testing.T, want, got string) {
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("Mismatch (-want +got):\n%s", diff)
	}
}
