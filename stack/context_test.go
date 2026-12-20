// Copyright 2018 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Tests snapshot scanning, module paths, source roots, and panic integration.

package stack

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"go/build"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/maruel/panicparse/v2/internal/internaltest"
)

func TestScanSnapshotErr(t *testing.T) {
	t.Parallel()
	data := []*Opts{
		nil,
		{LocalGOROOT: "\\"},
		{LocalGOPATHs: []string{"\\"}},
	}
	for _, opts := range data {
		if _, _, err := ScanSnapshot(&bytes.Buffer{}, io.Discard, opts); err == nil {
			t.Fatal("expected error")
		}
	}
}

func TestScanSnapshotSynthetic(t *testing.T) {
	t.Parallel()
	data := []struct {
		name   string
		in     []string
		prefix string
		suffix string
		err    error
		want   []*Goroutine
	}{
		{
			name: "Nothing",
			err:  io.EOF,
		},
		{
			name:   "NothingEmpty",
			in:     make([]string, 111),
			prefix: strings.Repeat("\n", 110),
			err:    io.EOF,
		},
		{
			name:   "NothingLong",
			in:     []string{strings.Repeat("a", bufio.MaxScanTokenSize+10)},
			prefix: strings.Repeat("a", bufio.MaxScanTokenSize+10),
			err:    io.EOF,
		},

		// One call from main, one from stdlib, one from third party.
		// Create a long first line that will be ignored. It is to guard against
		// https://github.com/maruel/panicparse/issues/17.
		{
			name: "long,main,stdlib,third",
			in: []string{
				strings.Repeat("a", bufio.MaxScanTokenSize+1),
				"panic: reflect.Set: value of type",
				"",
				"goroutine 1 [running]:",
				"github.com/cockroachdb/cockroach/storage/engine._Cfunc_DBIterSeek()",
				" ??:0 +0x6d",
				"gopkg.in/yaml%2ev2.handleErr(0x433b20)",
				"\t/gopath/src/gopkg.in/yaml.v2/yaml.go:153 +0xc6",
				"reflect.Value.assignTo(0x570860, 0x803f3e0, 0x15)",
				"\t/goroot/src/reflect/value.go:2125 +0x368",
				"main.main()",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:428 +0x27",
				"",
			},
			prefix: strings.Repeat("a", bufio.MaxScanTokenSize+1) + "\npanic: reflect.Set: value of type\n\n",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall(
								"github.com/cockroachdb/cockroach/storage/engine._Cfunc_DBIterSeek",
								Args{}, "??", 0),
							newCall(
								"gopkg.in/yaml%2ev2.handleErr",
								Args{Values: []Arg{{Value: 0x433b20, IsPtr: true}}},
								"/gopath/src/gopkg.in/yaml.v2/yaml.go",
								153),
							newCall(
								"reflect.Value.assignTo",
								Args{Values: []Arg{{Value: 0x570860, IsPtr: true}, {Value: 0x803f3e0, IsPtr: true}, {Value: 0x15}}},
								"/goroot/src/reflect/value.go",
								2125),
							newCall(
								"main.main",
								Args{},
								"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
								428),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "LongWait",
			in: []string{
				"panic: bleh",
				"",
				"goroutine 1 [chan send, 100 minutes]:",
				"gopkg.in/yaml%2ev2.handleErr(0x433b20)",
				"\t/gopath/src/gopkg.in/yaml.v2/yaml.go:153 +0xc6",
				"",
				"goroutine 2 [chan send, locked to thread]:",
				"gopkg.in/yaml%2ev2.handleErr(0x8033b21)",
				"\t/gopath/src/gopkg.in/yaml.v2/yaml.go:153 +0xc6",
				"",
				"goroutine 3 [chan send, 101 minutes, locked to thread]:",
				"gopkg.in/yaml%2ev2.handleErr(0x8033b22)",
				"\t/gopath/src/gopkg.in/yaml.v2/yaml.go:153 +0xc6",
				"",
			},
			prefix: "panic: bleh\n\n",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State:    "chan send",
					SleepMin: 100,
					SleepMax: 100,
					Stack: Stack{
						Calls: []Call{
							newCall(
								"gopkg.in/yaml%2ev2.handleErr",
								Args{Values: []Arg{{Value: 0x433b20, IsPtr: true}}},
								"/gopath/src/gopkg.in/yaml.v2/yaml.go",
								153),
						},
					},
					ID:    1,
					First: true,
				},
				{
					State:  "chan send",
					Locked: true,
					Stack: Stack{
						Calls: []Call{
							newCall(
								"gopkg.in/yaml%2ev2.handleErr",
								Args{Values: []Arg{{Value: 0x8033b21, Name: "#1", IsPtr: true}}},
								"/gopath/src/gopkg.in/yaml.v2/yaml.go",
								153),
						},
					},
					ID: 2,
				},
				{
					State:    "chan send",
					SleepMin: 101,
					SleepMax: 101,
					Stack: Stack{
						Calls: []Call{
							newCall(
								"gopkg.in/yaml%2ev2.handleErr",
								Args{Values: []Arg{{Value: 0x8033b22, Name: "#2", IsPtr: true}}},
								"/gopath/src/gopkg.in/yaml.v2/yaml.go",
								153),
						},
					},
					Locked: true,
					ID:     3,
				},
			},
		},

		{
			name: "Labels",
			in: []string{
				"panic: ooh",
				"",
				"goroutine 1 [running] {: , key: value, \"a b\": \"c}:\\\"\\\\\\n\\x00\\xff\\u00e9\\U0001f600\"}:",
				"main.main()",
				"\t/gopath/src/foo/main.go:7 +0x25",
				"",
			},
			prefix: "panic: ooh\n\n",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall("main.main", Args{}, "/gopath/src/foo/main.go", 7),
						},
					},
					ID:     1,
					Labels: []Label{{}, {Key: "key", Value: "value"}, {Key: "a b", Value: "c}:\"\\\n\x00\xffé😀"}},
					First:  true,
				},
			},
		},
		{
			name: "LabelsSystem",
			in: []string{
				"goroutine 1 gp=0xc000002380 m=0 mp=0x5965c0 [sleep, 5 minutes, locked to thread] {a: b}:",
				"main.main()",
				"\t/gopath/src/foo/main.go:7 +0x25",
				"",
			},
			err: io.EOF,
			want: []*Goroutine{
				{
					State:    "sleep",
					SleepMin: 5,
					SleepMax: 5,
					Locked:   true,
					Stack: Stack{
						Calls: []Call{
							newCall("main.main", Args{}, "/gopath/src/foo/main.go", 7),
						},
					},
					ID:     1,
					Labels: []Label{{Key: "a", Value: "b"}},
					First:  true,
				},
			},
		},
		{
			name: "Labels126",
			in: []string{
				"goroutine 1 [sleep, 5 minutes labels:{\"\": \"\", \"brack]et\": \"{x: y}\"}]:",
				"main.main()",
				"\t/gopath/src/foo/main.go:7 +0x25",
				"",
			},
			err: io.EOF,
			want: []*Goroutine{
				{
					State:    "sleep",
					SleepMin: 5,
					SleepMax: 5,
					Stack: Stack{
						Calls: []Call{
							newCall("main.main", Args{}, "/gopath/src/foo/main.go", 7),
						},
					},
					ID:     1,
					Labels: []Label{{}, {Key: "brack]et", Value: "{x: y}"}},
					First:  true,
				},
			},
		},
		{
			// A malformed label set makes the line not a goroutine header.
			name: "LabelsMalformed",
			in: []string{
				"goroutine 1 [running] {}:",
				"goroutine 1 [running] {a b}:",
				"goroutine 1 [running] {a: b,}:",
				"goroutine 1 [running] {a: b, }:",
				"goroutine 1 [running] {a:b}:",
				"goroutine 1 [running] {\"a: b}:",
				"goroutine 1 [running] {\"\\q\": b}:",
				"goroutine 1 [running] {a: b} {c: d}:",
				"goroutine 1 [running] {a-b: c}:",
				"goroutine 1 [running labels:{a: b}]:",
				"goroutine 1 [running labels:{\"a\": \"b\"}] {a: b}:",
				"goroutine 1 [running labels:{}]:",
				"",
			},
			prefix: "goroutine 1 [running] {}:\n" +
				"goroutine 1 [running] {a b}:\n" +
				"goroutine 1 [running] {a: b,}:\n" +
				"goroutine 1 [running] {a: b, }:\n" +
				"goroutine 1 [running] {a:b}:\n" +
				"goroutine 1 [running] {\"a: b}:\n" +
				"goroutine 1 [running] {\"\\q\": b}:\n" +
				"goroutine 1 [running] {a: b} {c: d}:\n" +
				"goroutine 1 [running] {a-b: c}:\n" +
				"goroutine 1 [running labels:{a: b}]:\n" +
				"goroutine 1 [running labels:{\"a\": \"b\"}] {a: b}:\n" +
				"goroutine 1 [running labels:{}]:\n",
			err: io.EOF,
		},

		{
			name: "Assembly",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 16 [garbage collection]:",
				"runtime.switchtoM()",
				"\t/goroot/src/runtime/asm_amd64.s:198 fp=0xc20cfb80d8 sp=0xc20cfb80d0 pc=0x5007be",
				"",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State: "garbage collection",
					Stack: Stack{
						Calls: []Call{
							newCall(
								"runtime.switchtoM",
								Args{},
								"/goroot/src/runtime/asm_amd64.s",
								198),
						},
					},
					ID:    16,
					First: true,
				},
			},
		},

		{
			name: "LineErr",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 1 [running]:",
				"github.com/maruel/panicparse/stack/stack.recurseType()",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:12345678901234567890",
				"",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			suffix: "\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:12345678901234567890\n",
			err:    errors.New("failed to parse int on line: \"/gopath/src/github.com/maruel/panicparse/stack/stack.go:12345678901234567890\""),
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall("github.com/maruel/panicparse/stack/stack.recurseType", Args{}, "", 0),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "CreatedErr",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 1 [running]:",
				"github.com/maruel/panicparse/stack/stack.recurseType()",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:1",
				"created by testing.RunTests",
				"\t/goroot/src/testing/testing.go:123456789012345678901 +0xa8b",
				"",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			suffix: "\t/goroot/src/testing/testing.go:123456789012345678901 +0xa8b\n",
			err:    errors.New("failed to parse int on line: \"/goroot/src/testing/testing.go:123456789012345678901 +0xa8b\""),
			want: []*Goroutine{
				{
					State:     "running",
					CreatedBy: Stack{Calls: []Call{newCall("testing.RunTests", Args{}, "", 0)}},
					Stack: Stack{
						Calls: []Call{
							newCall(
								"github.com/maruel/panicparse/stack/stack.recurseType",
								Args{},
								"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
								1),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "ValueErr",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 1 [running]:",
				"github.com/maruel/panicparse/stack/stack.recurseType(123456789012345678901)",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:9",
				"",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			suffix: "github.com/maruel/panicparse/stack/stack.recurseType(123456789012345678901)\n" +
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:9\n",
			err: errors.New("failed to parse int on line: \"github.com/maruel/panicparse/stack/stack.recurseType(123456789012345678901)\""),
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall("github.com/maruel/panicparse/stack/stack.recurseType", Args{}, "", 0),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "MaxNestingDepth",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 1 [running]:",
				"github.com/maruel/panicparse/stack/stack.recurseType({{{{{...}}}}})",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:9",
				"",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall(
								"github.com/maruel/panicparse/stack/stack.recurseType",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{
										Values: []Arg{{IsAggregate: true, Fields: Args{
											Values: []Arg{{IsAggregate: true, Fields: Args{
												Values: []Arg{{IsAggregate: true, Fields: Args{
													Values: []Arg{{IsAggregate: true, Fields: Args{
														Elided: true,
													}}},
												}}},
											}}},
										}}},
									}}},
								},
								"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
								9),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "MaxNestingDepthExceededErr",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 1 [running]:",
				"github.com/maruel/panicparse/stack/stack.recurseType({{{{{{...}}}}}})",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:9",
				"",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			suffix: "github.com/maruel/panicparse/stack/stack.recurseType({{{{{{...}}}}}})\n" +
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:9\n",
			err: errors.New("nested aggregate-typed arguments exceeded depth limit on line: \"github.com/maruel/panicparse/stack/stack.recurseType({{{{{{...}}}}}})\""),
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall("github.com/maruel/panicparse/stack/stack.recurseType", Args{}, "", 0),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "UnmatchedOpeningCurlyBracketErr",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 1 [running]:",
				"github.com/maruel/panicparse/stack/stack.recurseType({{{{{...}}}})",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:9",
				"",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			suffix: "github.com/maruel/panicparse/stack/stack.recurseType({{{{{...}}}})\n" +
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:9\n",
			err: errors.New("unmatched opening curly bracket on line: \"github.com/maruel/panicparse/stack/stack.recurseType({{{{{...}}}})\""),
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall("github.com/maruel/panicparse/stack/stack.recurseType", Args{}, "", 0),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "UnmatchedClosingCurlyBracketErr",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 1 [running]:",
				"github.com/maruel/panicparse/stack/stack.recurseType({{{{...}}}}})",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:9",
				"",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			suffix: "github.com/maruel/panicparse/stack/stack.recurseType({{{{...}}}}})\n" +
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:9\n",
			err: errors.New("unmatched closing curly bracket on line: \"github.com/maruel/panicparse/stack/stack.recurseType({{{{...}}}}})\""),
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall("github.com/maruel/panicparse/stack/stack.recurseType", Args{}, "", 0),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "InconsistentIndent",
			in: []string{
				"  goroutine 1 [running]:",
				"  github.com/maruel/panicparse/stack/stack.recurseType()",
				" \t/gopath/src/github.com/maruel/panicparse/stack/stack.go:1",
				"",
			},
			suffix: " \t/gopath/src/github.com/maruel/panicparse/stack/stack.go:1\n",
			err:    errors.New(`inconsistent indentation: " \t/gopath/src/github.com/maruel/panicparse/stack/stack.go:1", expected "  "`),
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall("github.com/maruel/panicparse/stack/stack.recurseType", Args{}, "", 0),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "OrderErr",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 16 [garbage collection]:",
				"\t/gopath/src/gopkg.in/yaml.v2/yaml.go:153 +0xc6",
				"runtime.switchtoM()",
				"\t/goroot/src/runtime/asm_amd64.s:198 fp=0xc20cfb80d8 sp=0xc20cfb80d0 pc=0x5007be",
				"",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			suffix: "\t/gopath/src/gopkg.in/yaml.v2/yaml.go:153 +0xc6\n" +
				"runtime.switchtoM()\n" +
				"\t/goroot/src/runtime/asm_amd64.s:198 fp=0xc20cfb80d8 sp=0xc20cfb80d0 pc=0x5007be\n",
			err: errors.New("expected a function after a goroutine header, got: \"/gopath/src/gopkg.in/yaml.v2/yaml.go:153 +0xc6\""),
			want: []*Goroutine{
				{
					State: "garbage collection",
					ID:    16,
					First: true,
				},
			},
		},

		{
			name: "Elided",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 16 [garbage collection]:",
				"github.com/maruel/panicparse/stack/stack.recurseType(0x9a3ec70, 0x8062580, 0x9a3e818, 0x50a820, 0x803a8a0)",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:53 +0x845 fp=0xc20cfc66d8 sp=0xc20cfc6470 pc=0x5007be",
				"...5 frames elided...",
				"created by testing.RunTests",
				"\t/goroot/src/testing/testing.go:555 +0xa8b",
				"",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State: "garbage collection",
					CreatedBy: Stack{
						Calls: []Call{
							newCall(
								"testing.RunTests",
								Args{},
								"/goroot/src/testing/testing.go",
								555),
						},
					},
					Stack: Stack{
						Calls: []Call{
							newCall(
								"github.com/maruel/panicparse/stack/stack.recurseType",
								Args{
									Values: []Arg{
										{Value: 0x9a3ec70, IsPtr: true},
										{Value: 0x8062580, IsPtr: true},
										{Value: 0x9a3e818, IsPtr: true},
										{Value: 0x50a820, IsPtr: true},
										{Value: 0x803a8a0, IsPtr: true},
									},
								},
								"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
								53),
						},
						Elided: true,
					},
					ID:    16,
					First: true,
				},
			},
		},

		// The runtime prints this marker only after the frames of an ancestor.
		{
			name: "AdditionalFramesElidedInStack",
			in: []string{
				"goroutine 1 [running]:",
				"main.f()",
				"\t/gopath/src/probe/main.go:10 +0x1d",
				"...additional frames elided...",
				"main.main()",
				"\t/gopath/src/probe/main.go:20 +0x1d",
				"",
			},
			suffix: "...additional frames elided...\nmain.main()\n\t/gopath/src/probe/main.go:20 +0x1d\n",
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{newCall("main.f", Args{}, "/gopath/src/probe/main.go", 10)},
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "Syscall",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 5 [syscall]:",
				"runtime.notetsleepg(0x918100, 0xffffffffffffffff, 0x1)",
				"\t/goroot/src/runtime/lock_futex.go:201 +0x52 fp=0xc208018f68 sp=0xc208018f40 pc=0x5007be",
				"runtime.signal_recv(0x0)",
				"\t/goroot/src/runtime/sigqueue.go:109 +0x135 fp=0xc208018fa0 sp=0xc208018f68 pc=0x5007be",
				"os/signal.loop()",
				"\t/goroot/src/os/signal/signal_unix.go:21 +0x1f fp=0xc208018fe0 sp=0xc208018fa0 pc=0x5007be",
				"runtime.goexit()",
				"\t/goroot/src/runtime/asm_amd64.s:2232 +0x1 fp=0xc208018fe8 sp=0xc208018fe0 pc=0x5007be",
				"created by os/signal.init·1",
				"\t/goroot/src/os/signal/signal_unix.go:27 +0x35",
				"",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State: "syscall",
					CreatedBy: Stack{
						Calls: []Call{
							newCall(
								"os/signal.init·1",
								Args{},
								"/goroot/src/os/signal/signal_unix.go",
								27),
						},
					},
					Stack: Stack{
						Calls: []Call{
							newCall(
								"runtime.notetsleepg",
								Args{
									Values: []Arg{
										{Value: 0x918100, IsPtr: true},
										{Value: 0xffffffffffffffff},
										{Value: 0x1},
									},
								},
								"/goroot/src/runtime/lock_futex.go",
								201),
							newCall(
								"runtime.signal_recv",
								Args{Values: []Arg{{}}},
								"/goroot/src/runtime/sigqueue.go",
								109),
							newCall(
								"os/signal.loop",
								Args{},
								"/goroot/src/os/signal/signal_unix.go",
								21),
							newCall(
								"runtime.goexit",
								Args{},
								"/goroot/src/runtime/asm_amd64.s",
								2232),
						},
					},
					ID:    5,
					First: true,
				},
			},
		},

		// Captured from a cgo program crashing in C with a cgo traceback and no
		// symbolizer registered with runtime.SetCgoTraceback.
		{
			name: "CgoNoSymbolizer",
			in: []string{
				"SIGSEGV: segmentation violation",
				"PC=0x485c3e m=0 sigcode=1 addr=0x0",
				"signal arrived during cgo execution",
				"",
				"goroutine 1 gp=0x1e3b459581e0 m=0 mp=0x5597a0 [syscall]:",
				"non-Go function at pc=0x485981",
				"non-Go function at pc=0x485a47",
				"non-Go function at pc=0x486245",
				"non-Go function at pc=0x78aff7a95d6f",
				"non-Go function at pc=0x485c3e",
				"non-Go function at pc=0x485c5b",
				"non-Go function at pc=0x485874",
				"non-Go function at pc=0x47e043",
				"runtime.cgocall(0x48584b, 0x1e3b459fbe88)",
				"\t/goroot/src/runtime/cgocall.go:167 +0x4b fp=0x1e3b459fbe60 sp=0x1e3b459fbe28 pc=0x4777ab",
				"main._Cfunc_crashC(0x1)",
				"\t_cgo_gotypes.go:82 +0x45 fp=0x1e3b459fbe88 sp=0x1e3b459fbe60 pc=0x485425",
				"main.main()",
				"\t/src/cgprobe/main.go:38 +0xe7 fp=0x1e3b459fbeb8 sp=0x1e3b459fbe88 pc=0x4855c7",
				"runtime.main()",
				"\t/goroot/src/runtime/proc.go:302 +0x427 fp=0x1e3b459fbfe0 sp=0x1e3b459fbeb8 pc=0x447b27",
				"runtime.goexit({})",
				"\t/goroot/src/runtime/asm_amd64.s:1264 +0x1 fp=0x1e3b459fbfe8 sp=0x1e3b459fbfe0 pc=0x47e2a1",
				"",
			},
			prefix: "SIGSEGV: segmentation violation\nPC=0x485c3e m=0 sigcode=1 addr=0x0\nsignal arrived during cgo execution\n\n",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State: "syscall",
					Stack: Stack{
						Calls: []Call{
							{PC: 0x485981},
							{PC: 0x485a47},
							{PC: 0x486245},
							{PC: 0x78aff7a95d6f},
							{PC: 0x485c3e},
							{PC: 0x485c5b},
							{PC: 0x485874},
							{PC: 0x47e043},
							newCall("runtime.cgocall", Args{Values: []Arg{{Value: 0x48584b, IsPtr: true}, ptr64(0x1e3b459fbe88, "")}}, "/goroot/src/runtime/cgocall.go", 167),
							newCall("main._Cfunc_crashC", Args{Values: []Arg{{Value: 1}}}, "_cgo_gotypes.go", 82),
							newCall("main.main", Args{}, "/src/cgprobe/main.go", 38),
							newCall("runtime.main", Args{}, "/goroot/src/runtime/proc.go", 302),
							newCall("runtime.goexit", Args{Values: []Arg{{IsAggregate: true}}}, "/goroot/src/runtime/asm_amd64.s", 1264),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		// Captured from a goroutine blocked in a Go function called from C, with
		// a cgo context and traceback and no symbolizer.
		{
			name: "CgoNoSymbolizerCallback",
			in: []string{
				"goroutine 7 [sleep, locked to thread]:",
				"time.Sleep(0x174876e800)",
				"\t/goroot/src/runtime/time.go:368 +0x165",
				"main.goBlock(...)",
				"\t/src/cgprobe/main.go:32",
				"non-Go function at pc=0x485ce7",
				"non-Go function at pc=0x48615e",
				"non-Go function at pc=0x485a29",
				"non-Go function at pc=0x485f9e",
				"non-Go function at pc=0x485faa",
				"non-Go function at pc=0x485b0b",
				"non-Go function at pc=0x47e043",
				"main._Cfunc_callBlock()",
				"\t_cgo_gotypes.go:62 +0x3a",
				"created by main.main in goroutine 1",
				"\t/src/cgprobe/main.go:59 +0x1d9",
				"",
			},
			err: io.EOF,
			want: []*Goroutine{
				{
					State:  "sleep",
					Locked: true,
					CreatedBy: Stack{
						Calls: []Call{newCall("main.main", Args{}, "/src/cgprobe/main.go", 59)},
					},
					Stack: Stack{
						Calls: []Call{
							newCall("time.Sleep", Args{Values: []Arg{ptr64(0x174876e800, "")}}, "/goroot/src/runtime/time.go", 368),
							newCall("main.goBlock", Args{Elided: true}, "/src/cgprobe/main.go", 32),
							{PC: 0x485ce7},
							{PC: 0x48615e},
							{PC: 0x485a29},
							{PC: 0x485f9e},
							{PC: 0x485faa},
							{PC: 0x485b0b},
							{PC: 0x47e043},
							newCall("main._Cfunc_callBlock", Args{}, "_cgo_gotypes.go", 62),
						},
					},
					ID:        7,
					CreatorID: 1,
					First:     true,
				},
			},
		},

		// Captured from a cgo program crashing in C called from Go called from C,
		// with a cgo context, traceback and a symbolizer that returns some names
		// with parentheses, as the runtime asks a symbolizer to.
		{
			name: "CgoSymbolizer",
			in: []string{
				"SIGSEGV: segmentation violation",
				"PC=0x4865e5 m=0 sigcode=1 addr=0x0",
				"signal arrived during cgo execution",
				"",
				"goroutine 1 gp=0x365e2c0181e0 m=0 mp=0x55b840 [syscall, locked to thread]:",
				"collect",
				"\t/src/cgprobe/c.c:54 pc=0x486310",
				"cgTraceback",
				"\t/src/cgprobe/c.c:73 pc=0x4863d6",
				"x_cgo_callers",
				"\t/_/GOROOT/src/runtime/cgo/gcc_traceback.c:43 pc=0x486c65",
				"non-Go function",
				"\tpc=0x79cad0101d6f",
				"ns::bar()",
				"\t/src/cgprobe/c.c:115 pc=0x4865e5",
				"ns::foo(int)",
				"\t/src/cgprobe/c.c:116 pc=0x486602",
				"_cgo_02303fd3a117_Cfunc_crashC",
				"\t/tmp/go-build/cgo-gcc-prolog:96 pc=0x486164",
				"runtime.asmcgocall",
				"\t/goroot/src/runtime/asm_amd64.s:970 pc=0x47e123",
				"runtime.cgocall(0x48613b, 0x365e2c0bbcb0)",
				"\t/goroot/src/runtime/cgocall.go:167 +0x4b fp=0x365e2c0bbc88 sp=0x365e2c0bbc50 pc=0x4777ab",
				"main._Cfunc_crashC(0x2)",
				"\t_cgo_gotypes.go:106 +0x45 fp=0x365e2c0bbcb0 sp=0x365e2c0bbc88 pc=0x485a05",
				"main.goCrash(...)",
				"\t/src/cgprobe/main.go:38",
				"_cgoexp_02303fd3a117_goCrash(0x0?)",
				"\t_cgo_gotypes.go:151 +0x1b fp=0x365e2c0bbcd0 sp=0x365e2c0bbcb0 pc=0x485f1b",
				"runtime.cgocallbackg1(0x485f00, 0x7ffe88df7387, 0x22e4090)",
				"\t/goroot/src/runtime/cgocall.go:474 +0x2f5 fp=0x365e2c0bbd88 sp=0x365e2c0bbcd0 pc=0x413415",
				"runtime.cgocallbackg(0x485f00, 0x7ffe88df7387, 0x22e4090)",
				"\t/goroot/src/runtime/cgocall.go:362 +0x12c fp=0x365e2c0bbdf0 sp=0x365e2c0bbd88 pc=0x41304c",
				"runtime.cgocallback(0x365e2c0bbe50, 0x4777d5, 0x4860ef)",
				"\t/goroot/src/runtime/asm_amd64.s:1130 +0xc5 fp=0x365e2c0bbe18 sp=0x365e2c0bbdf0 pc=0x47e245",
				"cgContext",
				"\t/src/cgprobe/c.c:63 pc=0x486376",
				"_cgo_wait_runtime_init_done",
				"\t/_/GOROOT/src/runtime/cgo/gcc_libinit_unix.c:80 pc=0x48683e",
				"goCrash",
				"\t/tmp/go-build/_cgo_export.c:60 pc=0x486055",
				"operator()(int) const",
				"\t/src/cgprobe/c.c:130 pc=0x48665d",
				"f(char const*, ...)",
				"\t/src/cgprobe/c.c:131 pc=0x486669",
				"_cgo_02303fd3a117_Cfunc_callCrash",
				"\t/tmp/go-build/cgo-gcc-prolog:57 pc=0x4860ff",
				"runtime.asmcgocall",
				"\t/goroot/src/runtime/asm_amd64.s:970 pc=0x47e123",
				"runtime.systemstack_switch()",
				"\t/goroot/src/runtime/asm_amd64.s:481 +0x8 fp=0x365e2c0bbe28 sp=0x365e2c0bbe18 pc=0x47c848",
				"runtime.cgocall(0x4860ef, 0x365e2c0bbe88)",
				"\t/goroot/src/runtime/cgocall.go:185 +0x75 fp=0x365e2c0bbe60 sp=0x365e2c0bbe28 pc=0x4777d5",
				"main._Cfunc_callCrash()",
				"\t_cgo_gotypes.go:73 +0x3a fp=0x365e2c0bbe88 sp=0x365e2c0bbe60 pc=0x48589a",
				"main.main()",
				"\t/src/cgprobe/main.go:72 +0x190 fp=0x365e2c0bbeb8 sp=0x365e2c0bbe88 pc=0x485cb0",
				"runtime.main()",
				"\t/goroot/src/runtime/proc.go:302 +0x427 fp=0x365e2c0bbfe0 sp=0x365e2c0bbeb8 pc=0x447b27",
				"runtime.goexit({})",
				"\t/goroot/src/runtime/asm_amd64.s:1264 +0x1 fp=0x365e2c0bbfe8 sp=0x365e2c0bbfe0 pc=0x47e381",
				"",
			},
			prefix: "SIGSEGV: segmentation violation\nPC=0x4865e5 m=0 sigcode=1 addr=0x0\nsignal arrived during cgo execution\n\n",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State:  "syscall",
					Locked: true,
					Stack: Stack{
						Calls: []Call{
							newCCall("collect", "/src/cgprobe/c.c", 54, 0x486310),
							newCCall("cgTraceback", "/src/cgprobe/c.c", 73, 0x4863d6),
							newCCall("x_cgo_callers", "/_/GOROOT/src/runtime/cgo/gcc_traceback.c", 43, 0x486c65),
							{PC: 0x79cad0101d6f},
							newCCall("ns::bar()", "/src/cgprobe/c.c", 115, 0x4865e5),
							newCCall("ns::foo(int)", "/src/cgprobe/c.c", 116, 0x486602),
							newCCall("_cgo_02303fd3a117_Cfunc_crashC", "/tmp/go-build/cgo-gcc-prolog", 96, 0x486164),
							newCCall("runtime.asmcgocall", "/goroot/src/runtime/asm_amd64.s", 970, 0x47e123),
							newCall("runtime.cgocall", Args{Values: []Arg{{Value: 0x48613b, IsPtr: true}, ptr64(0x365e2c0bbcb0, "")}}, "/goroot/src/runtime/cgocall.go", 167),
							newCall("main._Cfunc_crashC", Args{Values: []Arg{{Value: 2}}}, "_cgo_gotypes.go", 106),
							newCall("main.goCrash", Args{Elided: true}, "/src/cgprobe/main.go", 38),
							newCall("_cgoexp_02303fd3a117_goCrash", Args{Values: []Arg{{IsInaccurate: true}}}, "_cgo_gotypes.go", 151),
							newCall("runtime.cgocallbackg1", Args{Values: []Arg{{Value: 0x485f00, Name: "#1", IsPtr: true}, ptr64(0x7ffe88df7387, "#4"), {Value: 0x22e4090, Name: "#3", IsPtr: true}}}, "/goroot/src/runtime/cgocall.go", 474),
							newCall("runtime.cgocallbackg", Args{Values: []Arg{{Value: 0x485f00, Name: "#1", IsPtr: true}, ptr64(0x7ffe88df7387, "#4"), {Value: 0x22e4090, Name: "#3", IsPtr: true}}}, "/goroot/src/runtime/cgocall.go", 362),
							newCall("runtime.cgocallback", Args{Values: []Arg{ptr64(0x365e2c0bbe50, ""), {Value: 0x4777d5, IsPtr: true}, {Value: 0x4860ef, Name: "#2", IsPtr: true}}}, "/goroot/src/runtime/asm_amd64.s", 1130),
							newCCall("cgContext", "/src/cgprobe/c.c", 63, 0x486376),
							newCCall("_cgo_wait_runtime_init_done", "/_/GOROOT/src/runtime/cgo/gcc_libinit_unix.c", 80, 0x48683e),
							newCCall("goCrash", "/tmp/go-build/_cgo_export.c", 60, 0x486055),
							newCCall("operator()(int) const", "/src/cgprobe/c.c", 130, 0x48665d),
							newCCall("f(char const*, ...)", "/src/cgprobe/c.c", 131, 0x486669),
							newCCall("_cgo_02303fd3a117_Cfunc_callCrash", "/tmp/go-build/cgo-gcc-prolog", 57, 0x4860ff),
							newCCall("runtime.asmcgocall", "/goroot/src/runtime/asm_amd64.s", 970, 0x47e123),
							newCall("runtime.systemstack_switch", Args{}, "/goroot/src/runtime/asm_amd64.s", 481),
							newCall("runtime.cgocall", Args{Values: []Arg{{Value: 0x4860ef, Name: "#2", IsPtr: true}, ptr64(0x365e2c0bbe88, "")}}, "/goroot/src/runtime/cgocall.go", 185),
							newCall("main._Cfunc_callCrash", Args{}, "_cgo_gotypes.go", 73),
							newCall("main.main", Args{}, "/src/cgprobe/main.go", 72),
							newCall("runtime.main", Args{}, "/goroot/src/runtime/proc.go", 302),
							newCall("runtime.goexit", Args{Values: []Arg{{IsAggregate: true}}}, "/goroot/src/runtime/asm_amd64.s", 1264),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		// Captured: a name that looks like a Go call, and one with "(...)".
		{
			name: "CgoSymbolizerGoLookingName",
			in: []string{
				"goroutine 20 gp=0x31c538114b40 m=0 mp=0x55b840 [syscall]:",
				"collect",
				"\t/src/cgprobe/c.c:54 pc=0x486310",
				"cgTraceback",
				"\t/src/cgprobe/c.c:73 pc=0x4863d6",
				"x_cgo_callers",
				"\t/_/GOROOT/src/runtime/cgo/gcc_traceback.c:43 pc=0x486c65",
				"non-Go function",
				"\tpc=0x723a3310cd6f",
				"non-Go function",
				"\tpc=0x723a331675ae",
				"non-Go function",
				"\tpc=0x723a3315c227",
				"clock_nanosleep",
				"\tpc=0x723a331a8b79",
				"nanosleep",
				"\tpc=0x723a331b3f72",
				"sleep",
				"\tpc=0x723a331c5867",
				"pkg.F(0x1, 0x2)",
				"\t/src/cgprobe/c.c:118 pc=0x486615",
				"g(...)",
				"\t/src/cgprobe/c.c:119 pc=0x486621",
				"_cgo_02303fd3a117_Cfunc_sleepC",
				"\t/tmp/go-build/cgo-gcc-prolog:108 pc=0x486192",
				"runtime.asmcgocall",
				"\t/goroot/src/runtime/asm_amd64.s:970 pc=0x47e123",
				"runtime.cgocall(0x486182, 0x31c5380d57d0)",
				"\t/goroot/src/runtime/cgocall.go:167 +0x4b fp=0x31c5380d57a8 sp=0x31c5380d5770 pc=0x4777ab",
				"main._Cfunc_sleepC()",
				"\t_cgo_gotypes.go:119 +0x3a fp=0x31c5380d57d0 sp=0x31c5380d57a8 pc=0x485a9a",
				"main.main.gowrap2()",
				"\t/src/cgprobe/main.go:61 +0xf fp=0x31c5380d57e0 sp=0x31c5380d57d0 pc=0x485e0f",
				"runtime.goexit({})",
				"\t/goroot/src/runtime/asm_amd64.s:1264 +0x1 fp=0x31c5380d57e8 sp=0x31c5380d57e0 pc=0x47e381",
				"created by main.main in goroutine 1",
				"\t/src/cgprobe/main.go:61 +0x131",
				"",
			},
			err: io.EOF,
			want: []*Goroutine{
				{
					State: "syscall",
					CreatedBy: Stack{
						Calls: []Call{newCall("main.main", Args{}, "/src/cgprobe/main.go", 61)},
					},
					Stack: Stack{
						Calls: []Call{
							newCCall("collect", "/src/cgprobe/c.c", 54, 0x486310),
							newCCall("cgTraceback", "/src/cgprobe/c.c", 73, 0x4863d6),
							newCCall("x_cgo_callers", "/_/GOROOT/src/runtime/cgo/gcc_traceback.c", 43, 0x486c65),
							{PC: 0x723a3310cd6f},
							{PC: 0x723a331675ae},
							{PC: 0x723a3315c227},
							newCCall("clock_nanosleep", "", 0, 0x723a331a8b79),
							newCCall("nanosleep", "", 0, 0x723a331b3f72),
							newCCall("sleep", "", 0, 0x723a331c5867),
							newCCall("pkg.F(0x1, 0x2)", "/src/cgprobe/c.c", 118, 0x486615),
							newCCall("g(...)", "/src/cgprobe/c.c", 119, 0x486621),
							newCCall("_cgo_02303fd3a117_Cfunc_sleepC", "/tmp/go-build/cgo-gcc-prolog", 108, 0x486192),
							newCCall("runtime.asmcgocall", "/goroot/src/runtime/asm_amd64.s", 970, 0x47e123),
							newCall("runtime.cgocall", Args{Values: []Arg{{Value: 0x486182, IsPtr: true}, ptr64(0x31c5380d57d0, "")}}, "/goroot/src/runtime/cgocall.go", 167),
							newCall("main._Cfunc_sleepC", Args{}, "_cgo_gotypes.go", 119),
							newCall("main.main.gowrap2", Args{}, "/src/cgprobe/main.go", 61),
							newCall("runtime.goexit", Args{Values: []Arg{{IsAggregate: true}}}, "/goroot/src/runtime/asm_amd64.s", 1264),
						},
					},
					ID:        20,
					CreatorID: 1,
					First:     true,
				},
			},
		},

		// Captured: C frames end a goroutine on a thread created in C, before the
		// next goroutine header.
		{
			name: "CgoSymbolizerLastBeforeHeader",
			in: []string{
				"goroutine 17 [sleep, locked to thread]:",
				"time.Sleep(0x174876e800)",
				"\t/goroot/src/runtime/time.go:368 +0x165",
				"main.goBlock(...)",
				"\t/src/cgprobe/main.go:33",
				"cgContext",
				"\t/src/cgprobe/c.c:63 pc=0x4863d6",
				"_cgo_wait_runtime_init_done",
				"\t/_/GOROOT/src/runtime/cgo/gcc_libinit_unix.c:80 pc=0x48689e",
				"goBlock",
				"\t/tmp/go-build/_cgo_export.c:44 pc=0x486069",
				"pkg.F(0x1, 0x2)",
				"\t/src/cgprobe/c.c:134 pc=0x4866dd",
				"non-Go function",
				"\tpc=0x740d85dd873a",
				"non-Go function",
				"\tpc=0x740d85e564f7",
				"non-Go function",
				"\tpc=0xffffffffffffffff",
				"",
				"goroutine 19 [sleep]:",
				"time.Sleep(0x174876e800)",
				"\t/goroot/src/runtime/time.go:368 +0x165",
				"created by main.main in goroutine 1",
				"\t/src/cgprobe/main.go:70 +0x235",
				"",
			},
			err: io.EOF,
			want: []*Goroutine{
				{
					State:  "sleep",
					Locked: true,
					Stack: Stack{
						Calls: []Call{
							newCall("time.Sleep", Args{Values: []Arg{ptr64(0x174876e800, "#1")}}, "/goroot/src/runtime/time.go", 368),
							newCall("main.goBlock", Args{Elided: true}, "/src/cgprobe/main.go", 33),
							newCCall("cgContext", "/src/cgprobe/c.c", 63, 0x4863d6),
							newCCall("_cgo_wait_runtime_init_done", "/_/GOROOT/src/runtime/cgo/gcc_libinit_unix.c", 80, 0x48689e),
							newCCall("goBlock", "/tmp/go-build/_cgo_export.c", 44, 0x486069),
							newCCall("pkg.F(0x1, 0x2)", "/src/cgprobe/c.c", 134, 0x4866dd),
							{PC: 0x740d85dd873a},
							{PC: 0x740d85e564f7},
							{PC: 0xffffffffffffffff},
						},
					},
					ID:    17,
					First: true,
				},
				{
					State: "sleep",
					CreatedBy: Stack{
						Calls: []Call{newCall("main.main", Args{}, "/src/cgprobe/main.go", 70)},
					},
					Stack: Stack{
						Calls: []Call{
							newCall("time.Sleep", Args{Values: []Arg{ptr64(0x174876e800, "#1")}}, "/goroot/src/runtime/time.go", 368),
						},
					},
					ID:        19,
					CreatorID: 1,
				},
			},
		},

		// Captured: C frames end the input.
		{
			name: "CgoSymbolizerLastBeforeEnd",
			in: []string{
				"goroutine 17 [sleep, locked to thread]:",
				"time.Sleep(0x174876e800)",
				"\t/goroot/src/runtime/time.go:368 +0x165",
				"main.goBlock(...)",
				"\t/src/cgprobe/main.go:33",
				"cgContext",
				"\t/src/cgprobe/c.c:63 pc=0x486376",
				"_cgo_wait_runtime_init_done",
				"\t/_/GOROOT/src/runtime/cgo/gcc_libinit_unix.c:80 pc=0x48683e",
				"goBlock",
				"\t/tmp/go-build/_cgo_export.c:44 pc=0x486009",
				"pkg.F(0x1, 0x2)",
				"\t/src/cgprobe/c.c:134 pc=0x48667d",
				"non-Go function",
				"\tpc=0x7bf91d39e73a",
				"non-Go function",
				"\tpc=0x7bf91d41c4f7",
				"non-Go function",
				"\tpc=0xffffffffffffffff",
				"",
			},
			err: io.EOF,
			want: []*Goroutine{
				{
					State:  "sleep",
					Locked: true,
					Stack: Stack{
						Calls: []Call{
							newCall("time.Sleep", Args{Values: []Arg{ptr64(0x174876e800, "")}}, "/goroot/src/runtime/time.go", 368),
							newCall("main.goBlock", Args{Elided: true}, "/src/cgprobe/main.go", 33),
							newCCall("cgContext", "/src/cgprobe/c.c", 63, 0x486376),
							newCCall("_cgo_wait_runtime_init_done", "/_/GOROOT/src/runtime/cgo/gcc_libinit_unix.c", 80, 0x48683e),
							newCCall("goBlock", "/tmp/go-build/_cgo_export.c", 44, 0x486009),
							newCCall("pkg.F(0x1, 0x2)", "/src/cgprobe/c.c", 134, 0x48667d),
							{PC: 0x7bf91d39e73a},
							{PC: 0x7bf91d41c4f7},
							{PC: 0xffffffffffffffff},
						},
					},
					ID:    17,
					First: true,
				},
			},
		},

		// An empty name, which a symbolizer returns instead of NULL, reads as the
		// line that ends a goroutine.
		{
			name: "CgoNameEmpty",
			in: []string{
				"goroutine 1 [running]:",
				"main.main()",
				"\t/src/cgprobe/main.go:38 +0xe7",
				"",
				"\t/src/cgprobe/c.c:1 pc=0x1",
				"",
			},
			suffix: "\t/src/cgprobe/c.c:1 pc=0x1\n",
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall("main.main", Args{}, "/src/cgprobe/main.go", 38),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		// A name starting with a tab or a space is not a function line: the runtime
		// prints those at the start of the line, and file lines are indented.
		{
			name: "CgoNameLeadingTab",
			in: []string{
				"goroutine 1 [running]:",
				"main.main()",
				"\t/src/cgprobe/main.go:38 +0xe7",
				"\tcrashC2",
				"\tpc=0x1",
				"",
			},
			suffix: "\tcrashC2\n\tpc=0x1\n",
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall("main.main", Args{}, "/src/cgprobe/main.go", 38),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		// Any other name is kept raw.
		{
			name: "CgoNameTrailingSpace",
			in: []string{
				"goroutine 1 [running]:",
				"main.main()",
				"\t/src/cgprobe/main.go:38 +0xe7",
				"crashC2 ",
				"\tpc=0x1",
				"",
			},
			suffix: "",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall("main.main", Args{}, "/src/cgprobe/main.go", 38),
							newCCall("crashC2 ", "", 0, 0x1),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "CgoNameNonUTF8",
			in: []string{
				"goroutine 1 [running]:",
				"main.main()",
				"\t/src/cgprobe/main.go:38 +0xe7",
				"\xff\xfe",
				"\tpc=0x1",
				"",
			},
			suffix: "",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall("main.main", Args{}, "/src/cgprobe/main.go", 38),
							newCCall("\xff\xfe", "", 0, 0x1),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "CgoNameHeader",
			in: []string{
				"goroutine 1 [running]:",
				"main.main()",
				"\t/src/cgprobe/main.go:38 +0xe7",
				"goroutine 5 [running]:",
				"\tpc=0x1",
				"",
			},
			suffix: "",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall("main.main", Args{}, "/src/cgprobe/main.go", 38),
							newCCall("goroutine 5 [running]:", "", 0, 0x1),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		// A name equal to a line the runtime prints for a frame, a "created by"
		// line or an elision line is read as that line.
		{
			name: "CgoNameNonGoAtPC",
			in: []string{
				"goroutine 1 [running]:",
				"main.main()",
				"\t/src/cgprobe/main.go:38 +0xe7",
				"non-Go function at pc=0x1",
				"\tpc=0x2",
				"",
			},
			suffix: "\tpc=0x2\n",
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall("main.main", Args{}, "/src/cgprobe/main.go", 38),
							{PC: 0x1},
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "CgoNameElided",
			in: []string{
				"goroutine 1 [running]:",
				"main.main()",
				"\t/src/cgprobe/main.go:38 +0xe7",
				"...3 frames elided...",
				"\tpc=0x1",
				"",
			},
			suffix: "\tpc=0x1\n",
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall("main.main", Args{}, "/src/cgprobe/main.go", 38),
						},
						Elided: true,
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "CgoNameCreatedBy",
			in: []string{
				"goroutine 1 [running]:",
				"main.main()",
				"\t/src/cgprobe/main.go:38 +0xe7",
				"created by x",
				"\tpc=0x1",
				"",
			},
			suffix: "\tpc=0x1\n",
			err:    errors.New("expected a file after a created line, got: \"\\tpc=0x1\""),
			want: []*Goroutine{
				{
					State: "running",
					CreatedBy: Stack{
						Calls: []Call{newCall("x", Args{}, "", 0)},
					},
					Stack: Stack{
						Calls: []Call{
							newCall("main.main", Args{}, "/src/cgprobe/main.go", 38),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		// The Go and C file line grammars are disjoint; a line of neither ends the
		// snapshot.
		{
			name: "CgoGoNameCFileWithOffset",
			in: []string{
				"goroutine 1 [running]:",
				"main.main()",
				"\t/src/cgprobe/main.go:38 +0xe7",
				"pkg.F(0x1, 0x2)",
				"\t/src/cgprobe/c.c:1 +0x2 pc=0x3",
				"",
			},
			suffix: "\t/src/cgprobe/c.c:1 +0x2 pc=0x3\n",
			err:    errors.New("expected a file after a function, got: \"/src/cgprobe/c.c:1 +0x2 pc=0x3\""),
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall("main.main", Args{}, "/src/cgprobe/main.go", 38),
							newCall("pkg.F", Args{Values: []Arg{{Value: 1}, {Value: 2}}}, "", 0),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "CgoCNameGoFile",
			in: []string{
				"goroutine 1 [running]:",
				"main.main()",
				"\t/src/cgprobe/main.go:38 +0xe7",
				"crashC2",
				"\t/src/cgprobe/main.go:38 +0xe7",
				"",
			},
			suffix: "crashC2\n\t/src/cgprobe/main.go:38 +0xe7\n",
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall("main.main", Args{}, "/src/cgprobe/main.go", 38),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "CgoFuncNotFollowed",
			in: []string{
				"goroutine 1 [running]:",
				"main.main()",
				"\t/src/cgprobe/main.go:38 +0xe7",
				"crashC2",
				"exit status 2",
				"",
			},
			suffix: "crashC2\nexit status 2\n",
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{newCall("main.main", Args{}, "/src/cgprobe/main.go", 38)},
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "CgoFuncNotFollowedHeaderErr",
			in: []string{
				"goroutine 1 [running]:",
				"crashC2",
				"main.main()",
			},
			suffix: "crashC2\nmain.main()",
			err:    errors.New("expected a function after a goroutine header, got: \"crashC2\""),
			want: []*Goroutine{
				{
					State: "running",
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "CgoNonGoPCErr",
			in: []string{
				"goroutine 1 [running]:",
				"non-Go function at pc=0x10000000000000000",
				"",
			},
			suffix: "non-Go function at pc=0x10000000000000000\n",
			err:    errors.New("failed to parse pc on line: \"non-Go function at pc=0x10000000000000000\""),
			want: []*Goroutine{
				{
					State: "running",
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "CgoPCErr",
			in: []string{
				"goroutine 1 [running]:",
				"crashC2",
				"\t/src/cgprobe/c.c:89 pc=0x10000000000000000",
				"",
			},
			suffix: "crashC2\n\t/src/cgprobe/c.c:89 pc=0x10000000000000000\n",
			err:    errors.New("failed to parse pc on line: \"/src/cgprobe/c.c:89 pc=0x10000000000000000\""),
			want: []*Goroutine{
				{
					State: "running",
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "CgoLineErr",
			in: []string{
				"goroutine 1 [running]:",
				"crashC2",
				"\t/src/cgprobe/c.c:12345678901234567890 pc=0x485f3e",
				"",
			},
			suffix: "crashC2\n\t/src/cgprobe/c.c:12345678901234567890 pc=0x485f3e\n",
			err:    errors.New("failed to parse int on line: \"/src/cgprobe/c.c:12345678901234567890 pc=0x485f3e\""),
			want: []*Goroutine{
				{
					State: "running",
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "UnavailCreated",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 24 [running]:",
				"\tgoroutine running on other thread; stack unavailable",
				"created by github.com/maruel/panicparse/stack.New in goroutine 7",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:131 +0x381",
				"",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State: "running",
					CreatedBy: Stack{
						Calls: []Call{
							newCall(
								"github.com/maruel/panicparse/stack.New",
								Args{},
								"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
								131),
						},
					},
					Stack: Stack{
						Calls: []Call{newCall("", Args{}, "<unavailable>", 0)},
					},
					ID:        24,
					CreatorID: 7,
					First:     true,
				},
			},
		},

		{
			name: "Unavail",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 24 [running]:",
				"\tgoroutine running on other thread; stack unavailable",
				"",
				"",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{newCall("", Args{}, "<unavailable>", 0)},
					},
					ID:    24,
					First: true,
				},
			},
		},

		{
			name: "UnavailError",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 24 [running]:",
				"\tgoroutine running on other thread; stack unavailable",
				"junk",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			suffix: "junk",
			err:    errors.New("expected empty line after unavailable stack, got: \"junk\""),
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{newCall("", Args{}, "<unavailable>", 0)},
					},
					ID:    24,
					First: true,
				},
			},
		},

		{
			name: "NoOffset",
			in: []string{
				"panic: runtime error: index out of range",
				"",
				"goroutine 37 [runnable]:",
				"github.com/maruel/panicparse/stack.func·002()",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:110",
				"created by github.com/maruel/panicparse/stack.New",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:113 +0x43b",
				"",
			},
			prefix: "panic: runtime error: index out of range\n\n",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State: "runnable",
					CreatedBy: Stack{
						Calls: []Call{
							newCall(
								"github.com/maruel/panicparse/stack.New",
								Args{},
								"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
								113),
						},
					},
					Stack: Stack{
						Calls: []Call{
							newCall(
								"github.com/maruel/panicparse/stack.func·002",
								Args{},
								"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
								110),
						},
					},
					ID:    37,
					First: true,
				},
			},
		},

		// For coverage of scanLines.
		{
			name: "HeaderError",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 1 [running]:",
				"junk",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			suffix: "junk",
			err:    errors.New("expected a function after a goroutine header, got: \"junk\""),
			want: []*Goroutine{
				{
					State: "running",
					ID:    1,
					First: true,
				},
			},
		},

		// For coverage of scanLines.
		{
			name: "FileError",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 1 [running]:",
				"github.com/maruel/panicparse/stack.func·002()",
				"junk",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			suffix: "junk",
			err:    errors.New("expected a file after a function, got: \"junk\""),
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall("github.com/maruel/panicparse/stack.func·002", Args{}, "", 0),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		// For coverage of scanLines.
		{
			name: "Created",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 1 [running]:",
				"github.com/maruel/panicparse/stack.func·002()",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:110",
				"created by github.com/maruel/panicparse/stack.New",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:131 +0x381",
				"exit status 2",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			suffix: "exit status 2",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State: "running",
					CreatedBy: Stack{
						Calls: []Call{
							newCall(
								"github.com/maruel/panicparse/stack.New",
								Args{},
								"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
								131),
						},
					},
					Stack: Stack{
						Calls: []Call{
							newCall(
								"github.com/maruel/panicparse/stack.func·002",
								Args{},
								"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
								110),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		// For coverage of scanLines.
		{
			name: "CreatedError",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 1 [running]:",
				"github.com/maruel/panicparse/stack.func·002()",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:110",
				"created by github.com/maruel/panicparse/stack.New",
				"junk",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			suffix: "junk",
			err:    errors.New("expected a file after a created line, got: \"junk\""),
			want: []*Goroutine{
				{
					State: "running",
					CreatedBy: Stack{
						Calls: []Call{
							newCall("github.com/maruel/panicparse/stack.New", Args{}, "", 0),
						},
					},
					Stack: Stack{
						Calls: []Call{
							newCall(
								"github.com/maruel/panicparse/stack.func·002",
								Args{},
								"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
								110),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "CreatedIDErr",
			in: []string{
				"panic: reflect.Set: value of type",
				"",
				"goroutine 1 [running]:",
				"github.com/maruel/panicparse/stack.func·002()",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:110",
				"created by github.com/maruel/panicparse/stack.New in goroutine 123456789012345678901",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:131 +0x381",
				"",
			},
			prefix: "panic: reflect.Set: value of type\n\n",
			suffix: "created by github.com/maruel/panicparse/stack.New in goroutine 123456789012345678901\n\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:131 +0x381\n",
			err:    errors.New("failed to parse goroutine id on line: \"created by github.com/maruel/panicparse/stack.New in goroutine 123456789012345678901\""),
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall(
								"github.com/maruel/panicparse/stack.func·002",
								Args{},
								"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
								110),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		// Captured from go1.27.5 with GODEBUG=tracebackancestors=2: a goroutine,
		// its creator and the creator of its creator.
		{
			name: "Ancestors",
			in: []string{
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
			},
			prefix: "panic: boom\n\n",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State: "running",
					CreatedBy: Stack{
						Calls: []Call{newCall("main.b", Args{}, "/gopath/src/probe/main.go", 25)},
					},
					Ancestors: []Ancestor{
						{
							Stack: Stack{
								Calls: []Call{newCall("main.b", Args{Elided: true}, "/gopath/src/probe/main.go", 26)},
							},
							CreatedBy: Stack{
								Calls: []Call{newCall("main.a", Args{}, "/gopath/src/probe/main.go", 30)},
							},
						},
						{
							Stack: Stack{
								Calls: []Call{newCall("main.a", Args{Elided: true}, "/gopath/src/probe/main.go", 31)},
							},
							CreatedBy: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 44)},
							},
						},
					},
					Stack: Stack{
						Calls: []Call{newCall("main.c", Args{}, "/gopath/src/probe/main.go", 21)},
					},
					ID:                 9,
					CreatorID:          8,
					AncestorCreatorIDs: []int{7},
					First:              true,
				},
				{
					State: "select (no cases)",
					Stack: Stack{
						Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 45)},
					},
					ID: 1,
				},
			},
		},

		// Captured from go1.27.5 with GODEBUG=tracebackancestors=2, 46 of the 48
		// frames of the first ancestor removed. The runtime records 50 frames of
		// an ancestor, then prints its marker. Goroutine 1 has no creator.
		{
			name: "AncestorsElided",
			in: []string{
				"panic: boom",
				"",
				"goroutine 20 [running]:",
				"main.c()",
				"\t/gopath/src/probe/main.go:21 +0x2b",
				"created by main.main.func1 in goroutine 19",
				"\t/gopath/src/probe/main.go:48 +0x1a",
				"[originating from goroutine 19]:",
				"main.main.func1(...)",
				"\t/gopath/src/probe/main.go:48 +0x1a",
				"main.recurse(...)",
				"\t/gopath/src/probe/main.go:14 +0x1b",
				"...additional frames elided...",
				"created by main.main",
				"\t/gopath/src/probe/main.go:48 +0xff",
				"[originating from goroutine 1]:",
				"main.main(...)",
				"\t/gopath/src/probe/main.go:48 +0xff",
				"",
				"goroutine 1 [select (no cases)]:",
				"main.main()",
				"\t/gopath/src/probe/main.go:49 +0x105",
				"",
			},
			prefix: "panic: boom\n\n",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State: "running",
					CreatedBy: Stack{
						Calls: []Call{newCall("main.main.func1", Args{}, "/gopath/src/probe/main.go", 48)},
					},
					Ancestors: []Ancestor{
						{
							Stack: Stack{
								Calls: []Call{
									newCall("main.main.func1", Args{Elided: true}, "/gopath/src/probe/main.go", 48),
									newCall("main.recurse", Args{Elided: true}, "/gopath/src/probe/main.go", 14),
								},
								Elided: true,
							},
							CreatedBy: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 48)},
							},
						},
						{
							Stack: Stack{
								Calls: []Call{newCall("main.main", Args{Elided: true}, "/gopath/src/probe/main.go", 48)},
							},
						},
					},
					Stack: Stack{
						Calls: []Call{newCall("main.c", Args{}, "/gopath/src/probe/main.go", 21)},
					},
					ID:                 20,
					CreatorID:          19,
					AncestorCreatorIDs: []int{1},
					First:              true,
				},
				{
					State: "select (no cases)",
					Stack: Stack{
						Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 49)},
					},
					ID: 1,
				},
			},
		},

		// Captured from go1.27.5 with GODEBUG=tracebackancestors=10: the runtime
		// hides the creator of a goroutine running a finalizer, so only the
		// ancestor names the creating goroutine.
		{
			name: "AncestorsNoCreatedBy",
			in: []string{
				"goroutine 18 [select (no cases)]:",
				"main.setup.func1(0x0?)",
				"\t/gopath/src/probe/main.go:12 +0xf",
				"runtime.runFinalizers()",
				"\t/goroot/src/runtime/mfinal.go:272 +0x3f7",
				"[originating from goroutine 1]:",
				"runtime.SetFinalizer(...)",
				"\t/goroot/src/runtime/mfinal.go:537 +0x399",
				"main.setup(...)",
				"\t/gopath/src/probe/main.go:13 +0x45",
				"main.main(...)",
				"\t/gopath/src/probe/main.go:17 +0x13",
				"",
			},
			err: io.EOF,
			want: []*Goroutine{
				{
					State: "select (no cases)",
					Ancestors: []Ancestor{
						{
							Stack: Stack{
								Calls: []Call{
									newCall("runtime.SetFinalizer", Args{Elided: true}, "/goroot/src/runtime/mfinal.go", 537),
									newCall("main.setup", Args{Elided: true}, "/gopath/src/probe/main.go", 13),
									newCall("main.main", Args{Elided: true}, "/gopath/src/probe/main.go", 17),
								},
							},
						},
					},
					Stack: Stack{
						Calls: []Call{
							newCall("main.setup.func1", Args{Values: []Arg{{IsInaccurate: true}}}, "/gopath/src/probe/main.go", 12),
							newCall("runtime.runFinalizers", Args{}, "/goroot/src/runtime/mfinal.go", 272),
						},
					},
					ID:        18,
					CreatorID: 1,
					First:     true,
				},
			},
		},

		{
			name: "AncestorIDErr",
			in: []string{
				"goroutine 9 [running]:",
				"main.c()",
				"\t/gopath/src/probe/main.go:21 +0x2b",
				"[originating from goroutine 123456789012345678901]:",
				"main.b(...)",
				"\t/gopath/src/probe/main.go:26 +0x1a",
				"",
			},
			suffix: "[originating from goroutine 123456789012345678901]:\nmain.b(...)\n\t/gopath/src/probe/main.go:26 +0x1a\n",
			err:    errors.New("failed to parse goroutine id on line: \"[originating from goroutine 123456789012345678901]:\""),
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{newCall("main.c", Args{}, "/gopath/src/probe/main.go", 21)},
					},
					ID:    9,
					First: true,
				},
			},
		},

		{
			name: "AncestorNotCreatorErr",
			in: []string{
				"goroutine 9 [running]:",
				"main.c()",
				"\t/gopath/src/probe/main.go:21 +0x2b",
				"created by main.b in goroutine 8",
				"\t/gopath/src/probe/main.go:25 +0x1a",
				"[originating from goroutine 7]:",
				"main.b(...)",
				"\t/gopath/src/probe/main.go:26 +0x1a",
				"",
			},
			suffix: "[originating from goroutine 7]:\nmain.b(...)\n\t/gopath/src/probe/main.go:26 +0x1a\n",
			err:    errors.New("ancestor goroutine 7 is not the creating goroutine 8 on line: \"[originating from goroutine 7]:\""),
			want: []*Goroutine{
				{
					State: "running",
					CreatedBy: Stack{
						Calls: []Call{newCall("main.b", Args{}, "/gopath/src/probe/main.go", 25)},
					},
					Stack: Stack{
						Calls: []Call{newCall("main.c", Args{}, "/gopath/src/probe/main.go", 21)},
					},
					ID:        9,
					CreatorID: 8,
					First:     true,
				},
			},
		},

		{
			name: "AncestorCreatedIDErr",
			in: []string{
				"goroutine 9 [running]:",
				"main.c()",
				"\t/gopath/src/probe/main.go:21 +0x2b",
				"[originating from goroutine 8]:",
				"main.b(...)",
				"\t/gopath/src/probe/main.go:26 +0x1a",
				"created by main.a in goroutine 7",
				"\t/gopath/src/probe/main.go:30 +0x1a",
				"",
			},
			suffix: "created by main.a in goroutine 7\n\t/gopath/src/probe/main.go:30 +0x1a\n",
			err:    errors.New("unexpected creating goroutine in an ancestor on line: \"created by main.a in goroutine 7\""),
			want: []*Goroutine{
				{
					State: "running",
					Ancestors: []Ancestor{
						{
							Stack: Stack{
								Calls: []Call{newCall("main.b", Args{Elided: true}, "/gopath/src/probe/main.go", 26)},
							},
						},
					},
					Stack: Stack{
						Calls: []Call{newCall("main.c", Args{}, "/gopath/src/probe/main.go", 21)},
					},
					ID:        9,
					CreatorID: 8,
					First:     true,
				},
			},
		},

		{
			name: "AncestorArgsErr",
			in: []string{
				"goroutine 9 [running]:",
				"main.c()",
				"\t/gopath/src/probe/main.go:21 +0x2b",
				"[originating from goroutine 8]:",
				"main.b(0x1)",
				"\t/gopath/src/probe/main.go:26 +0x1a",
				"",
			},
			suffix: "main.b(0x1)\n\t/gopath/src/probe/main.go:26 +0x1a\n",
			err:    errors.New("expected a function with (...) in an ancestor, got: \"main.b(0x1)\""),
			want: []*Goroutine{
				{
					State:     "running",
					Ancestors: []Ancestor{{}},
					Stack: Stack{
						Calls: []Call{newCall("main.c", Args{}, "/gopath/src/probe/main.go", 21)},
					},
					ID:        9,
					CreatorID: 8,
					First:     true,
				},
			},
		},

		// The runtime prints no frame of code outside Go in an ancestor, and no
		// frame after its elision marker.
		{
			name: "AncestorNonGo",
			in: []string{
				"goroutine 9 [running]:",
				"main.c()",
				"\t/gopath/src/probe/main.go:21 +0x2b",
				"[originating from goroutine 8]:",
				"non-Go function at pc=0x485981",
				"",
			},
			suffix: "non-Go function at pc=0x485981\n",
			want: []*Goroutine{
				{
					State:     "running",
					Ancestors: []Ancestor{{}},
					Stack: Stack{
						Calls: []Call{newCall("main.c", Args{}, "/gopath/src/probe/main.go", 21)},
					},
					ID:        9,
					CreatorID: 8,
					First:     true,
				},
			},
		},

		{
			name: "AncestorFrameAfterElided",
			in: []string{
				"goroutine 9 [running]:",
				"main.c()",
				"\t/gopath/src/probe/main.go:21 +0x2b",
				"[originating from goroutine 8]:",
				"main.b(...)",
				"\t/gopath/src/probe/main.go:26 +0x1a",
				"...additional frames elided...",
				"main.a(...)",
				"\t/gopath/src/probe/main.go:31 +0x1a",
				"",
			},
			suffix: "main.a(...)\n\t/gopath/src/probe/main.go:31 +0x1a\n",
			want: []*Goroutine{
				{
					State: "running",
					Ancestors: []Ancestor{
						{
							Stack: Stack{
								Calls:  []Call{newCall("main.b", Args{Elided: true}, "/gopath/src/probe/main.go", 26)},
								Elided: true,
							},
						},
					},
					Stack: Stack{
						Calls: []Call{newCall("main.c", Args{}, "/gopath/src/probe/main.go", 21)},
					},
					ID:        9,
					CreatorID: 8,
					First:     true,
				},
			},
		},

		{
			name: "NoPackage",
			in: []string{
				"SIGQUIT: quit",
				"PC=0x43f349",
				"",
				"goroutine 0 [idle]:",
				"runtime.epollwait(0x4, 0x71c7118, 0xffffffff00000080, 0x0, 0xffffffff0028c1be, 0x0, 0x0, 0x0, 0x0, 0x0, ...)",
				"        /goroot/src/runtime/sys_linux_amd64.s:400 +0x19",
				"runtime.netpoll(0x901b01, 0x0)",
				"        /goroot/src/runtime/netpoll_epoll.go:68 +0xa3",
				"findrunnable(0x8012000)",
				"        /goroot/src/runtime/proc.go:1472 +0x485",
				"schedule()",
				"        /goroot/src/runtime/proc.go:1575 +0x151",
				"runtime.park_m(0x80017a0)",
				"        /goroot/src/runtime/proc.go:1654 +0x113",
				"runtime.mcall(0x432684)",
				"        /goroot/src/runtime/asm_amd64.s:186 +0x5a",
				"",
			},
			prefix: "SIGQUIT: quit\nPC=0x43f349\n\n",
			err:    io.EOF,
			want: []*Goroutine{
				{
					State: "idle",
					Stack: Stack{
						Calls: []Call{
							newCall(
								"runtime.epollwait",
								Args{
									Values: []Arg{
										{Value: 0x4},
										{Value: 0x71c7118, IsPtr: true},
										{Value: 0xffffffff00000080},
										{},
										{Value: 0xffffffff0028c1be},
										{},
										{},
										{},
										{},
										{},
									},
									Elided: true,
								},
								"/goroot/src/runtime/sys_linux_amd64.s",
								400),
							newCall(
								"runtime.netpoll",
								Args{Values: []Arg{{Value: 0x901b01, IsPtr: true}, {}}},
								"/goroot/src/runtime/netpoll_epoll.go",
								68),
							newCall(
								"findrunnable",
								Args{Values: []Arg{{Value: 0x8012000, IsPtr: true}}},
								"/goroot/src/runtime/proc.go",
								1472),
							newCall("schedule", Args{}, "/goroot/src/runtime/proc.go", 1575),
							newCall(
								"runtime.park_m",
								Args{Values: []Arg{{Value: 0x80017a0, IsPtr: true}}},
								"/goroot/src/runtime/proc.go",
								1654),
							newCall(
								"runtime.mcall",
								Args{Values: []Arg{{Value: 0x432684, IsPtr: true}}},
								"/goroot/src/runtime/asm_amd64.s",
								186),
						},
					},
					ID:    0,
					First: true,
				},
			},
		},

		{
			name: "WithCarriageReturn",
			in: []string{
				"goroutine 1 [running]:",
				"github.com/cockroachdb/cockroach/storage/engine._Cfunc_DBIterSeek()",
				" ??:0 +0x6d",
				"gopkg.in/yaml%2ev2.handleErr(0x433b20)",
				"\t/gopath/src/gopkg.in/yaml.v2/yaml.go:153 +0xc6",
				"reflect.Value.assignTo(0x570860, 0x803f3e0, 0x15)",
				"\t/goroot/src/reflect/value.go:2125 +0x368",
				"main.main()",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:428 +0x27",
				"",
			},
			err: io.EOF,
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall(
								"github.com/cockroachdb/cockroach/storage/engine._Cfunc_DBIterSeek",
								Args{},
								"??",
								0),
							newCall(
								"gopkg.in/yaml%2ev2.handleErr",
								Args{Values: []Arg{{Value: 0x433b20, IsPtr: true}}},
								"/gopath/src/gopkg.in/yaml.v2/yaml.go",
								153),
							newCall(
								"reflect.Value.assignTo",
								Args{Values: []Arg{{Value: 0x570860, IsPtr: true}, {Value: 0x803f3e0, IsPtr: true}, {Value: 0x15}}},
								"/goroot/src/reflect/value.go",
								2125),
							newCall(
								"main.main",
								Args{},
								"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
								428),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		{
			name: "WithCarriageReturn1.18Inaccurate",
			in: []string{
				"goroutine 1 [running]:",
				"github.com/cockroachdb/cockroach/storage/engine._Cfunc_DBIterSeek()",
				" ??:0 +0x6d",
				"gopkg.in/yaml%2ev2.handleErr(0x433b20?)",
				"\t/gopath/src/gopkg.in/yaml.v2/yaml.go:153 +0xc6",
				"reflect.Value.assignTo(0x570860, 0x803f3e0, 0x15)",
				"\t/goroot/src/reflect/value.go:2125 +0x368",
				"main.main()",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:428 +0x27",
				"",
			},
			err: io.EOF,
			want: []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{
							newCall(
								"github.com/cockroachdb/cockroach/storage/engine._Cfunc_DBIterSeek",
								Args{},
								"??",
								0),
							newCall(
								"gopkg.in/yaml%2ev2.handleErr",
								Args{Values: []Arg{{Value: 0x433b20, IsPtr: true, IsInaccurate: true}}},
								"/gopath/src/gopkg.in/yaml.v2/yaml.go",
								153),
							newCall(
								"reflect.Value.assignTo",
								Args{Values: []Arg{{Value: 0x570860, IsPtr: true}, {Value: 0x803f3e0, IsPtr: true}, {Value: 0x15}}},
								"/goroot/src/reflect/value.go",
								2125),
							newCall(
								"main.main",
								Args{},
								"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
								428),
						},
					},
					ID:    1,
					First: true,
				},
			},
		},

		// goconvey is culprit of this.
		{
			name: "Indented",
			in: []string{
				"Failures:",
				"",
				"  * /home/maruel/go/src/foo/bar_test.go",
				"  Line 209:",
				"  Expected: '(*errors.errorString){s:\"context canceled\"}'",
				"  Actual:   'nil'",
				"  (Should resemble)!",
				"  goroutine 8 [running]:",
				"  foo/bar.TestArchiveFail.func1.2()",
				"        /home/maruel/go/foo/bar_test.go:209 +0x469",
				"  foo/bar.TestArchiveFail(0x3382000)",
				"        /home/maruel/go/src/foo/bar_test.go:155 +0xf1",
				"  testing.tRunner(0x3382000, 0x1615bf8)",
				"        /home/maruel/golang/go/src/testing/testing.go:865 +0xc0",
				"  created by testing.(*T).Run in goroutine 1",
				"        /home/maruel/golang/go/src/testing/testing.go:916 +0x35a",
				"",
				"",
			},
			prefix: strings.Join([]string{
				"Failures:",
				"",
				"  * /home/maruel/go/src/foo/bar_test.go",
				"  Line 209:",
				"  Expected: '(*errors.errorString){s:\"context canceled\"}'",
				"  Actual:   'nil'",
				"  (Should resemble)!",
				"",
			}, "\n"),
			err: io.EOF,
			want: []*Goroutine{
				{
					State: "running",
					CreatedBy: Stack{
						Calls: []Call{
							newCall(
								"testing.(*T).Run",
								Args{},
								"/home/maruel/golang/go/src/testing/testing.go",
								916),
						},
					},
					Stack: Stack{
						Calls: []Call{
							newCall(
								"foo/bar.TestArchiveFail.func1.2",
								Args{},
								"/home/maruel/go/foo/bar_test.go",
								209),
							newCall(
								"foo/bar.TestArchiveFail",
								Args{Values: []Arg{{Value: 0x3382000, Name: "#1", IsPtr: true}}},
								"/home/maruel/go/src/foo/bar_test.go",
								155),
							newCall(
								"testing.tRunner",
								Args{Values: []Arg{{Value: 0x3382000, Name: "#1", IsPtr: true}, {Value: 0x1615bf8, IsPtr: true}}},
								"/home/maruel/golang/go/src/testing/testing.go",
								865),
						},
					},
					ID:        8,
					CreatorID: 1,
					First:     true,
				},
			},
		},

		{
			name:   "Race",
			in:     []string{string(internaltest.StaticPanicRaceOutput())},
			prefix: "\nGOTRACEBACK=all\n",
			want: []*Goroutine{
				{
					State: "running",
					CreatedBy: Stack{
						Calls: []Call{
							newCall(
								"main.panicRace",
								Args{},
								"/go/src/github.com/maruel/panicparse/cmd/panic/main.go",
								153,
							),
							newCall(
								"main.main",
								Args{},
								"/go/src/github.com/maruel/panicparse/cmd/panic/main.go",
								54,
							),
						},
					},
					Stack: Stack{
						Calls: []Call{
							newCall(
								"main.panicDoRaceRead",
								Args{},
								"/go/src/github.com/maruel/panicparse/cmd/panic/main.go",
								137,
							),
							newCall(
								"main.panicRace.func2",
								Args{},
								"/go/src/github.com/maruel/panicparse/cmd/panic/main.go",
								154),
						},
					},
					ID:       8,
					First:    true,
					RaceAddr: 0xc000014100,
				},
				{
					State: "running",
					CreatedBy: Stack{
						Calls: []Call{
							newCall(
								"main.panicRace",
								Args{},
								"/go/src/github.com/maruel/panicparse/cmd/panic/main.go",
								150,
							),
							newCall(
								"main.main",
								Args{},
								"/go/src/github.com/maruel/panicparse/cmd/panic/main.go",
								54,
							),
						},
					},
					Stack: Stack{
						Calls: []Call{
							newCall(
								"main.panicDoRaceWrite",
								Args{},
								"/go/src/github.com/maruel/panicparse/cmd/panic/main.go",
								132),
							newCall(
								"main.panicRace.func1",
								Args{},
								"/go/src/github.com/maruel/panicparse/cmd/panic/main.go",
								151),
						},
					},
					ID:        7,
					RaceWrite: true,
					RaceAddr:  0xc000014100,
				},
			},
		},

		{
			name: "RaceHdr1Err",
			in: []string{
				string(raceHeaderFooter),
			},
			prefix: string(raceHeaderFooter),
			err:    io.EOF,
		},

		{
			name: "RaceHdr2Err",
			in: []string{
				string(raceHeaderFooter),
				"",
			},
			// TODO(maruel): This is incorrect.
			prefix: "",
			err:    io.EOF,
		},

		{
			name: "RaceHdr3Err",
			in: []string{
				string(raceHeaderFooter),
				string(raceHeader),
			},
			// TODO(maruel): This is incorrect.
			prefix: "",
			err:    io.EOF,
		},

		{
			name: "RaceHdr4Err",
			in: []string{
				string(raceHeaderFooter),
				string(raceHeader),
				"",
			},
			// TODO(maruel): This is incorrect.
			prefix: "",
			err:    io.EOF,
		},
	}
	for i, line := range data {
		t.Run(fmt.Sprintf("%d-%s", i, line.name), func(t *testing.T) {
			t.Parallel()
			prefix := bytes.Buffer{}
			r := bytes.NewBufferString(strings.Join(line.in, "\n"))
			s, suffix, err := ScanSnapshot(r, &prefix, defaultOpts())
			compareErr(t, line.err, err)
			if line.want == nil {
				if s != nil {
					t.Fatalf("unexpected %v", s)
				}
			} else {
				if s == nil {
					t.Fatalf("expected snapshot")
				}
				compareGoroutines(t, line.want, s.Goroutines)
			}
			compareString(t, line.prefix, prefix.String())
			rest, err := io.ReadAll(r)
			compareErr(t, nil, err)
			compareString(t, line.suffix, string(suffix)+string(rest))
		})
	}
}

