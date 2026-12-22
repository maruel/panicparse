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
	// Captured from go1.27.5 with GORACE=print_full_thread_history=1: a
	// previous access by the main goroutine, then a report that prints the
	// creation of goroutines 12 and 9, which created goroutines 13 and 10.
	races := strings.Join([]string{
		"==================",
		"WARNING: DATA RACE",
		"Read at 0x00000060e1e8 by goroutine 7:",
		"  main.read()",
		"      /gopath/src/probe/main.go:24 +0x28",
		"  main.mainPrev.func1()",
		"      /gopath/src/probe/main.go:65 +0x3d",
		"",
		"Previous write at 0x00000060e1e8 by main goroutine:",
		"  main.write()",
		"      /gopath/src/probe/main.go:21 +0x3a",
		"  main.mainPrev()",
		"      /gopath/src/probe/main.go:68 +0xe6",
		"  main.main()",
		"      /gopath/src/probe/main.go:149 +0x4f5",
		"",
		"Goroutine 7 (running) created at:",
		"  main.mainPrev()",
		"      /gopath/src/probe/main.go:63 +0xdc",
		"  main.main()",
		"      /gopath/src/probe/main.go:149 +0x4f5",
		"==================",
		"==================",
		"WARNING: DATA RACE",
		"Read at 0x00000060e1d8 by goroutine 13:",
		"  main.read()",
		"      /gopath/src/probe/main.go:24 +0x28",
		"  main.nested.func2.1()",
		"      /gopath/src/probe/main.go:79 +0x24",
		"",
		"Previous write at 0x00000060e1d8 by goroutine 10:",
		"  main.write()",
		"      /gopath/src/probe/main.go:21 +0x3a",
		"  main.nested.func1.gowrap1()",
		"      /gopath/src/probe/main.go:75 +0x2e",
		"",
		"Goroutine 13 (running) created at:",
		"  main.nested.func2()",
		"      /gopath/src/probe/main.go:79 +0x24",
		"",
		"Goroutine 10 (finished) created at:",
		"  main.nested.func1()",
		"      /gopath/src/probe/main.go:75 +0x77",
		"",
		"Goroutine 12 (finished) created at:",
		"  main.nested()",
		"      /gopath/src/probe/main.go:78 +0x3a",
		"  main.main()",
		"      /gopath/src/probe/main.go:150 +0x4fa",
		"",
		"Goroutine 9 (finished) created at:",
		"  main.nested()",
		"      /gopath/src/probe/main.go:74 +0x24",
		"  main.main()",
		"      /gopath/src/probe/main.go:150 +0x4fa",
		"==================",
		"Found 2 data race(s)",
		"exit status 66",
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
			want:    "GOTRACEBACK=all\npanic: simple\n\nC1: runningA\n    Emain Fmain.go:80 GmainR()A\n\n",
		},
		{
			name:    "FullPath",
			in:      simple,
			palette: testPalette,
			simil:   stack.AnyValue,
			path:    fullPath,
			// "/" is used even on Windows.
			want: fmt.Sprintf("GOTRACEBACK=all\npanic: simple\n\nC1: runningA\n    Emain F%s:80 GmainR()A\n\n", strings.ReplaceAll(filepath.Join(filepath.Dir(d), "cmd", "panic", "main.go"), "\\", "/")),
		},
		{
			name:    "NoColor",
			in:      simple,
			palette: &Palette{},
			simil:   stack.AnyValue,
			path:    basePath,
			want:    "GOTRACEBACK=all\npanic: simple\n\n1: running\n    main main.go:80 main()\n\n",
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
			want:    "GOTRACEBACK=all\npanic: simple\n\nC1: runningA\n    Emain Fmain.go:80 GmainR()A\n\n",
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
				"    main main.go:80 main()\n\n" +
				"Ye\n" +
				"GOTRACEBACK=all\n" +
				"panic: 42\n\n" +
				"1: running\n" +
				"    main main.go:99   panicint(0x2a)\n" +
				"    main main.go:1052 init.func11()\n" +
				"    main main.go:82   main()\n\n" +
				"Yo\n",
		},
		{
			name:    "Races",
			in:      races,
			palette: &Palette{},
			simil:   stack.AnyPointer,
			path:    basePath,
			want: "7: running [Created by main.mainPrev @ main.go:63] Race read @ 0x0060e1e8\n" +
				"    main main.go:24  read()\n" +
				"    main main.go:65  mainPrev.func1()\n" +
				"\n" +
				"1: Race write @ 0x0060e1e8\n" +
				"    main main.go:21  write()\n" +
				"    main main.go:68  mainPrev()\n" +
				"    main main.go:149 main()\n" +
				"\n" +
				"13: running [Created by main.nested.func2 @ main.go:79] Race read @ 0x0060e1d8\n" +
				"    main main.go:24 read()\n" +
				"    main main.go:79 nested.func2.1()\n" +
				"\n" +
				"10: finished [Created by main.nested.func1 @ main.go:75] Race write @ 0x0060e1d8\n" +
				"    main main.go:21 write()\n" +
				"    main main.go:75 nested.func1.gowrap1()\n" +
				"\n" +
				"12: finished [Created by main.nested @ main.go:78]\n" +
				"\n" +
				"9: finished [Created by main.nested @ main.go:74]\n" +
				"\n" +
				"Found 2 data race(s)\n" +
				"exit status 66\n",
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