func TestScanSnapshotSyntheticTwoSnapshots(t *testing.T) {
	t.Parallel()
	in := bytes.Buffer{}
	in.WriteString("Ya\n")
	in.Write(internaltest.PanicOutputs()["simple"])
	in.WriteString("Ye\n")
	in.Write(internaltest.PanicOutputs()["int"])
	in.WriteString("Yo\n")
	panicParseDir := getPanicParseDir(t)
	ppDir := pathJoin(panicParseDir, "cmd", "panic")

	// First stack:
	prefix := bytes.Buffer{}
	s, suffix, err := ScanSnapshot(&in, &prefix, defaultOpts())
	compareErr(t, nil, err)
	if !s.guessPaths() {
		t.Error("expected success")
	}
	want := []*Goroutine{
		{
			State: "running",
			Stack: Stack{
				Calls: []Call{
					newCallLocal(
						"main.main",
						Args{},
						pathJoin(ppDir, "main.go"),
						76,
					),
				},
			},
			ID:    1,
			First: true,
		},
	}
	compareGoroutines(t, want, s.Goroutines)
	compareString(t, "Ya\nGOTRACEBACK=all\npanic: simple\n\n", prefix.String())

	prefix.Reset()
	r := io.MultiReader(bytes.NewReader(suffix), &in)
	s, suffix, err = ScanSnapshot(r, &prefix, defaultOpts())
	compareErr(t, nil, err)
	if !s.guessPaths() {
		t.Error("expected success")
	}
	// This is a change detector on internal/main.go.
	want = []*Goroutine{
		{
			State: "running",
			Stack: Stack{
				Calls: []Call{
					newCallLocal(
						"main.panicint",
						Args{Values: []Arg{{Value: 42}}},
						pathJoin(ppDir, "main.go"),
						95,
					),
					newCallLocal(
						"main.init.func9",
						Args{},
						pathJoin(ppDir, "main.go"),
						405,
					),
					newCallLocal(
						"main.main",
						Args{},
						pathJoin(ppDir, "main.go"),
						78,
					),
				},
			},
			ID:    1,
			First: true,
		},
	}
	compareGoroutines(t, want, s.Goroutines)
	compareString(t, "Ye\nGOTRACEBACK=all\npanic: 42\n\n", prefix.String())
	compareString(t, "Yo\n", string(suffix))
}

func TestSplitPath(t *testing.T) {
	t.Parallel()
	if p := splitPath(""); p != nil {
		t.Fatalf("expected nil, got: %v", p)
	}
}

func TestGetGOPATHs(t *testing.T) {
	// This test cannot run in parallel.
	t.Setenv("GOPATH", "")
	if p := getGOPATHs(); len(p) != 1 {
		// It's the home directory + /go.
		t.Fatalf("expected only one path: %v", p)
	}

	root := t.TempDir()
	t.Setenv("GOPATH", filepath.Join(root, "a")+string(filepath.ListSeparator)+filepath.Join(root, "b")+string(filepath.Separator))
	if p := getGOPATHs(); len(p) != 2 {
		t.Fatalf("expected two paths: %v", p)
	}
}

// TestGomoduleComplex is an integration test that creates a non-trivial tree
// of go modules using the "replace" statement.
func TestGomoduleComplex(t *testing.T) {
	// This test cannot run in parallel.
	root := t.TempDir()
	var err error

	t.Setenv("GOPATH", filepath.Join(root, "go"))
	t.Setenv("GO111MODULE", "on")
	tree := map[string]string{
		"pkg1/go.mod": "module example.com/pkg1\n" +
			"require (\n" +
			"\texample.com/pkg2 v0.0.1\n" +
			"\texample.com/pkg3 v0.0.1\n" +
			")\n" +
			"replace example.com/pkg2 => ../pkg2\n" +
			// This is kind of a hack to force testing with a package inside GOPATH,
			// since this won't normally work by default.
			"replace example.com/pkg3 => ../go/src/example.com/pkg3\n",
		"pkg1/cmd/main.go": "package main\n" +
			"import \"example.com/pkg1/internal\"\n" +
			"func main() {\n" +
			"\tinternal.CallCallDie()\n" +
			"}\n",
		"pkg1/internal/int.go": "package internal\n" +
			"import \"example.com/pkg2\"\n" +
			"func CallCallDie() {\n" +
			"\tpkg2.CallDie()\n" +
			"}\n",

		"pkg2/go.mod": "module example.com/pkg2\n" +
			"require (\n" +
			"\texample.com/pkg3 v0.0.1\n" +
			")\n" +
			// This is kind of a hack to force testing with a package inside GOPATH,
			// since this won't normally work by default.
			"replace example.com/pkg3 => ../go/src/example.com/pkg3\n",
		"pkg2/src2.go": "package pkg2\n" +
			"import \"example.com/pkg3\"\n" +
			"func CallDie() { pkg3.Die() }\n",

		"go/src/example.com/pkg3/go.mod": "module example.com/pkg3\n",
		"go/src/example.com/pkg3/src3.go": "package pkg3\n" +
			"func Die() { panic(42) }\n",
	}
	createTree(t, root, tree)

	exe := filepath.Join(root, "yo")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if err = internaltest.Compile("./cmd", exe, filepath.Join(root, "pkg1"), true, false); err != nil {
		t.Fatal(err)
	}

	out, err := exec.CommandContext(t.Context(), exe).CombinedOutput()
	if err == nil {
		t.Error("expected failure")
	}
	prefix := bytes.Buffer{}
	s, suffix, err := ScanSnapshot(bytes.NewReader(out), &prefix, defaultOpts())
	compareErr(t, io.EOF, err)
	if !s.guessPaths() {
		t.Error("expected success")
	}
	if s == nil {
		t.Fatal("expected snapshot")
	}
	if s.IsRace() {
		t.Fatal("unexpected race")
	}
	compareString(t, "panic: 42\n\n", prefix.String())
	compareString(t, "", string(suffix))
	wantGOROOT := ""
	compareString(t, wantGOROOT, s.RemoteGOROOT)
	compareString(t, build.Default.GOROOT, strings.ReplaceAll(s.LocalGOROOT, "/", pathSeparator))

	rootRemote := root
	if runtime.GOOS == "windows" {
		// On Windows, we must make the path to be POSIX style.
		rootRemote = strings.ReplaceAll(root, pathSeparator, "/")
	}
	rootLocal := rootRemote
	wantGOPATHs := map[string]string{
		pathJoin(rootRemote, "go"): pathJoin(rootLocal, "go"),
	}
	if diff := cmp.Diff(s.RemoteGOPATHs, wantGOPATHs); diff != "" {
		t.Fatalf("+want/-got: %s", diff)
	}

	// Local go module search is on the path with symlink evaluated on MacOS.
	// This is kind of confusing because it is the "remote" path.
	wantGomods := map[string]string{
		pathJoin(rootRemote, "pkg1"): "example.com/pkg1",
		pathJoin(rootRemote, "pkg2"): "example.com/pkg2",
	}
	if diff := cmp.Diff(s.LocalGomods, wantGomods); diff != "" {
		t.Fatalf("+want/-got: %s", diff)
	}

	want := []*Goroutine{
		{
			State: "running",
			Stack: Stack{
				Calls: []Call{
					{
						Func:          newFunc("example.com/pkg3.Die"),
						Args:          Args{Elided: true},
						RemoteSrcPath: pathJoin(rootRemote, "go", "src", "example.com", "pkg3", "src3.go"),
						Line:          2,
						SrcName:       "src3.go",
						DirSrc:        "pkg3/src3.go",
						LocalSrcPath:  pathJoin(rootLocal, "go", "src", "example.com", "pkg3", "src3.go"),
						RelSrcPath:    "example.com/pkg3/src3.go",
						ImportPath:    "example.com/pkg3",
						Location:      GOPATH,
					},
					{
						Func:          newFunc("example.com/pkg2.CallDie"),
						Args:          Args{Elided: true},
						RemoteSrcPath: pathJoin(rootRemote, "pkg2", "src2.go"),
						Line:          3,
						SrcName:       "src2.go",
						DirSrc:        "pkg2/src2.go",
						// Since this was found locally as a go module using the remote
						// path, this is correct, even if confusing.
						LocalSrcPath: pathJoin(rootRemote, "pkg2", "src2.go"),
						RelSrcPath:   "src2.go",
						ImportPath:   "example.com/pkg2",
						Location:     GoMod,
					},
					{
						Func:          newFunc("example.com/pkg1/internal.CallCallDie"),
						RemoteSrcPath: pathJoin(rootRemote, "pkg1", "internal", "int.go"),
						Line:          2,
						SrcName:       "int.go",
						DirSrc:        "internal/int.go",
						// Since this was found locally as a go module using the remote
						// path, this is correct, even if confusing.
						LocalSrcPath: pathJoin(rootRemote, "pkg1", "internal", "int.go"),
						RelSrcPath:   "internal/int.go",
						ImportPath:   "example.com/pkg1/internal",
						Location:     GoMod,
					},
					{
						Func:          newFunc("main.main"),
						RemoteSrcPath: pathJoin(rootRemote, "pkg1", "cmd", "main.go"),
						Line:          4,
						SrcName:       "main.go",
						DirSrc:        "cmd/main.go",
						// Since this was found locally as a go module using the remote
						// path, this is correct, even if confusing.
						LocalSrcPath: pathJoin(rootRemote, "pkg1", "cmd", "main.go"),
						RelSrcPath:   "cmd/main.go",
						ImportPath:   "example.com/pkg1/cmd",
						Location:     GoMod,
					},
				},
			},
			ID:    1,
			First: true,
		},
	}
	similarGoroutines(t, want, s.Goroutines)
}

func TestGoRun(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	var err error

	p := filepath.Join(root, "main.go")
	content := "package main\nfunc main() { panic(42) }\n"
	if err = os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	c := exec.CommandContext(t.Context(), "go", "run", p)
	out, err := c.CombinedOutput()
	if err == nil {
		t.Fatal("expected failure")
	}
	prefix := bytes.Buffer{}
	s, suffix, err := ScanSnapshot(bytes.NewReader(out), &prefix, defaultOpts())
	compareErr(t, nil, err)
	compareString(t, "panic: 42\n\n", prefix.String())
	compareString(t, "exit status 2\n", string(suffix))
	if s == nil {
		t.Fatal("expected snapshot")
	}
	if runtime.GOOS == "windows" {
		// On Windows, we must make the path to be POSIX style.
		p = strings.ReplaceAll(p, pathSeparator, "/")
	}

	want := []*Goroutine{
		{
			State: "running",
			Stack: Stack{
				Calls: []Call{
					{
						Func: Func{
							Complete:   "main.main",
							ImportPath: "main",
							DirName:    "main",
							Name:       "main",
							IsExported: true,
							IsPkgMain:  true,
						},
						RemoteSrcPath: p,
						Line:          2,
						SrcName:       "main.go",
						DirSrc:        path.Base(path.Dir(p)) + "/main.go",
						ImportPath:    "main",
						Location:      LocationUnknown,
					},
				},
			},
			ID:    1,
			First: true,
		},
	}
	similarGoroutines(t, want, s.Goroutines)

	if !s.guessPaths() {
		t.Error("expected success")
	}
	want[0].Stack.Calls[0].LocalSrcPath = p
	want[0].Stack.Calls[0].RelSrcPath = "main.go"
	// This is not technically true, when using go run there's no need for a
	// go.mod file, but I don't think it's worth handling specifically.
	want[0].Stack.Calls[0].Location = GoMod
	similarGoroutines(t, want, s.Goroutines)
}

// TestPanic runs github.com/maruel/panicparse/v2/cmd/panic with every
// supported panic modes.
func TestPanic(t *testing.T) {
	t.Parallel()
	cmds := internaltest.PanicOutputs()
	want := map[string]int{
		"chan_receive":              2,
		"chan_send":                 2,
		"goroutine_1":               2,
		"goroutine_dedupe_pointers": 101,
		"goroutine_100":             101,
	}

	panicParseDir := getPanicParseDir(t)
	ppDir := pathJoin(panicParseDir, "cmd", "panic")

	// Test runtime code. For those not in "custom", just assert that they
	// succeed.
	custom := map[string]func(*testing.T, *Snapshot, *bytes.Buffer, string){
		"args_elided":         testPanicArgsElided,
		"goroutine_ancestors": testPanicGoroutineAncestors,
		"goroutine_creators":  testPanicGoroutineCreators,
		"goroutine_labels":    testPanicGoroutineLabels,
		"mismatched":          testPanicMismatched,
		"race":                testPanicRace,
		"str":                 testPanicStr,
		"utf8":                testPanicUTF8,
	}
	// Make sure all custom handlers are showing up in cmds.
	for n := range custom {
		if _, ok := cmds[n]; !ok {
			if n == "race" {
				t.Skip("race is unsupported")
			}
			t.Fatalf("untested mode %q:\n%v", n, cmds[n])
		}
	}

	for cmd, data := range cmds {
		t.Run(cmd, func(t *testing.T) {
			t.Parallel()
			prefix := bytes.Buffer{}
			s, suffix, err := ScanSnapshot(bytes.NewReader(data), &prefix, defaultOpts())
			if err != nil && !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			if s == nil {
				t.Fatal("context is nil")
			}
			if !s.guessPaths() {
				t.Fatal("expected GuessPaths to work")
			}
			compareString(t, "", string(suffix))
			if f := custom[cmd]; f != nil {
				f(t, s, &prefix, ppDir)
				return
			}
			e := want[cmd]
			if e == 0 {
				e = 1
			}
			if got := len(s.Goroutines); got != e {
				t.Fatalf("unexpected Goroutines; want %d, got %d", e, got)
			}
		})
	}
}

// TestPanicweb implements the parsing of panicweb output.
//
// panicweb is a separate binary from the rest of panic because importing the
// "net" package causes a background thread to be started, which breaks "panic
// asleep".
func TestPanicweb(t *testing.T) {
	t.Parallel()
	if runtime.GOARCH == "ppc64" || runtime.GOARCH == "ppc64le" {
		t.Skip("https://github.com/maruel/panicparse/issues/66")
	}
	prefix := bytes.Buffer{}
	s, suffix, err := ScanSnapshot(bytes.NewReader(internaltest.PanicwebOutput()), &prefix, defaultOpts())
	if !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if s == nil {
		t.Fatal("snapshot is nil")
	}
	compareString(t, "panic: Here's a snapshot of a normal web server.\n\n", prefix.String())
	compareString(t, "", string(suffix))
	if s.RemoteGOROOT != "" {
		t.Fatalf("unexpected RemoteGOROOT: %q", s.RemoteGOROOT)
	}
	if !s.guessPaths() {
		t.Error("expected success")
	}
	if s.RemoteGOROOT != strings.ReplaceAll(build.Default.GOROOT, "\\", "/") {
		t.Fatalf("RemoteGOROOT mismatch; want:%q got:%q", build.Default.GOROOT, s.RemoteGOROOT)
	}
	if got := len(s.Goroutines); got < 30 {
		t.Fatalf("unexpected Goroutines; want at least 30, got %d", got)
	}
	// The goal here is not to find the exact match since it'll change across
	// OSes and Go versions, but to find some of the expected signatures.
	pwebDir := pathJoin(getPanicParseDir(t), "cmd", "panicweb")
	// Reduce the goroutines and categorize the signatures.
	buckets := s.Aggregate(AnyPointer).Buckets
	types := make([]panicwebSignatureType, 0, len(buckets))
	for _, b := range buckets {
		types = append(types, identifyPanicwebSignature(t, b, pwebDir))
	}
	// Count the expected types.
	if v := pstCount(types, pstUnknown); v != 0 {
		t.Fatalf("found %d unknown signatures", v)
	}
	if v := pstCount(types, pstMain); v != 1 {
		t.Fatalf("found %d pstMain signatures", v)
	}
	if v := pstCount(types, pstURL1handler); v != 1 && v != 2 {
		t.Fatalf("found %d URL1Handler signatures", v)
	}
	if v := pstCount(types, pstURL2handler); v != 1 && v != 2 {
		t.Fatalf("found %d URL2Handler signatures", v)
	}
	if v := pstCount(types, pstClient); v == 0 {
		t.Fatalf("found %d client signatures", v)
	}
	if v := pstCount(types, pstServe); v != 1 {
		t.Fatalf("found %d serve signatures", v)
	}
	if v := pstCount(types, pstColorable); v != 1 {
		t.Fatalf("found %d colorable signatures", v)
	}
	if v := pstCount(types, pstStdlib); v < 3 {
		t.Fatalf("found %d stdlib signatures", v)
	}
}

func TestIsGomodule(t *testing.T) {
	t.Parallel()
	pwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// Our internal functions work with '/' as path separator.
	parts := splitPath(strings.ReplaceAll(pwd, "\\", "/"))
	gmc := gomodCache{}
	root, importPath := gmc.isGoModule(parts)
	if want := strings.Join(parts[:len(parts)-1], "/"); want != root {
		t.Errorf("want: %q, got: %q", want, root)
	}
	if want := "github.com/maruel/panicparse/v2"; want != importPath {
		t.Errorf("want: %q, got: %q", want, importPath)
	}
	got := reModule.FindStringSubmatch("foo\r\nmodule bar\r\nbaz")
	if diff := cmp.Diff([]string{"module bar\r", "bar"}, got); diff != "" {
		t.Fatalf("-want, +got:\n%s", diff)
	}
}

func TestAtou(t *testing.T) {
	t.Parallel()
	if i, b := atou([]byte("a")); i != 0 || b {
		t.Error("oops")
	}
}

func TestTrimLeftSpace(t *testing.T) {
	t.Parallel()
	if trimLeftSpace(nil) != nil {
		t.Error("oops")
	}
}

func TestTrimCurlyBrackets(t *testing.T) {
	t.Parallel()
	data := []struct {
		input                  []byte
		want                   []byte
		wantOpened, wantClosed int
	}{
		{nil, nil, 0, 0},
		{[]byte(""), []byte(""), 0, 0},
		{[]byte("a"), []byte("a"), 0, 0},
		{[]byte("{a"), []byte("a"), 1, 0},
		{[]byte("{{a"), []byte("a"), 2, 0},
		{[]byte("{{a}}"), []byte("a"), 2, 2},
		{[]byte("{a}}"), []byte("a"), 1, 2},
		{[]byte("a}}"), []byte("a"), 0, 2},
		{[]byte("{}"), []byte(""), 1, 1},
		{[]byte("{{}}"), []byte(""), 2, 2},
		// Not expected in practice.
		{[]byte("}{"), []byte("}{"), 0, 0},
		{[]byte("{{}}a{{}}"), []byte("}}a{{"), 2, 2},
	}
	for i, line := range data {
		t.Run(fmt.Sprintf("%d-%s", i, line.input), func(t *testing.T) {
			t.Parallel()
			gotOpened, got, gotClosed := trimCurlyBrackets(line.input)
			if !bytes.Equal(line.want, got) {
				t.Errorf("want %s, got %s", line.want, got)
			}
			equiv := bytes.TrimRight(bytes.TrimLeft(line.input, "{"), "}")
			if !bytes.Equal(line.want, equiv) {
				t.Errorf("want %s, got %s", line.want, got)
			}
			if line.wantOpened != gotOpened {
				t.Errorf("want %d opening curly brackets, got %d", line.wantOpened, gotOpened)
			}
			if line.wantClosed != gotClosed {
				t.Errorf("want %d closing curly brackets, got %d", line.wantClosed, gotClosed)
			}
		})
	}
}

func BenchmarkScanSnapshot(b *testing.B) {
	data := internaltest.StaticPanicwebOutput()
	scan := func(b *testing.B, opts *Opts) {
		b.ReportAllocs()
		for range b.N {
			s, _, err := ScanSnapshot(bytes.NewReader(data), io.Discard, opts)
			if !errors.Is(err, io.EOF) {
				b.Fatal(err)
			}
			if s == nil {
				b.Fatal("missing context")
			}
		}
	}
	b.Run("Guess", func(b *testing.B) {
		opts := defaultOpts()
		opts.GuessPaths = true
		scan(b, opts)
	})
	b.Run("NoGuess", func(b *testing.B) {
		scan(b, defaultOpts())
	})
	// Analyze decodes the arguments of the standard library frames with the
	// local GOROOT sources.
	b.Run("Analyze", func(b *testing.B) {
		scan(b, DefaultOpts())
	})
	b.Run("Passthru", func(b *testing.B) {
		b.ReportAllocs()
		buf := make([]byte, b.N)
		for i := range buf {
			buf[i] = 'i'
			if i%16 == 0 {
				buf[i] = '\n'
			}
		}
		prefix := bytes.Buffer{}
		prefix.Grow(len(buf))
		r := bytes.NewReader(buf)
		opts := defaultOpts()
		b.ResetTimer()
		s, suffix, err := ScanSnapshot(r, &prefix, opts)
		if !errors.Is(err, io.EOF) {
			b.Fatal(err)
		}
		if s != nil {
			b.Fatalf("unexpected %v", s)
		}
		b.StopTimer()
		if !bytes.Equal(prefix.Bytes(), buf) {
			b.Fatal("unexpected prefix")
		}
		if len(suffix) != 0 {
			b.Fatal("unexpected suffix")
		}
	})
}

//

type panicwebSignatureType int

const (
	pstUnknown panicwebSignatureType = iota
	pstMain
	pstURL1handler
	pstURL2handler
	pstClient
	pstServe
	pstColorable
	pstStdlib
)

//

// TestScanSnapshotToolchainRoots keeps standard-library files separate from cached modules.
func TestScanSnapshotToolchainRoots(t *testing.T) {
	t.Parallel()
	packages := []struct{ pkg, file, fn string }{
		{"runtime", "proc.go", "gopark"},
		{"net/http", "server.go", "(*Server).Serve"},
	}
	roots := []string{
		"/remote/go",
		"/remote/gopath/pkg/mod/golang.org/toolchain@v0.0.1-go1.23.0.linux-amd64",
		"C:/Go",
		"C:/gopath/pkg/mod/golang.org/toolchain@v0.0.1-go1.23.0.windows-amd64",
	}
	for _, line := range packages {
		for _, remoteRoot := range roots {
			for _, prefix := range []string{"", "src/", "src/vendor/", "vendor/"} {
				for _, stdlib := range []bool{false, true} {
					for _, withModule := range []bool{false, true} {
						if !withModule && (!stdlib || prefix != "") {
							continue
						}
						t.Run(fmt.Sprintf("%s/%s/%s/stdlib=%t/module=%t", line.pkg, remoteRoot, prefix, stdlib, withModule), func(t *testing.T) {
							t.Parallel()
							root := filepath.ToSlash(t.TempDir())
							gopath := pathJoin(root, "gopath")
							goroot := pathJoin(root, "go")
							module := pathJoin(gopath, "pkg/mod/example.com/library@v1.0.0")
							modulePkg := prefix + line.pkg
							createTree(t, root, map[string]string{
								"go/src/" + line.pkg + "/" + line.file:                                     "package p",
								"gopath/pkg/mod/example.com/library@v1.0.0/" + modulePkg + "/" + line.file: "package p",
							})
							remoteModule := "/remote/gopath/pkg/mod/example.com/library@v1.0.0"
							if strings.HasPrefix(remoteRoot, "C:") {
								remoteModule = "C:/gopath/pkg/mod/example.com/library@v1.0.0"
							}
							input := "goroutine 1 [running]:\n"
							if withModule {
								input += "example.com/library/" + modulePkg + ".Wait(0x1)\n" +
									"\t" + remoteModule + "/" + modulePkg + "/" + line.file + ":1\n"
							}
							if stdlib {
								input += line.pkg + "." + line.fn + "(0x1)\n\t" + remoteRoot + "/src/" + line.pkg + "/" + line.file + ":1\n"
							}
							input += "\n"
							opts := DefaultOpts()
							opts.LocalGOROOT = goroot
							opts.LocalGOPATHs = []string{gopath}
							opts.AnalyzeSources = false
							s, _, err := ScanSnapshot(strings.NewReader(input), io.Discard, opts)
							if !errors.Is(err, io.EOF) {
								t.Fatal(err)
							}
							wantRoot := ""
							if stdlib {
								wantRoot = remoteRoot
							}
							if s.RemoteGOROOT != wantRoot {
								t.Fatalf("standard-library root = %q, want %q", s.RemoteGOROOT, wantRoot)
							}
							calls := s.Goroutines[0].Stack.Calls
							if withModule && (calls[0].Location != GoPkg || calls[0].LocalSrcPath != pathJoin(module, modulePkg, line.file)) {
								t.Fatalf("module was misclassified: %+v", calls[0])
							}
							stdIndex := 0
							if withModule {
								stdIndex = 1
							}
							if stdlib && (calls[stdIndex].Location != Stdlib || calls[stdIndex].LocalSrcPath != pathJoin(goroot, "src", line.pkg, line.file)) {
								t.Fatalf("standard library was misclassified: %+v", calls[stdIndex])
							}
						})
					}
				}
			}
		}
	}
	t.Run("cgo", func(t *testing.T) {
		// The roots come from Go frames only and classify frames of code outside
		// Go by their source path; source analysis does not load their files.
		t.Parallel()
		root := filepath.ToSlash(t.TempDir())
		createTree(t, root, map[string]string{
			"go/src/runtime/asm_amd64.s": "",
			"go/src/runtime/cgocall.go":  "package runtime\n",
			"cgprobe/go.mod":             "module example.com/cgprobe\n",
			"cgprobe/main.go":            "package main\n",
			"cgprobe/c.c":                "int crashC2(int x) { return x; }\n",
			// An existing file outside any module.
			"lib/sleep.c": "void sleep(void) {}\n",
		})
		input := strings.Join([]string{
			"goroutine 1 gp=0x1ada84e781e0 m=0 mp=0x5597a0 [syscall]:",
			"sleep",
			"\t" + root + "/lib/sleep.c:1 pc=0x703ac5358867",
			"non-Go function at pc=0x70b641b01d6f",
			"crashC2",
			"\t" + root + "/cgprobe/c.c:89 pc=0x485c3e",
			"runtime.asmcgocall",
			"\t" + root + "/go/src/runtime/asm_amd64.s:970 pc=0x47e043",
			"runtime.cgocall(0x48584b, 0x1ada84f1be88)",
			"\t" + root + "/go/src/runtime/cgocall.go:167 +0x4b fp=0x1ada84f1be60 sp=0x1ada84f1be28 pc=0x4777ab",
			"main.main()",
			"\t" + root + "/cgprobe/main.go:38 +0xe7 fp=0x1ada84f1beb8 sp=0x1ada84f1be88 pc=0x4855c7",
			"",
		}, "\n")
		opts := DefaultOpts()
		opts.LocalGOROOT = pathJoin(root, "go")
		opts.LocalGOPATHs = nil
		opts.AnalyzeSources = false
		s, _, err := ScanSnapshot(strings.NewReader(input), io.Discard, opts)
		if !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
		if diff := cmp.Diff(map[string]string{pathJoin(root, "cgprobe"): "example.com/cgprobe"}, s.LocalGomods); diff != "" {
			t.Errorf("LocalGomods (-want +got):\n%s", diff)
		}
		type frame struct {
			Name         string
			Location     Location
			LocalSrcPath string
			ImportPath   string
		}
		got := make([]frame, 0, 4)
		for _, c := range s.Goroutines[0].Stack.Calls[:4] {
			got = append(got, frame{c.Func.Name, c.Location, c.LocalSrcPath, c.ImportPath})
		}
		want := []frame{
			{"sleep", LocationUnknown, "", ""},
			{"", LocationUnknown, "", ""},
			{"crashC2", GoMod, pathJoin(root, "cgprobe", "c.c"), "example.com/cgprobe"},
			{"runtime.asmcgocall", Stdlib, pathJoin(root, "go", "src", "runtime", "asm_amd64.s"), "runtime"},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("C frames (-want +got):\n%s", diff)
		}
		c := newCacheAST(s.LocalGOROOT, s.LocalGomods, s.importDirs())
		_ = c.augmentGoroutine(s.Goroutines[0])
		for f := range c.parsed {
			if !strings.HasSuffix(f, ".go") {
				t.Errorf("source analysis loaded %q", f)
			}
		}
	})
	t.Run("ancestors", func(t *testing.T) {
		// Ancestor frames find and take roots like other Go frames; they have no
		// argument, so source analysis does not load their files.
		t.Parallel()
		root := filepath.ToSlash(t.TempDir())
		createTree(t, root, map[string]string{
			"go/src/runtime/mfinal.go": "package runtime\n",
			"probe/go.mod":             "module example.com/probe\n",
			"probe/main.go":            "package main\n\nfunc setup(x *int) {}\n",
			"lib/go.mod":               "module example.com/lib\n",
			"lib/lib.go":               "package lib\n\nfunc Setup(x *int) {}\n",
		})
		input := strings.Join([]string{
			"goroutine 18 [select (no cases)]:",
			"main.setup(0xc000012345)",
			"\t" + root + "/probe/main.go:3 +0xf",
			"runtime.runFinalizers()",
			"\t" + root + "/go/src/runtime/mfinal.go:272 +0x3f7",
			"[originating from goroutine 1]:",
			"runtime.SetFinalizer(...)",
			"\t" + root + "/go/src/runtime/mfinal.go:537 +0x399",
			"example.com/lib.Setup(...)",
			"\t" + root + "/lib/lib.go:3 +0x45",
			"main.main(...)",
			"\t" + root + "/probe/main.go:17 +0x13",
			"",
		}, "\n")
		opts := DefaultOpts()
		opts.LocalGOROOT = pathJoin(root, "go")
		opts.LocalGOPATHs = nil
		s, _, err := ScanSnapshot(strings.NewReader(input), io.Discard, opts)
		if !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
		wantGomods := map[string]string{pathJoin(root, "lib"): "example.com/lib", pathJoin(root, "probe"): "example.com/probe"}
		if diff := cmp.Diff(wantGomods, s.LocalGomods); diff != "" {
			t.Errorf("LocalGomods (-want +got):\n%s", diff)
		}
		type frame struct {
			Name     string
			Location Location
			Args     Args
		}
		calls := s.Goroutines[0].Ancestors[0].Stack.Calls
		got := make([]frame, 0, len(calls))
		for _, c := range calls {
			got = append(got, frame{c.Func.Name, c.Location, c.Args})
		}
		want := []frame{
			{"SetFinalizer", Stdlib, Args{Elided: true}},
			{"Setup", GoMod, Args{Elided: true}},
			{"main", GoMod, Args{Elided: true}},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("ancestor frames (-want +got):\n%s", diff)
		}
		c := newCacheAST(s.LocalGOROOT, s.LocalGomods, s.importDirs())
		_ = c.augmentGoroutine(s.Goroutines[0])
		if diff := cmp.Diff([]string{pathJoin(root, "probe", "main.go")}, slices.Collect(maps.Keys(c.parsed))); diff != "" {
			t.Errorf("parsed files (-want +got):\n%s", diff)
		}
	})
}

func testPanicArgsElided(t *testing.T, s *Snapshot, b *bytes.Buffer, ppDir string) {
	if s.RemoteGOROOT != "" {
		t.Fatalf("RemoteGOROOT is %q", s.RemoteGOROOT)
	}
	if b.String() != "GOTRACEBACK=all\npanic: 1\n\n" {
		t.Fatalf("output: %q", b.String())
	}
	want := []*Goroutine{
		{
			State: "running",
			Stack: Stack{
				Calls: []Call{
					newCallLocal(
						"main.panicArgsElided",
						Args{
							Values: []Arg{{Value: 1}, {Value: 2}, {Value: 3}, {Value: 4}, {Value: 5}, {Value: 6}, {Value: 7}, {Value: 8}, {Value: 9}, {Value: 10}},
							Elided: true,
						},
						pathJoin(ppDir, "main.go"),
						58),
					newCallLocal("main.init.func1", Args{}, pathJoin(ppDir, "main.go"), 134),
					newCallLocal("main.main", Args{}, pathJoin(ppDir, "main.go"), 340),
				},
			},
			ID:    1,
			First: true,
		},
	}
	similarGoroutines(t, want, s.Goroutines)
}

func testPanicGoroutineAncestors(t *testing.T, s *Snapshot, _ *bytes.Buffer, ppDir string) {
	if got := len(s.Goroutines); got != 7 {
		t.Fatalf("want 7 goroutines, got %d", got)
	}
	// The runtime records an ancestor when it creates a goroutine, so they do
	// not depend on scheduling, unlike the stacks of the goroutines.
	mainGo := pathJoin(ppDir, "main.go")
	root := Ancestor{
		Stack: Stack{
			Calls: []Call{
				newCallLocal("main.panicGoroutineCreators", Args{Elided: true}, mainGo, 205),
				newCallLocal("main.panicGoroutineAncestors", Args{Elided: true}, mainGo, 197),
				newCallLocal("main.main", Args{Elided: true}, mainGo, 79),
			},
		},
	}
	parent := Ancestor{
		Stack: Stack{
			Calls: []Call{
				newCallLocal("main.spawnSleepers", Args{Elided: true}, mainGo, 219),
				newCallLocal("main.panicGoroutineCreators.func1", Args{Elided: true}, mainGo, 207),
			},
		},
		CreatedBy: Stack{
			Calls: []Call{newCallLocal("main.panicGoroutineCreators", Args{}, mainGo, 205)},
		},
	}
	var parents, creators []int
	for _, g := range s.Goroutines {
		if g.ID == 1 {
			if g.Ancestors != nil {
				t.Errorf("goroutine 1: unexpected ancestors %v", g.Ancestors)
			}
			continue
		}
		want := []Ancestor{root}
		var wantIDs []int
		switch f := g.CreatedBy.Calls[0].Func.Complete; f {
		case "main.panicGoroutineCreators":
			parents = append(parents, g.ID)
		case "main.spawnSleepers":
			want = []Ancestor{parent, root}
			wantIDs = []int{1}
			creators = append(creators, g.CreatorID)
		default:
			t.Fatalf("goroutine %d: unexpected creator %q", g.ID, f)
		}
		if diff := cmp.Diff(want, g.Ancestors); diff != "" {
			t.Errorf("goroutine %d: Ancestors mismatch (-want +got):\n%s", g.ID, diff)
		}
		if diff := cmp.Diff(wantIDs, g.AncestorCreatorIDs); diff != "" {
			t.Errorf("goroutine %d: AncestorCreatorIDs mismatch (-want +got):\n%s", g.ID, diff)
		}
	}
	slices.Sort(parents)
	slices.Sort(creators)
	if len(creators) != 4 || !slices.Equal(parents, slices.Compact(creators)) {
		t.Fatalf("want 4 goroutines created by %v, got %v", parents, creators)
	}
}

func testPanicGoroutineCreators(t *testing.T, s *Snapshot, _ *bytes.Buffer, _ string) {
	if got := len(s.Goroutines); got != 7 {
		t.Fatalf("want 7 goroutines, got %d", got)
	}
	var parents, creators []int
	for _, g := range s.Goroutines {
		calls := slices.Concat(g.Stack.Calls, g.CreatedBy.Calls)
		for i := range calls {
			if f := calls[i].Func.Complete; strings.Contains(f, " ") {
				t.Errorf("goroutine %d: Func.Complete %q holds a space", g.ID, f)
			}
		}
		if g.ID == 1 {
			continue
		}
		switch f := g.CreatedBy.Calls[0].Func.Complete; f {
		case "main.panicGoroutineCreators":
			if g.CreatorID != 1 {
				t.Errorf("goroutine %d: want CreatorID 1, got %d", g.ID, g.CreatorID)
			}
			parents = append(parents, g.ID)
		case "main.spawnSleepers":
			creators = append(creators, g.CreatorID)
		default:
			t.Errorf("goroutine %d: unexpected creator %q", g.ID, f)
		}
	}
	slices.Sort(parents)
	slices.Sort(creators)
	if len(creators) != 4 || !slices.Equal(parents, slices.Compact(slices.Clone(creators))) {
		t.Fatalf("want 4 goroutines created by %v, got %v", parents, creators)
	}
	// A goroutine dumped before it sleeps lands in another bucket, so only the
	// union of the buckets' creators is stable.
	got := map[string][]int{}
	for _, b := range s.Aggregate(AnyPointer).Buckets {
		if len(b.CreatedBy.Calls) != 0 {
			f := b.CreatedBy.Calls[0].Func.Complete
			got[f] = append(got[f], b.CreatorIDs...)
		}
	}
	for f, ids := range got {
		slices.Sort(ids)
		got[f] = slices.Compact(ids)
	}
	want := map[string][]int{"main.panicGoroutineCreators": {1}, "main.spawnSleepers": parents}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("Bucket.CreatorIDs mismatch (-want +got):\n%s", diff)
	}
}

func testPanicGoroutineLabels(t *testing.T, s *Snapshot, _ *bytes.Buffer, _ string) {
	want := [][]Label{
		{
			{Key: "", Value: "empty key"},
			{Key: "back\\slash", Value: "br}ace"},
			{Key: "bad", Value: "\xff\x7f\ufffd"},
			{Key: "co:lon", Value: "com,ma"},
			{Key: "empty", Value: ""},
			{Key: "new\nline", Value: "t\tab"},
			{Key: "plain", Value: "a.b/c_d"},
			{Key: "sp ace", Value: "q\"uote"},
			{Key: "é", Value: "\u975e\U0001f600"},
		},
		{{Key: "brack]et", Value: "{x: y}"}},
	}
	// Goroutine IDs and order depend on scheduling, so compare the sorted sets.
	cmpSets := func(a, b []Label) int { return len(b) - len(a) }
	var got [][]Label
	for _, g := range s.Goroutines {
		if g.Labels != nil {
			got = append(got, g.Labels)
		}
	}
	slices.SortFunc(got, cmpSets)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("Goroutine.Labels mismatch (-want +got):\n%s", diff)
	}
	got = nil
	for _, b := range s.Aggregate(AnyPointer).Buckets {
		if b.Labels != nil {
			got = append(got, b.Labels)
		}
	}
	slices.SortFunc(got, cmpSets)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("Bucket.Labels mismatch (-want +got):\n%s", diff)
	}
}

func testPanicMismatched(t *testing.T, s *Snapshot, b *bytes.Buffer, ppDir string) {
	if s.RemoteGOROOT != "" {
		t.Fatalf("RemoteGOROOT is %q", s.RemoteGOROOT)
	}
	if b.String() != "GOTRACEBACK=all\npanic: 42\n\n" {
		t.Fatalf("output: %q", b.String())
	}
	ver := "/v2"
	if !internaltest.IsUsingModules() {
		ver = ""
	}
	want := []*Goroutine{
		{
			State: "running",
			Stack: Stack{
				Calls: []Call{
					newCallLocal(
						// This is important to note here that the Go runtime prints out
						// the package path, and not the package name.
						//
						// Here the package name is "correct". There is no way to deduce
						// this from the stack trace.
						"github.com/maruel/panicparse"+ver+"/cmd/panic/internal/incorrect.Panic",
						Args{},
						pathJoin(ppDir, "internal", "incorrect", "correct.go"),
						7),
					newCallLocal("main.init.func20", Args{}, pathJoin(ppDir, "main.go"), 314),
					newCallLocal("main.main", Args{}, pathJoin(ppDir, "main.go"), 340),
				},
			},
			ID:    1,
			First: true,
		},
	}
	similarGoroutines(t, want, s.Goroutines)
}

func testPanicRace(t *testing.T, s *Snapshot, b *bytes.Buffer, ppDir string) {
	if s.RemoteGOROOT != "" {
		t.Fatalf("RemoteGOROOT is %q", s.RemoteGOROOT)
	}
	if b.String() != "GOTRACEBACK=all\n" {
		t.Fatalf("output: %q", b.String())
	}
	want := []*Goroutine{
		{
			State: "running",
			CreatedBy: Stack{
				Calls: []Call{
					newCallLocal(
						"main.panicRace",
						Args{},
						pathJoin(ppDir, "main.go"),
						151,
					),
					newCallLocal(
						"main.main",
						Args{},
						pathJoin(ppDir, "main.go"),
						78,
					),
				},
			},
			Stack: Stack{
				Calls: []Call{
					newCallLocal(
						"main.panicDoRaceRead",
						Args{},
						pathJoin(ppDir, "main.go"),
						150),
					newCallLocal(
						"main.panicRace.func2",
						Args{},
						pathJoin(ppDir, "main.go"),
						135),
				},
			},
			RaceAddr: pointer,
		},
		{
			State: "running",
			CreatedBy: Stack{
				Calls: []Call{
					newCallLocal(
						"main.panicRace",
						Args{},
						pathJoin(ppDir, "main.go"),
						151,
					),
					newCallLocal(
						"main.main",
						Args{},
						pathJoin(ppDir, "main.go"),
						78,
					),
				},
			},
			Stack: Stack{
				Calls: []Call{
					newCallLocal(
						"main.panicDoRaceWrite",
						Args{},
						pathJoin(ppDir, "main.go"),
						145),
					newCallLocal(
						"main.panicRace.func1",
						Args{},
						pathJoin(ppDir, "main.go"),
						132),
				},
			},
			RaceWrite: true,
			RaceAddr:  pointer,
		},
	}
	// IDs are not deterministic, so zap them too but take them for the race
	// detector first.
	for i, g := range s.Goroutines {
		g.ID = i + 1
		if g.RaceAddr > 4*1024*1024 {
			g.RaceAddr = pointer
		}
	}
	// Sometimes the read is detected first.
	if s.Goroutines[0].RaceWrite {
		want[0], want[1] = want[1], want[0]
	}
	// These fields are order-dependent, so set them last.
	want[0].ID = 1
	want[1].ID = 2
	want[0].First = true
	want[1].First = false
	similarGoroutines(t, want, s.Goroutines)
}

func testPanicStr(t *testing.T, s *Snapshot, b *bytes.Buffer, ppDir string) {
	if s.RemoteGOROOT != "" {
		t.Fatalf("RemoteGOROOT is %q", s.RemoteGOROOT)
	}
	if b.String() != "GOTRACEBACK=all\npanic: allo\n\n" {
		t.Fatalf("output: %q", b.String())
	}
	want := []*Goroutine{
		{
			State: "running",
			Stack: Stack{
				Calls: []Call{
					newCallLocal(
						"main.panicstr",
						Args{Values: []Arg{{IsAggregate: true, Fields: Args{
							Values: []Arg{{Value: 0x123456, IsPtr: true}, {Value: 4}},
						}}}},
						pathJoin(ppDir, "main.go"),
						50),
					newCallLocal("main.init.func19", Args{}, pathJoin(ppDir, "main.go"), 307),
					newCallLocal("main.main", Args{}, pathJoin(ppDir, "main.go"), 340),
				},
			},
			ID:    1,
			First: true,
		},
	}
	similarGoroutines(t, want, s.Goroutines)
}

func testPanicUTF8(t *testing.T, s *Snapshot, b *bytes.Buffer, ppDir string) {
	if s.RemoteGOROOT != "" {
		t.Fatalf("RemoteGOROOT is %q", s.RemoteGOROOT)
	}
	if b.String() != "GOTRACEBACK=all\npanic: 42\n\n" {
		t.Fatalf("output: %q", b.String())
	}
	ver := "/v2"
	if !internaltest.IsUsingModules() {
		ver = ""
	}
	want := []*Goroutine{
		{
			State: "running",
			Stack: Stack{
				Calls: []Call{
					newCallLocal(
						// This is important to note here the inconsistency in the Go
						// runtime stack generator. The path is escaped, but symbols are
						// not.
						"github.com/maruel/panicparse"+ver+"/cmd/panic/internal/utf8.(*Strùct).Pànic",
						Args{Values: []Arg{{Value: 1, IsInaccurate: true}}},
						// See TestCallUTF8 in stack_test.go for exercising the methods on
						// Call in this situation.
						pathJoin(ppDir, "internal", "utf8", "utf8.go"),
						10),
					newCallLocal("main.init.func21", Args{}, pathJoin(ppDir, "main.go"), 322),
					newCallLocal("main.main", Args{}, pathJoin(ppDir, "main.go"), 340),
				},
			},
			ID:    1,
			First: true,
		},
	}
	similarGoroutines(t, want, s.Goroutines)
}

func pstCount(s []panicwebSignatureType, t panicwebSignatureType) int {
	i := 0
	for _, v := range s {
		if v == t {
			i++
		}
	}
	return i
}

// identifyPanicwebSignature tries to assign one of the predefined signature to
// the bucket provided.
//
// One challenge is that the path will be different depending if this test is
// run within GOPATH or outside.
func identifyPanicwebSignature(t *testing.T, b *Bucket, pwebDir string) panicwebSignatureType {
	ver := ""
	if !isInGOPATH {
		ver = "/v2"
	}

	// The first bucket (the one calling panic()) is deterministic.
	if b.First {
		if len(b.IDs) != 1 {
			t.Fatal("first bucket is not correct")
			return pstUnknown
		}
		want := Signature{
			State: "running",
			Stack: Stack{
				Calls: []Call{
					newCallLocal("main.main", Args{}, pathJoin(pwebDir, "main.go"), 80),
				},
			},
		}
		similarSignatures(t, &want, &b.Signature)
		return pstMain
	}

	// We should find exactly 10 sleeping routines in the URL1Handler handler
	// signature and 3 in URL2Handler.
	if s := b.Stack.Calls[0].Func.Name; s == "URL1Handler" || s == "URL2Handler" {
		if b.State != "chan receive" {
			t.Fatalf("suspicious: %#v", b)
			return pstUnknown
		}
		if b.Stack.Calls[0].ImportPath != "github.com/maruel/panicparse"+ver+"/cmd/panicweb/internal" {
			t.Fatalf("suspicious: %q\n%#v", b.Stack.Calls[0].ImportPath, b)
			return pstUnknown
		}
		if b.Stack.Calls[0].SrcName != "internal.go" {
			t.Fatalf("suspicious: %#v", b)
			return pstUnknown
		}
		if b.CreatedBy.Calls[0].SrcName != "server.go" {
			t.Fatalf("suspicious: %#v", b)
			return pstUnknown
		}
		if b.CreatedBy.Calls[0].ImportPath != "net/http" {
			t.Fatalf("suspicious: %#v", b)
			return pstUnknown
		}
		if b.CreatedBy.Calls[0].Func.Name != "(*Server).Serve" {
			t.Fatalf("suspicious: %#v", b)
			return pstUnknown
		}
		if s == "URL1Handler" {
			return pstURL1handler
		}
		return pstURL2handler
	}

	// Find the client goroutine signatures. For the client, it is likely that
	// they haven't all bucketed perfectly.
	if b.CreatedBy.Calls[0].ImportPath == "github.com/maruel/panicparse"+ver+"/cmd/panicweb/internal" && b.CreatedBy.Calls[0].Func.Name == "GetAsync" {
		// TODO(maruel): More checks.
		return pstClient
	}

	// Now find the two goroutine started by main.
	if b.CreatedBy.Calls[0].ImportPath == "github.com/maruel/panicparse"+ver+"/cmd/panicweb" && b.CreatedBy.Calls[0].Func.ImportPath == "main" && b.CreatedBy.Calls[0].Func.Name == "main" {
		if b.State == "IO wait" {
			return pstServe
		}
		if b.State == "chan receive" {
			// Warning: This is brittle and will fail whenever go-colorable is
			// updated so only check the string minimum here.
			if !b.Locked {
				t.Fatal("expected Locked")
			}
			// This is a change detector on internal/main.go.
			want := Stack{Calls: []Call{newCallLocal("main.main", Args{}, pathJoin(pwebDir, "main.go"), 148)}}
			compareStacks(t, &b.CreatedBy, &want)
			for i := range b.Stack.Calls {
				if strings.HasPrefix(b.Signature.Stack.Calls[i].ImportPath, "github.com/mattn/go-colorable") {
					return pstColorable
				}
			}
			t.Fatalf("failed to find go-colorable\n%# v", b.Stack.Calls)
		}
		// That's the unix.Nanosleep() or windows.SleepEx() call.
		if b.State == "syscall" {
			{
				want := Stack{
					Calls: []Call{
						newCallLocal("main.main", Args{}, pathJoin(pwebDir, "main.go"), 63),
					},
				}
				zapStacks(t, &want, &b.CreatedBy)
				compareStacks(t, &want, &b.CreatedBy)
			}
			if l := len(b.IDs); l != 1 {
				t.Fatalf("expected 1 goroutine for the signature, got %d", l)
			}
			if runtime.GOOS == "windows" {
				if got, want := len(b.Stack.Calls), 5; got != want {
					t.Fatalf("expected %d calls, got %d", want, got)
				}
				if s := b.Stack.Calls[0].RelSrcPath; s != "runtime/syscall_windows.go" {
					t.Fatalf("expected %q file, got %q", "runtime/syscall_windows.go", s)
				}
			} else {
				if l := len(b.Stack.Calls); l != 4 {
					t.Fatalf("expected %d calls, got %d", 4, l)
				}
				s := b.Stack.Calls[0].RelSrcPath
				if !strings.HasPrefix(s, "syscall") && !strings.HasSuffix(s, ".go") {
					t.Fatalf("expected syscall go file, got %q", s)
				}
			}
			// Process the golang.org/x/sys call specifically.
			callIdx := 1
			importPath := "golang.org/x/sys/unix"
			fn := "Nanosleep"
			mainOS := "main_unix.go"
			prefix := "golang.org/x/sys@"
			expectVersion := true
			usingModules := internaltest.IsUsingModules()
			if !usingModules {
				// Assert that there's no version by including the trailing /.
				prefix = "golang.org/x/sys/"
				expectVersion = false
			}
			if runtime.GOOS == "windows" {
				// SleepEx is preceded by syscall.syscalln and syscall.SyscallN.
				callIdx = 2
				importPath = "golang.org/x/sys/windows"
				fn = "SleepEx"
				mainOS = "main_windows.go"
			}
			if b.Stack.Calls[callIdx].Func.ImportPath != importPath || b.Stack.Calls[callIdx].Func.Name != fn {
				t.Fatalf("expected %q & %q, got %#v", importPath, fn, b.Stack.Calls[callIdx].Func)
			}
			if !strings.HasPrefix(b.Stack.Calls[callIdx].RelSrcPath, prefix) {
				t.Fatalf("expected %q, got %q", prefix, b.Stack.Calls[callIdx].RelSrcPath)
			}
			if expectVersion {
				// Assert that it's using v0.1.0 format.
				ver, _, _ := strings.Cut(b.Stack.Calls[callIdx].RelSrcPath[len(prefix):], "/")
				re := regexp.MustCompile(`^v\d+\.\d+\.\d+$`)
				if !re.MatchString(ver) {
					t.Fatalf("unexpected version string %q", ver)
				}
			}
			{
				want := []Call{
					newCallLocal("main.sysHang", Args{}, pathJoin(pwebDir, mainOS), 12),
					newCallLocal(
						"main.main.func3",
						Args{},
						pathJoin(pwebDir, "main.go"),
						65),
				}
				got := b.Stack.Calls[callIdx+1:]
				for i := range want {
					zapCalls(t, &want[i], &got[i])
				}
				if diff := cmp.Diff(want, got); diff != "" {
					t.Fatalf("rest of stack mismatch (-want +got):\n%s", diff)
				}
			}
			return pstStdlib
		}
		t.Fatalf("suspicious: %# v", b)
		return pstUnknown
	}

	// The rest should all be created with internal threads.
	if b.CreatedBy.Calls[0].Location == Stdlib {
		return pstStdlib
	}

	t.Logf("CreatedBy import: %s", b.CreatedBy.Calls[0].ImportPath)
	t.Logf("CreatedBy:\n%#v", b.CreatedBy)
	t.Fatalf("unexpected thread started by non-stdlib:\n%#v", b.Stack.Calls)
	return pstUnknown
}

func defaultOpts() *Opts {
	o := DefaultOpts()
	o.GuessPaths = false
	o.AnalyzeSources = false
	return o
}

// getPanicParseDir returns the path to the root directory of panicparse
// package, using "/" as path separator.
func getPanicParseDir(t *testing.T) string {
	// We assume that the working directory is the directory containing this
	// source. In Go test framework, this normally holds true. If this ever
	// becomes false, let's fix this.
	thisDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// "/" is used even on Windows in the stack trace, return in this format to
	// simply our life.
	return strings.ReplaceAll(filepath.Dir(thisDir), "\\", "/")
}

func createTree(t *testing.T, root string, tree map[string]string) {
	for path, content := range tree {
		p := filepath.Join(root, strings.ReplaceAll(path, "/", pathSeparator))
		b := filepath.Dir(p)
		if err := os.MkdirAll(b, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
