// Copyright 2018 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Tests snapshot scanning, grouping, source analysis, module paths, and panics.

package stack

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"go/build"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/maruel/panicparse/v2/internal/internaltest"
)

func TestScanSnapshot(t *testing.T) {
	t.Parallel()
	t.Run("Err", func(t *testing.T) {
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
	})
	t.Run("Single", func(t *testing.T) {
		t.Parallel()
		// Captured from go1.27.5.
		created := "goroutine 21 [running]:\n" +
			"runtime/debug.Stack()\n" +
			"\t/goroot/src/runtime/debug/stack.go:26 +0x5e\n" +
			"main.f(0x1)\n" +
			"\t/gopath/src/probe/main.go:15 +0x7b\n" +
			"created by main.mid in goroutine 7\n" +
			"\t/gopath/src/probe/main.go:18 +0x4f\n"
		mainOnly := "goroutine 1 [running]:\n" +
			"runtime/debug.Stack()\n" +
			"\t/goroot/src/runtime/debug/stack.go:26 +0x5e\n" +
			"main.main()\n" +
			"\t/gopath/src/probe/main.go:25 +0x6c\n"
		// Captured from go1.27.5 with GODEBUG=tracebackancestors=5.
		ancestors := created +
			"[originating from goroutine 7]:\n" +
			"main.mid(...)\n" +
			"\t/gopath/src/probe/main.go:18 +0x4f\n" +
			"created by main.main\n" +
			"\t/gopath/src/probe/main.go:22 +0x49\n" +
			"[originating from goroutine 1]:\n" +
			"main.main(...)\n" +
			"\t/gopath/src/probe/main.go:23 +0x49\n"
		// check scans one snapshot that ends without an error.
		check := func(t *testing.T, r io.Reader, ancestors int, suffix string) {
			s, got, err := ScanSnapshot(r, io.Discard, defaultOpts())
			if err != nil {
				t.Fatal(err)
			}
			if s == nil || len(s.Goroutines) != 1 {
				t.Fatalf("want one goroutine, got %v", s)
			}
			g := s.Goroutines[0]
			if len(g.Stack.Calls) != 2 || len(g.Ancestors) != ancestors {
				t.Fatalf("got %d calls and %d ancestors, want 2 and %d", len(g.Stack.Calls), len(g.Ancestors), ancestors)
			}
			compareString(t, suffix, string(got))
		}
		data := []struct {
			name      string
			in        string
			ancestors int
		}{
			{"Created", created, 0},
			{"Main", mainOnly, 0},
			{"Ancestors", ancestors, 2},
		}
		for _, line := range data {
			t.Run(line.name, func(t *testing.T) {
				t.Parallel()
				t.Run("Open", func(t *testing.T) {
					t.Parallel()
					check(t, io.MultiReader(strings.NewReader(line.in), blockedReader{}), line.ancestors, "")
				})
				t.Run("Blank", func(t *testing.T) {
					t.Parallel()
					next := "\n" + created
					check(t, strings.NewReader(line.in+next), line.ancestors, next)
				})
				t.Run("Split", func(t *testing.T) {
					t.Parallel()
					for i := 1; i < len(line.in); i++ {
						want := line.ancestors
						// A short read that ends a section hides the next ancestor.
						if n := strings.Count(line.in[i:], "[originating"); n != 0 && strings.HasPrefix(line.in[i:], "[originating") {
							want -= n
						}
						r := io.MultiReader(strings.NewReader(line.in[:i]), strings.NewReader(line.in[i:]), blockedReader{})
						check(t, r, want, "")
					}
				})
			})
		}
		t.Run("Recursive", func(t *testing.T) {
			t.Parallel()
			in := mainOnly + "main.g()\n\t/gopath/src/probe/main.go:30 +0x1a\nmain.main()\n\t/gopath/src/probe/main.go:26 +0x6c\n"
			s, _, err := ScanSnapshot(io.MultiReader(strings.NewReader(in), blockedReader{}), io.Discard, defaultOpts())
			if err != nil {
				t.Fatal(err)
			}
			if got := len(s.Goroutines[0].Stack.Calls); got != 4 {
				t.Fatalf("got %d calls, want 4", got)
			}
		})
		// The first frame of these dumps is a closure named by the compiler.
		for _, http2 := range []bool{false, true} {
			t.Run(fmt.Sprintf("HTTP2=%t", http2), func(t *testing.T) {
				t.Parallel()
				logs := make(chanWriter, 1)
				s := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") }))
				s.Config.ErrorLog = log.New(logs, "", 0)
				s.EnableHTTP2 = http2
				s.StartTLS()
				t.Cleanup(s.Close)
				req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, s.URL, http.NoBody)
				if err != nil {
					t.Fatal(err)
				}
				if resp, err := s.Client().Do(req); err == nil {
					_ = resp.Body.Close()
					t.Fatal("expected the connection to be aborted")
				}
				r := io.MultiReader(bytes.NewReader(<-logs), blockedReader{})
				prefix := bytes.Buffer{}
				snap, suffix, err := ScanSnapshot(r, &prefix, defaultOpts())
				if err != nil {
					t.Fatal(err)
				}
				if snap == nil || len(snap.Goroutines) != 1 || len(snap.Goroutines[0].CreatedBy.Calls) != 1 || len(suffix) != 0 {
					t.Fatalf("unexpected snapshot %v, suffix %q", snap, suffix)
				}
				if got := strings.HasPrefix(prefix.String(), "http2: "); got != http2 {
					t.Fatalf("unexpected protocol: %q", prefix.String())
				}
			})
		}
	})
	t.Run("Synthetic", func(t *testing.T) {
		t.Parallel()
		// Captured from go1.27.5: calls from main, stdlib and a third party
		// module whose last path element holds a dot.
		reflectPanic := []string{
			"panic: reflect.Set: value of type string is not assignable to type int",
			"",
			"goroutine 1 [running]:",
			"reflect.Value.assignTo({0x547468?, 0x499660?, 0x356d2090ed98?}, {0x490fd4, 0xb}, 0x5476a8, 0x0)",
			"\t/goroot/src/reflect/value.go:3256 +0x288",
			"reflect.Value.Set({0x5476a8?, 0x356d208600e8?, 0x356d2090ee38?}, {0x547468?, 0x499660?, 0x13?})",
			"\t/goroot/src/reflect/value.go:2171 +0xe6",
			"gopkg.in/yaml%2ev2.handleErr(0x75c1050fbda0?)",
			"\t/gopath/pkg/mod/gopkg.in/yaml.v2@v2.4.0/yaml.go:8 +0x72",
			"gopkg.in/yaml%2ev2.Unmarshal()",
			"\t/gopath/pkg/mod/gopkg.in/yaml.v2@v2.4.0/yaml.go:13 +0x1e",
			"main.main()",
			"\t/gopath/src/probe/main.go:26 +0x325",
			"",
		}
		// mainAt returns goroutine 1 running main.main at line.
		mainAt := func(line int) []*Goroutine {
			return []*Goroutine{
				{
					State: "running",
					Stack: Stack{
						Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", line)},
					},
					ID:    1,
					First: true,
				},
			}
		}
		reflectWant := []*Goroutine{
			{
				State: "running",
				Stack: Stack{
					Calls: []Call{
						newCall(
							"reflect.Value.assignTo",
							Args{Values: []Arg{
								{IsAggregate: true, Fields: Args{Values: []Arg{
									{Value: 0x547468, Name: "#2", IsPtr: true, IsInaccurate: true},
									{Value: 0x499660, Name: "#1", IsPtr: true, IsInaccurate: true},
									stale(ptr64(0x356d2090ed98, "")),
								}}},
								{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 0x490fd4, IsPtr: true}, {Value: 0xb}}}},
								{Value: 0x5476a8, Name: "#3", IsPtr: true},
								{},
							}},
							"/goroot/src/reflect/value.go",
							3256),
						newCall(
							"reflect.Value.Set",
							Args{Values: []Arg{
								{IsAggregate: true, Fields: Args{Values: []Arg{
									{Value: 0x5476a8, Name: "#3", IsPtr: true, IsInaccurate: true},
									stale(ptr64(0x356d208600e8, "")),
									stale(ptr64(0x356d2090ee38, "")),
								}}},
								{IsAggregate: true, Fields: Args{Values: []Arg{
									{Value: 0x547468, Name: "#2", IsPtr: true, IsInaccurate: true},
									{Value: 0x499660, Name: "#1", IsPtr: true, IsInaccurate: true},
									{Value: 0x13, IsInaccurate: true},
								}}},
							}},
							"/goroot/src/reflect/value.go",
							2171),
						newCall(
							"gopkg.in/yaml%2ev2.handleErr",
							Args{Values: []Arg{stale(ptr64(0x75c1050fbda0, ""))}},
							"/gopath/pkg/mod/gopkg.in/yaml.v2@v2.4.0/yaml.go",
							8),
						newCall(
							"gopkg.in/yaml%2ev2.Unmarshal",
							Args{},
							"/gopath/pkg/mod/gopkg.in/yaml.v2@v2.4.0/yaml.go",
							13),
						newCall("main.main", Args{}, "/gopath/src/probe/main.go", 26),
					},
				},
				ID:    1,
				First: true,
			},
		}
		t.Run("valid", func(t *testing.T) {
			t.Parallel()
			data := []struct {
				name   string
				in     []string
				prefix string
				suffix string
				// eof is set when ScanSnapshot consumes all of the input.
				eof  bool
				want []*Goroutine
			}{
				{
					name: "Nothing",
					eof:  true,
				},

				{
					name:   "NothingEmpty",
					in:     make([]string, 111),
					prefix: strings.Repeat("\n", 110),
					eof:    true,
				},

				{
					name:   "NothingLong",
					in:     []string{strings.Repeat("a", bufio.MaxScanTokenSize+10)},
					prefix: strings.Repeat("a", bufio.MaxScanTokenSize+10),
					eof:    true,
				},

				// A long first line is ignored. It is to guard against
				// https://github.com/maruel/panicparse/issues/17.
				{
					name:   "long,main,stdlib,third",
					in:     append([]string{strings.Repeat("a", bufio.MaxScanTokenSize+1)}, reflectPanic...),
					prefix: strings.Repeat("a", bufio.MaxScanTokenSize+1) + "\npanic: reflect.Set: value of type string is not assignable to type int\n\n",
					eof:    true,
					want:   reflectWant,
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
					eof:    true,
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
					eof:    true,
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
					eof: true,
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
					eof: true,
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
					eof: true,
				},

				// Captured from go1.27.5 with GOTRACEBACK=system: a goroutine that has not
				// started yet is at the entry of its function, so the runtime prints no
				// offset.
				{
					name: "Assembly",
					in: []string{
						"goroutine 18 gp=0x185d68a901e0 m=nil [runnable]:",
						"main.notStarted()",
						"\t/gopath/src/probe/main.go:12 fp=0x185d6899afe0 sp=0x185d6899afd8 pc=0x48f6a0",
						"runtime.goexit({})",
						"\t/goroot/src/runtime/asm_amd64.s:1264 +0x1 fp=0x185d6899afe8 sp=0x185d6899afe0 pc=0x47fec1",
						"created by main.main in goroutine 1",
						"\t/gopath/src/probe/main.go:28 +0x42f",
						"",
					},
					eof: true,
					want: []*Goroutine{
						{
							State: "runnable",
							CreatedBy: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 28)},
							},
							Stack: Stack{
								Calls: []Call{
									newCall("main.notStarted", Args{}, "/gopath/src/probe/main.go", 12),
									newCall("runtime.goexit", Args{Values: []Arg{{IsAggregate: true}}}, "/goroot/src/runtime/asm_amd64.s", 1264),
								},
							},
							ID:        18,
							CreatorID: 1,
							First:     true,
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
						"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:9 +0x1d",
						"",
					},
					prefix: "panic: reflect.Set: value of type\n\n",
					eof:    true,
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

				// Captured from go1.27.5, frames removed around the marker.
				{
					name: "Elided",
					in: []string{
						"goroutine 6 [sleep]:",
						"main.recurse(0x30)",
						"\t/gopath/src/probe/main.go:20 +0x3a",
						"...12 frames elided...",
						"main.recurse(0x3d)",
						"\t/gopath/src/probe/main.go:20 +0x3a",
						"created by main.main in goroutine 1",
						"\t/gopath/src/probe/main.go:36 +0x558",
						"",
					},
					eof: true,
					want: []*Goroutine{
						{
							State: "sleep",
							CreatedBy: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 36)},
							},
							Stack: Stack{
								Calls: []Call{
									newCall("main.recurse", Args{Values: []Arg{{Value: 0x30}}}, "/gopath/src/probe/main.go", 20),
									newCall("main.recurse", Args{Values: []Arg{{Value: 0x3d}}}, "/gopath/src/probe/main.go", 20),
								},
								Elided: true,
							},
							ID:        6,
							CreatorID: 1,
							First:     true,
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
					eof:    true,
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
					eof: true,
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
					eof:    true,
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
					eof: true,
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
					eof: true,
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
					eof: true,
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
					eof:    true,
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
					eof:    true,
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
					eof:    true,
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
					eof:    true,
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

				// Captured from go1.27.5: a goroutine that has not started yet.
				{
					name: "NoOffset",
					in: []string{
						"panic: boom",
						"",
						"goroutine 7 [runnable]:",
						"main.main.func1()",
						"\t/gopath/src/probe/main.go:29",
						"created by main.main in goroutine 1",
						"\t/gopath/src/probe/main.go:29 +0x43b",
						"",
					},
					prefix: "panic: boom\n\n",
					eof:    true,
					want: []*Goroutine{
						{
							State: "runnable",
							CreatedBy: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 29)},
							},
							Stack: Stack{
								Calls: []Call{newCall("main.main.func1", Args{}, "/gopath/src/probe/main.go", 29)},
							},
							ID:        7,
							CreatorID: 1,
							First:     true,
						},
					},
				},

				// For coverage of scanLines.
				{
					name: "Created",
					in: []string{
						"panic: reflect.Set: value of type",
						"",
						"goroutine 6 [running]:",
						"github.com/maruel/panicparse/stack.New.func2()",
						"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:110 +0x1d",
						"created by github.com/maruel/panicparse/stack.New in goroutine 1",
						"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:131 +0x381",
						"exit status 2",
					},
					prefix: "panic: reflect.Set: value of type\n\n",
					suffix: "exit status 2",
					eof:    true,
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
										"github.com/maruel/panicparse/stack.New.func2",
										Args{},
										"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
										110),
								},
							},
							ID:        6,
							CreatorID: 1,
							First:     true,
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
					eof:    true,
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
					eof:    true,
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
					eof: true,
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

				// Captured from go1.27.5 on linux/amd64 with GOTRACEBACK=crash and
				// SIGQUIT, frames and registers removed: the next thread runs C code.
				{
					name: "RegistersCgoThread",
					in: []string{
						"goroutine 0 gp=0x1f4eeae8f0e0 m=3 mp=0x1f4eeaf29008 [idle]:",
						"runtime.schedule()",
						"\t/goroot/src/runtime/proc.go:4179 +0xb1 fp=0x7643a8c9dde8 sp=0x7643a8c9dda8 pc=0x450ad1",
						"runtime.mcall()",
						"\t/goroot/src/runtime/asm_amd64.s:463 +0x53 fp=0x7643a8c9de60 sp=0x7643a8c9de48 pc=0x47e933",
						"rax    0xca",
						"gs     0x0",
						"",
						"-----",
						"",
						"SIGQUIT: quit",
						"PC=0x7643f01f95ae m=4 sigcode=0",
						"signal arrived during cgo execution",
						"",
						"goroutine 20 gp=0x1f4eeaf84b40 m=4 mp=0x1f4eeaf29808 [syscall]:",
						"main._Cfunc_nap()",
						"\t_cgo_gotypes.go:46 +0x3a fp=0x1f4eeaf217d0 sp=0x1f4eeaf217a8 pc=0x49bfda",
						"created by main.main in goroutine 1",
						"\t/gopath/src/probe/main.go:17 +0x25",
						"rax    0xfffffffffffffffc",
						"",
					},
					suffix: "rax    0xfffffffffffffffc\n",
					eof:    true,
					want: []*Goroutine{
						{
							State: "idle",
							Stack: Stack{
								Calls: []Call{
									newCall("runtime.schedule", Args{}, "/goroot/src/runtime/proc.go", 4179),
									newCall("runtime.mcall", Args{}, "/goroot/src/runtime/asm_amd64.s", 463),
								},
							},
							First: true,
						},
						{
							State: "syscall",
							CreatedBy: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 17)},
							},
							Stack: Stack{
								Calls: []Call{newCall("main._Cfunc_nap", Args{}, "_cgo_gotypes.go", 46)},
							},
							ID:        20,
							CreatorID: 1,
						},
					},
				},

				// The lines between two threads of a crash dump, as in the recording
				// linux_amd64_crash/sigquit, with the register forms of dumpregs() in
				// src/runtime/signal_ppc64x.go, two registers per line, and
				// src/runtime/signal_arm64.go.
				{
					name: "RegistersOtherArchitectures",
					in: []string{
						"goroutine 0 gp=0x27d3b22165a0 m=1 mp=0x27d3b22ae008 [idle]:",
						"runtime.mstart()",
						"\t/goroot/src/runtime/asm_amd64.s:393 +0xa fp=0x27d3b2240000 sp=0x27d3b223fff8 pc=0x47ce6a",
						"r0   0x0\tr1   0xc00004fe78",
						"trap 0x0",
						"",
						"-----",
						"",
						"SIGQUIT: quit",
						"PC=0x480421 m=2 sigcode=0",
						"",
						"goroutine 0 gp=0x27d3b2216b40 m=2 mp=0x27d3b22ae808 [idle]:",
						"runtime.mcall()",
						"\t/goroot/src/runtime/asm_amd64.s:463 +0x53 fp=0x27d3b22c9fd8 sp=0x27d3b22c9fc0 pc=0x47cef3",
						"r29     0xc000057f58",
						"lr      0x0",
						"fault   0x0",
						"",
					},
					suffix: "r29     0xc000057f58\nlr      0x0\nfault   0x0\n",
					eof:    true,
					want: []*Goroutine{
						{
							State: "idle",
							Stack: Stack{
								Calls: []Call{newCall("runtime.mstart", Args{}, "/goroot/src/runtime/asm_amd64.s", 393)},
							},
							First: true,
						},
						{
							State: "idle",
							Stack: Stack{
								Calls: []Call{newCall("runtime.mcall", Args{}, "/goroot/src/runtime/asm_amd64.s", 463)},
							},
						},
					},
				},

				// A goroutine header releases the lines held before it, also when no
				// Go function follows.
				{
					name: "RegistersBeforeNonGo",
					in: []string{
						"goroutine 0 gp=0x27d3b22165a0 m=1 mp=0x27d3b22ae008 [idle]:",
						"runtime.mstart()",
						"\t/goroot/src/runtime/asm_amd64.s:393 +0xa fp=0x27d3b2240000 sp=0x27d3b223fff8 pc=0x47ce6a",
						"rax    0x0",
						"",
						"-----",
						"",
						"SIGQUIT: quit",
						"PC=0x485981 m=2 sigcode=0",
						"signal arrived during cgo execution",
						"",
						"goroutine 0 gp=0x27d3b2216b40 m=2 mp=0x27d3b22ae808 [idle]:",
						"non-Go function at pc=0x485981",
						"rax    0xca",
						"",
					},
					suffix: "rax    0xca\n",
					eof:    true,
					want: []*Goroutine{
						{
							State: "idle",
							Stack: Stack{
								Calls: []Call{newCall("runtime.mstart", Args{}, "/goroot/src/runtime/asm_amd64.s", 393)},
							},
							First: true,
						},
						{
							State: "idle",
							Stack: Stack{Calls: []Call{{PC: 0x485981}}},
						},
					},
				},

				// Captured from go1.27.5, frames removed: a program prints its stack
				// twice with a blank line after each. Both prints are kept.
				{
					name: "RepeatedGoroutine",
					in: []string{
						"goroutine 1 [running, locked to thread]:",
						"main.main()",
						"\t/gopath/src/probe/main.go:6 +0xf",
						"",
						"goroutine 1 [running]:",
						"main.main()",
						"\t/gopath/src/probe/main.go:7 +0x14",
						"",
					},
					eof: true,
					want: []*Goroutine{
						{
							State:  "running",
							Locked: true,
							Stack: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 6)},
							},
							ID:    1,
							First: true,
						},
						{
							State: "running",
							Stack: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 7)},
							},
							ID: 1,
						},
					},
				},

				// Captured from go1.27.5 on linux/amd64 with GOTRACEBACK=crash and
				// SIGQUIT, frames, registers and threads removed, then indented as
				// another tool prints it: a line that the tool did not print ends the
				// snapshot. The thread of goroutine 4 prints it after the frames of
				// its system stack.
				{
					name: "IndentedCrashDump",
					in: []string{
						"  SIGQUIT: quit",
						"  PC=0x439627 m=0 sigcode=0",
						"  ",
						"  goroutine 36 gp=0x31ddd9510780 m=0 mp=0x53f760 [running]:",
						"  main.main.gowrap1()",
						"  \t/gopath/src/probe/main.go:21 +0x3d fp=0x31ddd945cfe0 sp=0x31ddd945cfa8 pc=0x48341d",
						"  created by main.main in goroutine 1",
						"  \t/gopath/src/probe/main.go:21 +0x55",
						"  ",
						"  goroutine 4 gp=0x31ddd934cf00 m=4 mp=0x31ddd93e5008 [running]:",
						"  \tgoroutine running on other thread; stack unavailable",
						"  created by runtime.gcenable in goroutine 1",
						"  \t/goroot/src/runtime/mgc.go:215 +0xa5",
						"  ",
						"  rax    0x5477c8",
						"  gs     0x0",
						"  ",
						"  -----",
						"  ",
						"  SIGQUIT: quit",
						"  PC=0x47dd81 m=4 sigcode=0",
						"  ",
						"  goroutine 0 gp=0x31ddd934d2c0 m=4 mp=0x31ddd93e5008 [idle]:",
						"  runtime.systemstack(0x0)",
						"  \t/goroot/src/runtime/asm_amd64.s:531 +0x4a fp=0x31ddd941bfd8 sp=0x31ddd941bfc8 pc=0x47a8ca",
						"  goroutine 4 gp=0x31ddd934cf00 m=4 mp=0x31ddd93e5008 [running]:",
						"  runtime.gcenable.gowrap2()",
						"  \t/goroot/src/runtime/mgc.go:215 +0x17 fp=0x31ddd9495fe0 sp=0x31ddd9495fc8 pc=0x470797",
						"  created by runtime.gcenable in goroutine 1",
						"  \t/goroot/src/runtime/mgc.go:215 +0xa5",
						"  rax    0xca",
						"  gs     0x0",
						"timeout: the monitored command dumped core",
						"",
					},
					prefix: "  SIGQUIT: quit\n  PC=0x439627 m=0 sigcode=0\n  \n",
					suffix: "  rax    0xca\n  gs     0x0\ntimeout: the monitored command dumped core\n",
					want: []*Goroutine{
						{
							State: "running",
							CreatedBy: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 21)},
							},
							Stack: Stack{
								Calls: []Call{newCall("main.main.gowrap1", Args{}, "/gopath/src/probe/main.go", 21)},
							},
							ID:        36,
							CreatorID: 1,
							First:     true,
						},
						{
							State: "idle",
							Stack: Stack{
								Calls: []Call{newCall("runtime.systemstack", Args{Values: []Arg{{}}}, "/goroot/src/runtime/asm_amd64.s", 531)},
							},
						},
						{
							State: "running",
							CreatedBy: Stack{
								Calls: []Call{newCall("runtime.gcenable", Args{}, "/goroot/src/runtime/mgc.go", 215)},
							},
							Stack: Stack{
								Calls: []Call{newCall("runtime.gcenable.gowrap2", Args{}, "/goroot/src/runtime/mgc.go", 215)},
							},
							ID:        4,
							CreatorID: 1,
						},
					},
				},

				// The snapshot ends before a register dump that no goroutine follows.
				{
					name: "RegistersNotFollowed",
					in: []string{
						"goroutine 1 [running]:",
						"main.main()",
						"\t/gopath/src/probe/main.go:32 +0x168",
						"",
						"rax    0x0",
						"",
						"-----",
						"",
						"SIGQUIT: quit",
						"exit status 2",
						"",
					},
					suffix: "rax    0x0\n\n-----\n\nSIGQUIT: quit\nexit status 2\n",
					want: []*Goroutine{
						{
							State: "running",
							Stack: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 32)},
							},
							ID:    1,
							First: true,
						},
					},
				},

				// Only a register dump starts the lines between threads.
				{
					name: "SeparatorWithoutRegisters",
					in: []string{
						"goroutine 1 [running]:",
						"main.main()",
						"\t/gopath/src/probe/main.go:32 +0x168",
						"",
						"-----",
						"",
						"goroutine 0 [idle]:",
						"runtime.mstart()",
						"\t/goroot/src/runtime/asm_amd64.s:393 +0xa",
						"",
					},
					suffix: "-----\n\ngoroutine 0 [idle]:\nruntime.mstart()\n\t/goroot/src/runtime/asm_amd64.s:393 +0xa\n",
					want: []*Goroutine{
						{
							State: "running",
							Stack: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 32)},
							},
							ID:    1,
							First: true,
						},
					},
				},

				// A race report does not start after a register dump.
				{
					name: "RegistersThenRace",
					in: []string{
						"goroutine 1 [running]:",
						"main.main()",
						"\t/gopath/src/probe/main.go:32 +0x168",
						"rax    0x0",
						string(raceHeaderFooter),
						"",
					},
					suffix: "rax    0x0\n" + string(raceHeaderFooter) + "\n",
					want: []*Goroutine{
						{
							State: "running",
							Stack: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 32)},
							},
							ID:    1,
							First: true,
						},
					},
				},

				// Captured from go1.27.5 on linux/amd64 with GOTRACEBACK=crash and
				// SIGQUIT, frames and registers removed: a thread interrupted on its
				// system stack prints the goroutine that it runs right after the
				// frames of that stack.
				{
					name: "RegistersSystemStack",
					in: []string{
						"goroutine 0 gp=0x31ddd934d2c0 m=4 mp=0x31ddd93e5008 [idle]:",
						"runtime.systemstack(0x0)",
						"\t/goroot/src/runtime/asm_amd64.s:531 +0x4a fp=0x31ddd941bfd8 sp=0x31ddd941bfc8 pc=0x47a8ca",
						"goroutine 4 gp=0x31ddd934cf00 m=4 mp=0x31ddd93e5008 [running]:",
						"runtime.systemstack_switch()",
						"\t/goroot/src/runtime/asm_amd64.s:481 +0x8 fp=0x31ddd9495ee0 sp=0x31ddd9495ed0 pc=0x47a868",
						"runtime.gcenable.gowrap2()",
						"\t/goroot/src/runtime/mgc.go:215 +0x17 fp=0x31ddd9495fe0 sp=0x31ddd9495fc8 pc=0x470797",
						"created by runtime.gcenable in goroutine 1",
						"\t/goroot/src/runtime/mgc.go:215 +0xa5",
						"rax    0xca",
						"",
					},
					suffix: "rax    0xca\n",
					eof:    true,
					want: []*Goroutine{
						{
							State: "idle",
							Stack: Stack{
								Calls: []Call{newCall("runtime.systemstack", Args{Values: []Arg{{}}}, "/goroot/src/runtime/asm_amd64.s", 531)},
							},
							First: true,
						},
						{
							State: "running",
							CreatedBy: Stack{
								Calls: []Call{newCall("runtime.gcenable", Args{}, "/goroot/src/runtime/mgc.go", 215)},
							},
							Stack: Stack{
								Calls: []Call{
									newCall("runtime.systemstack_switch", Args{}, "/goroot/src/runtime/asm_amd64.s", 481),
									newCall("runtime.gcenable.gowrap2", Args{}, "/goroot/src/runtime/mgc.go", 215),
								},
							},
							ID:        4,
							CreatorID: 1,
						},
					},
				},

				// Captured from go1.27.5 and go1.24.0 on linux/amd64: debug.PrintStack
				// called twice ends each stack without a blank line; only goroutine 0
				// of a thread on its system stack continues with a header.
				{
					name: "PrintStackTwice",
					in: []string{
						"goroutine 1 [running]:",
						"runtime/debug.Stack()",
						"\t/goroot/src/runtime/debug/stack.go:26 +0x5e",
						"runtime/debug.PrintStack()",
						"\t/goroot/src/runtime/debug/stack.go:18 +0x13",
						"main.a(...)",
						"\t/gopath/src/probe/main.go:12",
						"main.main()",
						"\t/gopath/src/probe/main.go:36 +0x254",
						"goroutine 1 [running]:",
						"runtime/debug.Stack()",
						"\t/goroot/src/runtime/debug/stack.go:26 +0x5e",
						"",
					},
					suffix: "goroutine 1 [running]:\nruntime/debug.Stack()\n\t/goroot/src/runtime/debug/stack.go:26 +0x5e\n",
					want: []*Goroutine{
						{
							State: "running",
							Stack: Stack{
								Calls: []Call{
									newCall("runtime/debug.Stack", Args{}, "/goroot/src/runtime/debug/stack.go", 26),
									newCall("runtime/debug.PrintStack", Args{}, "/goroot/src/runtime/debug/stack.go", 18),
									newCall("main.a", Args{Elided: true}, "/gopath/src/probe/main.go", 12),
									newCall("main.main", Args{}, "/gopath/src/probe/main.go", 36),
								},
							},
							ID:    1,
							First: true,
						},
					},
				},

				// Captured from two runs of a go1.27.5 linux/amd64 program with
				// GOTRACEBACK=all and SIGQUIT, frames and registers removed: the
				// runtime relays no signal, so the next dump starts without "-----"
				// and the registers end the first one.
				{
					name: "RegistersTwoDumps",
					in: []string{
						"goroutine 11 gp=0x3e56065821e0 m=nil [chan receive]:",
						"main.main.gowrap2()",
						"\t/gopath/src/probe/main.go:28 +0x34 fp=0x3e56064b6fe0 sp=0x3e56064b6fb8 pc=0x49a8b4",
						"",
						"rax    0xca",
						"gs     0x0",
						"SIGQUIT: quit",
						"PC=0x480421 m=0 sigcode=0",
						"",
						"goroutine 0 gp=0x574560 m=0 mp=0x575320 [idle]:",
						"runtime.mPark(...)",
						"\t/goroot/src/runtime/proc.go:1985",
						"",
					},
					suffix: "rax    0xca\ngs     0x0\nSIGQUIT: quit\nPC=0x480421 m=0 sigcode=0\n\n" +
						"goroutine 0 gp=0x574560 m=0 mp=0x575320 [idle]:\nruntime.mPark(...)\n\t/goroot/src/runtime/proc.go:1985\n",
					want: []*Goroutine{
						{
							State: "chan receive",
							Stack: Stack{
								Calls: []Call{newCall("main.main.gowrap2", Args{}, "/gopath/src/probe/main.go", 28)},
							},
							ID:    11,
							First: true,
						},
					},
				},

				// The relay lines continue the snapshot only in the order that the
				// runtime prints them.
				{
					name: "RegistersRelayOutOfOrder",
					in: []string{
						"goroutine 1 [running]:",
						"main.main()",
						"\t/gopath/src/probe/main.go:32 +0x168",
						"rax    0x0",
						"",
						"SIGQUIT: quit",
						"-----",
						"",
						"PC=0x480423 m=1 sigcode=0",
						"",
						"goroutine 0 [idle]:",
						"",
					},
					suffix: "rax    0x0\n\nSIGQUIT: quit\n-----\n\nPC=0x480423 m=1 sigcode=0\n\ngoroutine 0 [idle]:\n",
					want: []*Goroutine{
						{
							State: "running",
							Stack: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 32)},
							},
							ID:    1,
							First: true,
						},
					},
				},

				// The lines between two threads of a crash dump, shortened, with CRLF
				// line endings.
				{
					name: "RegistersWithCarriageReturn",
					in: []string{strings.Join([]string{
						"goroutine 1 gp=0x27d3b22161e0 m=nil [chan receive]:",
						"main.main()",
						"\t/gopath/src/probe/main.go:32 +0x168 fp=0x27d3b22d2eb8 sp=0x27d3b22d2e58 pc=0x49a868",
						"",
						"rax    0x0",
						"",
						"-----",
						"",
						"SIGQUIT: quit",
						"PC=0x480423 m=1 sigcode=0",
						"",
						"goroutine 0 gp=0x27d3b22165a0 m=1 mp=0x27d3b22ae008 [idle]:",
						"runtime.mstart()",
						"\t/goroot/src/runtime/asm_amd64.s:393 +0xa fp=0x27d3b2240000 sp=0x27d3b223fff8 pc=0x47ce6a",
						"rax    0xfffffffffffffffc",
						"",
					}, "\r\n")},
					suffix: "rax    0xfffffffffffffffc\r\n",
					eof:    true,
					want: []*Goroutine{
						{
							State: "chan receive",
							Stack: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 32)},
							},
							ID:    1,
							First: true,
						},
						{
							State: "idle",
							Stack: Stack{
								Calls: []Call{newCall("runtime.mstart", Args{}, "/goroot/src/runtime/asm_amd64.s", 393)},
							},
						},
					},
				},

				// A race report after goroutines ends their snapshot.
				{
					name: "GoroutinesThenRace",
					in: []string{
						"goroutine 1 [running]:",
						"main.main()",
						"\t/gopath/src/probe/main.go:32 +0x168",
						"",
						string(raceHeaderFooter),
						string(raceHeader),
						"Read at 0x00c0000e4030 by goroutine 7:",
						"",
					},
					suffix: string(raceHeaderFooter) + "\n" + string(raceHeader) + "\nRead at 0x00c0000e4030 by goroutine 7:\n",
					want: []*Goroutine{
						{
							State: "running",
							Stack: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 32)},
							},
							ID:    1,
							First: true,
						},
					},
				},

				// Lines end with CRLF, e.g. when copied from a Windows terminal.
				{
					name:   "WithCarriageReturn",
					in:     []string{strings.Join(reflectPanic, "\r\n")},
					prefix: "panic: reflect.Set: value of type string is not assignable to type int\r\n\r\n",
					eof:    true,
					want:   reflectWant,
				},

				// goconvey indents the stack it prints. The stack is captured from
				// go1.27.5 with go test -gcflags=-l.
				{
					name: "Indented",
					in: []string{
						"Failures:",
						"",
						"  * /gopath/src/foo/bar/bar_test.go",
						"  Line 13:",
						"  Expected: '(*errors.errorString){s:\"context canceled\"}'",
						"  Actual:   'nil'",
						"  (Should resemble)!",
						"  goroutine 6 [running]:",
						"  foo/bar.TestArchiveFail.func1.1()",
						"        /gopath/src/foo/bar/bar_test.go:13 +0x38",
						"  foo/bar.TestArchiveFail.func1()",
						"        /gopath/src/foo/bar/bar_test.go:14 +0xf",
						"  foo/bar.TestArchiveFail(0x216e6df42248?)",
						"        /gopath/src/foo/bar/bar_test.go:15 +0xf",
						"  testing.tRunner(0x216e6df42248, 0x6d6d70)",
						"        /goroot/src/testing/testing.go:2195 +0xea",
						"  created by testing.(*T).Run in goroutine 1",
						"        /goroot/src/testing/testing.go:2260 +0x4d4",
						"",
						"",
					},
					prefix: strings.Join([]string{
						"Failures:",
						"",
						"  * /gopath/src/foo/bar/bar_test.go",
						"  Line 13:",
						"  Expected: '(*errors.errorString){s:\"context canceled\"}'",
						"  Actual:   'nil'",
						"  (Should resemble)!",
						"",
					}, "\n"),
					eof: true,
					want: []*Goroutine{
						{
							State: "running",
							CreatedBy: Stack{
								Calls: []Call{
									newCall("testing.(*T).Run", Args{}, "/goroot/src/testing/testing.go", 2260),
								},
							},
							Stack: Stack{
								Calls: []Call{
									newCall("foo/bar.TestArchiveFail.func1.1", Args{}, "/gopath/src/foo/bar/bar_test.go", 13),
									newCall("foo/bar.TestArchiveFail.func1", Args{}, "/gopath/src/foo/bar/bar_test.go", 14),
									newCall(
										"foo/bar.TestArchiveFail",
										Args{Values: []Arg{stale(ptr64(0x216e6df42248, "#1"))}},
										"/gopath/src/foo/bar/bar_test.go",
										15),
									newCall(
										"testing.tRunner",
										Args{Values: []Arg{ptr64(0x216e6df42248, "#1"), {Value: 0x6d6d70, IsPtr: true}}},
										"/goroot/src/testing/testing.go",
										2195),
								},
							},
							ID:        6,
							CreatorID: 1,
							First:     true,
						},
					},
				},

				// Captured from go1.27.5 with go test: a test prints its stack
				// indented, then go test prints its own lines.
				{
					name: "IndentedCreatedThenText",
					in: []string{
						"  goroutine 6 [running]:",
						"  example.com/x.TestStack(0x2a837210248)",
						"  \t/gopath/src/x/x_test.go:17 +0x18",
						"  created by testing.(*T).Run in goroutine 1",
						"  \t/goroot/src/testing/testing.go:2260 +0x4d4",
						"--- FAIL: TestStack (0.00s)",
						"FAIL",
						"",
					},
					suffix: "--- FAIL: TestStack (0.00s)\nFAIL\n",
					want: []*Goroutine{
						{
							State: "running",
							CreatedBy: Stack{
								Calls: []Call{newCall("testing.(*T).Run", Args{}, "/goroot/src/testing/testing.go", 2260)},
							},
							Stack: Stack{
								Calls: []Call{
									newCall("example.com/x.TestStack", Args{Values: []Arg{ptr64(0x2a837210248, "")}}, "/gopath/src/x/x_test.go", 17),
								},
							},
							ID:        6,
							CreatorID: 1,
							First:     true,
						},
					},
				},

				// Captured from go1.27.5 with go run: a program prints its stack
				// indented, then go run prints its own line.
				{
					name: "IndentedFrameThenText",
					in: []string{
						"  goroutine 1 [running]:",
						"  main.main()",
						"  \t/gopath/src/probe/main.go:34 +0x185",
						"exit status 1",
						"",
					},
					suffix: "exit status 1\n",
					want:   mainAt(34),
				},
				// Then a blank line.
				{
					name: "IndentedBlankThenText",
					in: []string{
						"  goroutine 1 [running]:",
						"  main.main()",
						"  \t/gopath/src/probe/main.go:36 +0x105",
						"",
						"exit status 1",
						"",
					},
					suffix: "exit status 1\n",
					want:   mainAt(36),
				},
				// Then an indented line.
				{
					name: "IndentedTextThenText",
					in: []string{
						"  goroutine 1 [running]:",
						"  main.main()",
						"  \t/gopath/src/probe/main.go:31 +0x5b",
						"  want: 42",
						"exit status 1",
						"",
					},
					suffix: "  want: 42\nexit status 1\n",
					want:   mainAt(31),
				},
				// With GODEBUG=tracebackancestors=1, frames removed.
				{
					name: "IndentedAncestorElidedThenText",
					in: []string{
						"  goroutine 18 [running]:",
						"  main.deep.func1()",
						"  \t/gopath/src/probe/main.go:19 +0x13",
						"  created by main.deep in goroutine 1",
						"  \t/gopath/src/probe/main.go:18 +0x25",
						"  [originating from goroutine 1]:",
						"  main.deep(...)",
						"  \t/gopath/src/probe/main.go:26 +0x3f",
						"  ...additional frames elided...",
						"exit status 1",
						"",
					},
					suffix: "exit status 1\n",
					want: []*Goroutine{
						{
							State: "running",
							CreatedBy: Stack{
								Calls: []Call{newCall("main.deep", Args{}, "/gopath/src/probe/main.go", 18)},
							},
							Ancestors: []Ancestor{
								{
									Stack: Stack{
										Calls:  []Call{newCall("main.deep", Args{Elided: true}, "/gopath/src/probe/main.go", 26)},
										Elided: true,
									},
								},
							},
							Stack: Stack{
								Calls: []Call{newCall("main.deep.func1", Args{}, "/gopath/src/probe/main.go", 19)},
							},
							ID:        18,
							CreatorID: 1,
							First:     true,
						},
					},
				},

				// A dump at another indentation is another snapshot.
				{
					name:   "IndentedAfterDump",
					in:     append(slices.Clone(reflectPanic), "  goroutine 1 [running]:", "  main.main()", "  \t/gopath/src/probe/main.go:26 +0x325", ""),
					prefix: "panic: reflect.Set: value of type string is not assignable to type int\n\n",
					suffix: "  goroutine 1 [running]:\n  main.main()\n  \t/gopath/src/probe/main.go:26 +0x325\n",
					want:   reflectWant,
				},

				// Captured from go1.27.5 on linux/amd64: main.touch called through
				// two functions of machine code outside any Go module, as a JIT
				// compiler emits.
				{
					name: "RaceUnknownFrames",
					in: []string{
						string(raceHeaderFooter),
						string(raceHeader),
						"Read at 0x0000005d9018 by goroutine 9:",
						"  main.touch()",
						"      /gopath/src/probe/main.go:20 +0x24",
						"  ??()",
						"      -:0 +0x7871a0dfb00b",
						"  ??()",
						"      -:0 +0x7871a0dfa00b",
						"",
						"Previous write at 0x0000005d9018 by goroutine 7:",
						"  main.main.func1()",
						"      /gopath/src/probe/main.go:60 +0x3c",
						"",
						"Goroutine 9 (running) created at:",
						"  main.main()",
						"      /gopath/src/probe/main.go:77 +0x2b9",
						"",
						"Goroutine 7 (finished) created at:",
						"  main.main()",
						"      /gopath/src/probe/main.go:60 +0x27",
						string(raceHeaderFooter),
						"",
					},
					want: []*Goroutine{
						{
							State: "running",
							CreatedBy: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 77)},
							},
							Stack: Stack{
								Calls: []Call{
									newCall("main.touch", Args{}, "/gopath/src/probe/main.go", 20),
									{PC: 0x7871a0dfb00b},
									{PC: 0x7871a0dfa00b},
								},
							},
							ID:       9,
							First:    true,
							RaceAddr: 0x5d9018,
						},
						{
							State: "finished",
							CreatedBy: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 60)},
							},
							Stack: Stack{
								Calls: []Call{newCall("main.main.func1", Args{}, "/gopath/src/probe/main.go", 60)},
							},
							ID:        7,
							RaceWrite: true,
							RaceAddr:  0x5d9018,
						},
					},
				},

				// Captured from go1.27.5 on linux/amd64: main.touch called through
				// machine code outside any Go module, between Go frames.
				{
					name: "RaceUnknownFrameBetweenGoFrames",
					in: []string{
						string(raceHeaderFooter),
						string(raceHeader),
						"Read at 0x0000005d9018 by goroutine 9:",
						"  main.touch()",
						"      /gopath/src/probe/main.go:20 +0x24",
						"  ??()",
						"      -:0 +0x7f41eb82200b",
						"  main.main.func4()",
						"      /gopath/src/probe/main.go:85 +0x2e",
						"",
						"Previous write at 0x0000005d9018 by goroutine 7:",
						"  main.main.func1()",
						"      /gopath/src/probe/main.go:60 +0x3c",
						"",
						"Goroutine 9 (running) created at:",
						"  main.main()",
						"      /gopath/src/probe/main.go:84 +0x1be",
						"",
						"Goroutine 7 (finished) created at:",
						"  main.main()",
						"      /gopath/src/probe/main.go:60 +0x27",
						string(raceHeaderFooter),
						"",
					},
					want: []*Goroutine{
						{
							State: "running",
							CreatedBy: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 84)},
							},
							Stack: Stack{
								Calls: []Call{
									newCall("main.touch", Args{}, "/gopath/src/probe/main.go", 20),
									{PC: 0x7f41eb82200b},
									newCall("main.main.func4", Args{}, "/gopath/src/probe/main.go", 85),
								},
							},
							ID:       9,
							First:    true,
							RaceAddr: 0x5d9018,
						},
						{
							State: "finished",
							CreatedBy: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 60)},
							},
							Stack: Stack{
								Calls: []Call{newCall("main.main.func1", Args{}, "/gopath/src/probe/main.go", 60)},
							},
							ID:        7,
							RaceWrite: true,
							RaceAddr:  0x5d9018,
						},
					},
				},

				// Captured from go1.27.5 on linux/amd64: main.spawn, which starts
				// the racing goroutine, called through machine code outside any Go
				// module.
				{
					name: "RaceUnknownFrameCreatedAt",
					in: []string{
						string(raceHeaderFooter),
						string(raceHeader),
						"Read at 0x0000005d9018 by goroutine 9:",
						"  main.spawn.func1()",
						"      /gopath/src/probe/main.go:27 +0x30",
						"",
						"Previous write at 0x0000005d9018 by goroutine 7:",
						"  main.main.func1()",
						"      /gopath/src/probe/main.go:60 +0x3c",
						"",
						"Goroutine 9 (running) created at:",
						"  main.spawn()",
						"      /gopath/src/probe/main.go:25 +0x24",
						"  ??()",
						"      -:0 +0x76748892c00b",
						"",
						"Goroutine 7 (finished) created at:",
						"  main.main()",
						"      /gopath/src/probe/main.go:60 +0x27",
						string(raceHeaderFooter),
						"",
					},
					want: []*Goroutine{
						{
							State: "running",
							CreatedBy: Stack{
								Calls: []Call{
									newCall("main.spawn", Args{}, "/gopath/src/probe/main.go", 25),
									{PC: 0x76748892c00b},
								},
							},
							Stack: Stack{
								Calls: []Call{newCall("main.spawn.func1", Args{}, "/gopath/src/probe/main.go", 27)},
							},
							ID:       9,
							First:    true,
							RaceAddr: 0x5d9018,
						},
						{
							State: "finished",
							CreatedBy: Stack{
								Calls: []Call{newCall("main.main", Args{}, "/gopath/src/probe/main.go", 60)},
							},
							Stack: Stack{
								Calls: []Call{newCall("main.main.func1", Args{}, "/gopath/src/probe/main.go", 60)},
							},
							ID:        7,
							RaceWrite: true,
							RaceAddr:  0x5d9018,
						},
					},
				},

				// Captured from go1.27.5 on linux/amd64 with
				// GORACE=print_full_thread_history=1: the race runtime also prints the
				// creation of goroutines 10 and 7, which created goroutines 11 and 8.
				{
					name: "RaceFullThreadHistory",
					in: []string{
						string(raceHeaderFooter),
						string(raceHeader),
						"Read at 0x00000060e1d8 by goroutine 11:",
						"  main.read()",
						"      /gopath/src/probe/main.go:24 +0x28",
						"  main.nested.func2.1()",
						"      /gopath/src/probe/main.go:79 +0x24",
						"",
						"Previous write at 0x00000060e1d8 by goroutine 8:",
						"  main.write()",
						"      /gopath/src/probe/main.go:21 +0x3a",
						"  main.nested.func1.gowrap1()",
						"      /gopath/src/probe/main.go:75 +0x2e",
						"",
						"Goroutine 11 (running) created at:",
						"  main.nested.func2()",
						"      /gopath/src/probe/main.go:79 +0x24",
						"",
						"Goroutine 8 (finished) created at:",
						"  main.nested.func1()",
						"      /gopath/src/probe/main.go:75 +0x77",
						"",
						"Goroutine 10 (finished) created at:",
						"  main.nested()",
						"      /gopath/src/probe/main.go:78 +0x3a",
						"  main.main()",
						"      /gopath/src/probe/main.go:152 +0x1ea",
						"",
						"Goroutine 7 (finished) created at:",
						"  main.nested()",
						"      /gopath/src/probe/main.go:74 +0x24",
						"  main.main()",
						"      /gopath/src/probe/main.go:152 +0x1ea",
						string(raceHeaderFooter),
						"",
					},
					want: []*Goroutine{
						{
							State: "running",
							CreatedBy: Stack{
								Calls: []Call{newCall("main.nested.func2", Args{}, "/gopath/src/probe/main.go", 79)},
							},
							Stack: Stack{
								Calls: []Call{
									newCall("main.read", Args{}, "/gopath/src/probe/main.go", 24),
									newCall("main.nested.func2.1", Args{}, "/gopath/src/probe/main.go", 79),
								},
							},
							ID:       11,
							First:    true,
							RaceAddr: 0x60e1d8,
						},
						{
							State: "finished",
							CreatedBy: Stack{
								Calls: []Call{newCall("main.nested.func1", Args{}, "/gopath/src/probe/main.go", 75)},
							},
							Stack: Stack{
								Calls: []Call{
									newCall("main.write", Args{}, "/gopath/src/probe/main.go", 21),
									newCall("main.nested.func1.gowrap1", Args{}, "/gopath/src/probe/main.go", 75),
								},
							},
							ID:        8,
							RaceWrite: true,
							RaceAddr:  0x60e1d8,
						},
						{
							State: "finished",
							CreatedBy: Stack{
								Calls: []Call{
									newCall("main.nested", Args{}, "/gopath/src/probe/main.go", 78),
									newCall("main.main", Args{}, "/gopath/src/probe/main.go", 152),
								},
							},
							ID: 10,
						},
						{
							State: "finished",
							CreatedBy: Stack{
								Calls: []Call{
									newCall("main.nested", Args{}, "/gopath/src/probe/main.go", 74),
									newCall("main.main", Args{}, "/gopath/src/probe/main.go", 152),
								},
							},
							ID: 7,
						},
					},
				},

				// The race runtime prints "[failed to restore the stack]" in place
				// of an empty stack; see PrintStack() in tsan_report.cpp. No run
				// printed it: the runtime drops a report whose previous access it
				// cannot restore. In this report captured from go1.24.0 on
				// linux/amd64, it replaces the stacks of goroutine 7.
				{
					name: "RaceNoStack",
					in: []string{
						string(raceHeaderFooter),
						string(raceHeader),
						"Read at 0x000000607690 by goroutine 9:",
						"  main.read()",
						"      /gopath/src/probe/main.go:24 +0x28",
						"  main.race.func2()",
						"      /gopath/src/probe/main.go:37 +0x2e",
						"",
						"Previous write at 0x000000607690 by goroutine 7:",
						"  [failed to restore the stack]",
						"",
						"Goroutine 9 (running) created at:",
						"  main.race()",
						"      /gopath/src/probe/main.go:36 +0x176",
						"  main.main()",
						"      /gopath/src/probe/main.go:98 +0x90",
						"",
						"Goroutine 7 (finished) created at:",
						"  [failed to restore the stack]",
						string(raceHeaderFooter),
						"",
					},
					want: []*Goroutine{
						{
							State: "running",
							CreatedBy: Stack{
								Calls: []Call{
									newCall("main.race", Args{}, "/gopath/src/probe/main.go", 36),
									newCall("main.main", Args{}, "/gopath/src/probe/main.go", 98),
								},
							},
							Stack: Stack{
								Calls: []Call{
									newCall("main.read", Args{}, "/gopath/src/probe/main.go", 24),
									newCall("main.race.func2", Args{}, "/gopath/src/probe/main.go", 37),
								},
							},
							ID:       9,
							First:    true,
							RaceAddr: 0x607690,
						},
						{
							State:     "finished",
							ID:        7,
							RaceWrite: true,
							RaceAddr:  0x607690,
						},
					},
				},

				{
					name: "RaceHdr1Err",
					in: []string{
						string(raceHeaderFooter),
					},
					prefix: string(raceHeaderFooter),
					eof:    true,
				},

				{
					name: "RaceHdr2Err",
					in: []string{
						string(raceHeaderFooter),
						"",
					},
					// TODO(maruel): This is incorrect.
					prefix: "",
					eof:    true,
				},

				{
					name: "RaceHdr3Err",
					in: []string{
						string(raceHeaderFooter),
						string(raceHeader),
					},
					// TODO(maruel): This is incorrect.
					prefix: "",
					eof:    true,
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
					eof:    true,
				},
			}
			for _, line := range data {
				t.Run(line.name, func(t *testing.T) {
					t.Parallel()
					prefix := bytes.Buffer{}
					r := bytes.NewBufferString(strings.Join(line.in, "\n"))
					s, suffix, err := ScanSnapshot(r, &prefix, defaultOpts())
					var wantErr error
					if line.eof {
						wantErr = io.EOF
					}
					compareErr(t, wantErr, err)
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
		})
		t.Run("error", func(t *testing.T) {
			t.Parallel()
			data := []struct {
				name   string
				in     []string
				prefix string
				suffix string
				err    error
				// want holds the goroutines parsed before the error.
				want []*Goroutine
			}{
				{
					name: "LineErr",
					in: []string{
						"panic: reflect.Set: value of type",
						"",
						"goroutine 1 [running]:",
						"github.com/maruel/panicparse/stack/stack.recurseType()",
						"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:12345678901234567890 +0x1d",
						"",
					},
					prefix: "panic: reflect.Set: value of type\n\n",
					suffix: "\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:12345678901234567890 +0x1d\n",
					err:    errors.New("failed to parse int on line: \"/gopath/src/github.com/maruel/panicparse/stack/stack.go:12345678901234567890 +0x1d\""),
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
						"goroutine 6 [running]:",
						"github.com/maruel/panicparse/stack/stack.recurseType()",
						"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:1 +0x1d",
						"created by testing.(*T).Run in goroutine 1",
						"\t/goroot/src/testing/testing.go:123456789012345678901 +0xa8b",
						"",
					},
					prefix: "panic: reflect.Set: value of type\n\n",
					suffix: "\t/goroot/src/testing/testing.go:123456789012345678901 +0xa8b\n",
					err:    errors.New("failed to parse int on line: \"/goroot/src/testing/testing.go:123456789012345678901 +0xa8b\""),
					want: []*Goroutine{
						{
							State:     "running",
							CreatedBy: Stack{Calls: []Call{newCall("testing.(*T).Run", Args{}, "", 0)}},
							Stack: Stack{
								Calls: []Call{
									newCall(
										"github.com/maruel/panicparse/stack/stack.recurseType",
										Args{},
										"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
										1),
								},
							},
							ID:        6,
							CreatorID: 1,
							First:     true,
						},
					},
				},

				{
					name: "ValueErr",
					in: []string{
						"panic: reflect.Set: value of type",
						"",
						"goroutine 1 [running]:",
						"github.com/maruel/panicparse/stack/stack.recurseType(0x123456789012345678901)",
						"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:9 +0x1d",
						"",
					},
					prefix: "panic: reflect.Set: value of type\n\n",
					suffix: "github.com/maruel/panicparse/stack/stack.recurseType(0x123456789012345678901)\n" +
						"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:9 +0x1d\n",
					err: errors.New("failed to parse int on line: \"github.com/maruel/panicparse/stack/stack.recurseType(0x123456789012345678901)\""),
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
					name: "MaxNestingDepthExceededErr",
					in: []string{
						"panic: reflect.Set: value of type",
						"",
						"goroutine 1 [running]:",
						"github.com/maruel/panicparse/stack/stack.recurseType({{{{{{...}}}}}})",
						"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:9 +0x1d",
						"",
					},
					prefix: "panic: reflect.Set: value of type\n\n",
					suffix: "github.com/maruel/panicparse/stack/stack.recurseType({{{{{{...}}}}}})\n" +
						"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:9 +0x1d\n",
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
						"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:9 +0x1d",
						"",
					},
					prefix: "panic: reflect.Set: value of type\n\n",
					suffix: "github.com/maruel/panicparse/stack/stack.recurseType({{{{{...}}}})\n" +
						"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:9 +0x1d\n",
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
						"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:9 +0x1d",
						"",
					},
					prefix: "panic: reflect.Set: value of type\n\n",
					suffix: "github.com/maruel/panicparse/stack/stack.recurseType({{{{...}}}}})\n" +
						"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:9 +0x1d\n",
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
						" \t/gopath/src/github.com/maruel/panicparse/stack/stack.go:1 +0x1d",
						"",
					},
					suffix: " \t/gopath/src/github.com/maruel/panicparse/stack/stack.go:1 +0x1d\n",
					err:    errors.New(`inconsistent indentation: " \t/gopath/src/github.com/maruel/panicparse/stack/stack.go:1 +0x1d", expected "  "`),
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

				// Captured from go1.27.5 with go test, then cut after the "created
				// by" line: the last goroutine misses its file line.
				{
					name: "IndentedCreatedErr",
					in: []string{
						"  goroutine 6 [running]:",
						"  example.com/x.TestStack(0x2a837210248)",
						"  \t/gopath/src/x/x_test.go:17 +0x18",
						"  created by testing.(*T).Run in goroutine 1",
						"--- FAIL: TestStack (0.00s)",
						"",
					},
					suffix: "--- FAIL: TestStack (0.00s)\n",
					err:    errors.New(`inconsistent indentation: "--- FAIL: TestStack (0.00s)", expected "  "`),
					want: []*Goroutine{
						{
							State: "running",
							CreatedBy: Stack{
								Calls: []Call{newCall("testing.(*T).Run", Args{}, "", 0)},
							},
							Stack: Stack{
								Calls: []Call{
									newCall("example.com/x.TestStack", Args{Values: []Arg{ptr64(0x2a837210248, "")}}, "/gopath/src/x/x_test.go", 17),
								},
							},
							ID:        6,
							CreatorID: 1,
							First:     true,
						},
					},
				},

				{
					name: "OrderErr",
					in: []string{
						"goroutine 18 [runnable]:",
						"\t/gopath/src/probe/main.go:12",
						"main.notStarted()",
						"\t/gopath/src/probe/main.go:12",
						"",
					},
					suffix: "\t/gopath/src/probe/main.go:12\n" +
						"main.notStarted()\n" +
						"\t/gopath/src/probe/main.go:12\n",
					err: errors.New("expected a function after a goroutine header, got: \"/gopath/src/probe/main.go:12\""),
					want: []*Goroutine{
						{
							State: "runnable",
							ID:    18,
							First: true,
						},
					},
				},

				{
					name: "CgoNameCreatedBy",
					in: []string{
						"goroutine 6 [running]:",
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
							ID:    6,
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
						"github.com/maruel/panicparse/stack.New.func2()",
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
									newCall("github.com/maruel/panicparse/stack.New.func2", Args{}, "", 0),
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
						"goroutine 6 [running]:",
						"github.com/maruel/panicparse/stack.New.func2()",
						"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:110 +0x1d",
						"created by github.com/maruel/panicparse/stack.New in goroutine 1",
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
										"github.com/maruel/panicparse/stack.New.func2",
										Args{},
										"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
										110),
								},
							},
							ID:        6,
							CreatorID: 1,
							First:     true,
						},
					},
				},

				{
					name: "CreatedIDErr",
					in: []string{
						"panic: reflect.Set: value of type",
						"",
						"goroutine 6 [running]:",
						"github.com/maruel/panicparse/stack.New.func2()",
						"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:110 +0x1d",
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
										"github.com/maruel/panicparse/stack.New.func2",
										Args{},
										"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
										110),
								},
							},
							ID:    6,
							First: true,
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

				// The race runtime prints the current access first; see PrintMop()
				// in tsan_report.cpp. The lines are from a report captured from
				// go1.27.5 on linux/amd64.
				{
					name: "RacePreviousFirstErr",
					in: []string{
						string(raceHeaderFooter),
						string(raceHeader),
						"Previous write at 0x00000060e1d8 by goroutine 7:",
						"  main.write()",
						"      /gopath/src/probe/main.go:21 +0x3a",
						"",
					},
					suffix: "Previous write at 0x00000060e1d8 by goroutine 7:\n  main.write()\n      /gopath/src/probe/main.go:21 +0x3a\n",
					err:    errors.New("expected race condition, got: \"Previous write at 0x00000060e1d8 by goroutine 7:\""),
				},

				// A report has one current access.
				{
					name: "RaceSecondCurrentErr",
					in: []string{
						string(raceHeaderFooter),
						string(raceHeader),
						"Read at 0x00000060e1d8 by main goroutine:",
						"  main.read()",
						"      /gopath/src/probe/main.go:24 +0x28",
						"",
						"Write at 0x00000060e1d8 by goroutine 7:",
						"",
					},
					suffix: "Write at 0x00000060e1d8 by goroutine 7:\n",
					err:    errors.New("expected an operator or goroutine, got: \"Write at 0x00000060e1d8 by goroutine 7:\""),
					want: []*Goroutine{
						{
							Stack: Stack{
								Calls: []Call{newCall("main.read", Args{}, "/gopath/src/probe/main.go", 24)},
							},
							ID:       1,
							First:    true,
							RaceAddr: 0x60e1d8,
						},
					},
				},

				// The race detector prints "-:0" only after function "??".
				{
					name: "RaceUnknownFileGoFuncErr",
					in: []string{
						string(raceHeaderFooter),
						string(raceHeader),
						"Read at 0x0000005d9018 by goroutine 9:",
						"  main.touch()",
						"      -:0 +0x7871a0dfb00b",
						"",
					},
					suffix: "      -:0 +0x7871a0dfb00b\n",
					err:    errors.New("expected a file after a race function, got: \"      -:0 +0x7871a0dfb00b\""),
					want: []*Goroutine{
						{
							Stack: Stack{
								Calls: []Call{newCall("main.touch", Args{}, "", 0)},
							},
							ID:       9,
							First:    true,
							RaceAddr: 0x5d9018,
						},
					},
				},

				{
					name: "RaceUnknownPCErr",
					in: []string{
						string(raceHeaderFooter),
						string(raceHeader),
						"Read at 0x0000005d9018 by goroutine 9:",
						"  main.touch()",
						"      /gopath/src/probe/main.go:20 +0x24",
						"  ??()",
						"      -:0 +0x10000000000000000",
						"",
					},
					suffix: "      -:0 +0x10000000000000000\n",
					err:    errors.New("failed to parse pc on line: \"-:0 +0x10000000000000000\""),
					want: []*Goroutine{
						{
							Stack: Stack{
								Calls: []Call{
									newCall("main.touch", Args{}, "/gopath/src/probe/main.go", 20),
									newCall("??", Args{}, "", 0),
								},
							},
							ID:       9,
							First:    true,
							RaceAddr: 0x5d9018,
						},
					},
				},
			}
			for _, line := range data {
				t.Run(line.name, func(t *testing.T) {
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
		})
	})
	t.Run("SyntheticTwoSnapshots", func(t *testing.T) {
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
							80,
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
		// This is a change detector on cmd/panic/main.go.
		want = []*Goroutine{
			{
				State: "running",
				Stack: Stack{
					Calls: []Call{
						newCallLocal(
							"main.panicint",
							Args{Values: []Arg{{Value: 42}}},
							pathJoin(ppDir, "main.go"),
							99,
						),
						newCallLocal(
							"main.init.func11",
							Args{},
							pathJoin(ppDir, "main.go"),
							1052,
						),
						newCallLocal(
							"main.main",
							Args{},
							pathJoin(ppDir, "main.go"),
							82,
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
	})
	// A path that names no file under the working directory of this test has
	// no local path. A name that the toolchain prints in place of a path is not
	// a link.
	t.Run("PathWithoutRoot", func(t *testing.T) {
		t.Parallel()
		data := []struct {
			name string
			in   string
			want []Call
			html string
		}{
			{
				// The compiler records "??" when -trimpath rewrites the source path
				// to "". go1.27.5 and go1.24.0 with
				// go build -gcflags="-N -l -trimpath=$PWD/main.go".
				"Unknown",
				"panic: 42\n\n" +
					"goroutine 1 [running]:\n" +
					"main.crash(0x2a)\n" +
					"\t??:4 +0x2c\n" +
					"main.main()\n" +
					"\t??:8 +0x18\n",
				[]Call{
					{
						Func:          newFunc("main.crash"),
						Args:          Args{Values: []Arg{{Value: 42}}},
						RemoteSrcPath: "??",
						Line:          4,
						SrcName:       "??",
						DirSrc:        "??",
						ImportPath:    "main",
					},
					{
						Func:          newFunc("main.main"),
						RemoteSrcPath: "??",
						Line:          8,
						SrcName:       "??",
						DirSrc:        "??",
						ImportPath:    "main",
					},
				},
				"\n<span class=\"tooltip\">SrcPath: ??<br>Func: main.crash\n<br>Location: LocationUnknown\n</span>\n??:4\n",
			},
			{
				// A method wrapper that the compiler generates. go1.27.5 and go1.24.0
				// calling a value method through an interface holding a nil pointer.
				"Autogenerated",
				"goroutine 1 [running]:\n" +
					"main.(*T).M(0x0?)\n" +
					"\t<autogenerated>:1 +0x45\n",
				[]Call{
					{
						Func:          newFunc("main.(*T).M"),
						Args:          Args{Values: []Arg{{IsInaccurate: true}}},
						RemoteSrcPath: "<autogenerated>",
						Line:          1,
						SrcName:       "<autogenerated>",
						DirSrc:        "<autogenerated>",
						ImportPath:    "main",
					},
				},
				"\n<span class=\"tooltip\">SrcPath: &lt;autogenerated&gt;<br>Func: main.(*T).M\n<br>Location: LocationUnknown\n</span>\n&lt;autogenerated&gt;:1\n",
			},
			{
				// A cgo wrapper; go build trims its object directory. go1.27.5 and
				// go1.24.0 with GOTRACEBACK=all after C abort().
				"Cgo",
				"goroutine 1 gp=0x166d3f241e0 m=0 mp=0x5364a0 [syscall]:\n" +
					"main._Cfunc_crashC()\n" +
					"\t_cgo_gotypes.go:46 +0x3a fp=0x166d3fcdea8 sp=0x166d3fcde80 pc=0x48131a\n",
				[]Call{
					{
						Func:          newFunc("main._Cfunc_crashC"),
						RemoteSrcPath: "_cgo_gotypes.go",
						Line:          46,
						SrcName:       "_cgo_gotypes.go",
						DirSrc:        "_cgo_gotypes.go",
						ImportPath:    "main",
					},
				},
				"\n<span class=\"tooltip\">SrcPath: _cgo_gotypes.go<br>Func: main._Cfunc_crashC\n<br>Location: LocationUnknown\n</span>\n_cgo_gotypes.go:46\n",
			},
			{
				// The main of a test binary; go test trims its object directory.
				// go1.27.5 and go1.24.0 with GOTRACEBACK=all, with and without
				// -trimpath.
				"TestMain",
				"goroutine 1 [chan receive]:\n" +
					"main.main()\n" +
					"\t_testmain.go:46 +0x9b\n",
				[]Call{
					{
						Func:          newFunc("main.main"),
						RemoteSrcPath: "_testmain.go",
						Line:          46,
						SrcName:       "_testmain.go",
						DirSrc:        "_testmain.go",
						ImportPath:    "main",
						Location:      Stdlib,
					},
				},
				"\n<span class=\"tooltip\">SrcPath: _testmain.go (generated by go test)<br>Func: main.main\n<br>Location: Stdlib\n</span>\n_testmain.go:46\n",
			},
			{
				// The main of a test binary; a -gcflags=-trimpath=... flag replaces
				// the rewrite that trims its object directory. go1.27.5 and go1.24.0
				// with GOTRACEBACK=all.
				"TestMainObjdir",
				"goroutine 1 [chan receive]:\n" +
					"main.main()\n" +
					"\t/tmp/go-build2177098277/b001/_testmain.go:46 +0x9b\n",
				[]Call{
					{
						Func:          newFunc("main.main"),
						RemoteSrcPath: "/tmp/go-build2177098277/b001/_testmain.go",
						Line:          46,
						SrcName:       "_testmain.go",
						DirSrc:        "b001/_testmain.go",
						ImportPath:    "main",
						Location:      Stdlib,
					},
				},
				"\n<span class=\"tooltip\">SrcPath: /tmp/go-build2177098277/b001/_testmain.go (generated by go test)<br>Func: main.main\n<br>Location: Stdlib\n</span>\n_testmain.go:46\n",
			},
			{
				// A //line x/_testmain.go:1 directive in package main with
				// -gcflags=-trimpath=$PWD. go1.27.5 and go1.24.0.
				"TestMainDir",
				"goroutine 1 [running]:\n" +
					"main.d(...)\n" +
					"\tx/_testmain.go:1\n",
				[]Call{
					{
						Func:          newFunc("main.d"),
						Args:          Args{Elided: true},
						RemoteSrcPath: "x/_testmain.go",
						Line:          1,
						SrcName:       "_testmain.go",
						DirSrc:        "x/_testmain.go",
						ImportPath:    "main",
					},
				},
				"\n<span class=\"tooltip\">SrcPath: x/_testmain.go<br>Func: main.d\n<br>Location: LocationUnknown\n</span>\n_testmain.go:1\n",
			},
			{
				// A //line _testmain.go:1 directive in a package other than main with
				// -gcflags=all=-trimpath=$PWD. go1.24.0; go1.27.5 keeps the directory
				// of the package.
				"TestMainPackage",
				"goroutine 1 [running]:\n" +
					"example.com/line/q.F(...)\n" +
					"\t_testmain.go:1\n",
				[]Call{
					{
						Func:          newFunc("example.com/line/q.F"),
						Args:          Args{Elided: true},
						RemoteSrcPath: "_testmain.go",
						Line:          1,
						SrcName:       "_testmain.go",
						DirSrc:        "_testmain.go",
						ImportPath:    "example.com/line/q",
					},
				},
				"\n<span class=\"tooltip\">SrcPath: _testmain.go<br>Func: example.com/line/q.F\n<br>Location: LocationUnknown\n</span>\n_testmain.go:1\n",
			},
			{
				// go1.27.5 and go1.24.0 with go build -gcflags=-trimpath=$PWD/unknown.
				"File",
				"goroutine 1 [running]:\n" +
					"main.crash(...)\n" +
					"\tmain.go:4\n",
				[]Call{
					{
						Func:          newFunc("main.crash"),
						Args:          Args{Elided: true},
						RemoteSrcPath: "main.go",
						Line:          4,
						SrcName:       "main.go",
						DirSrc:        "main.go",
						ImportPath:    "main",
					},
				},
				"\n<span class=\"tooltip\">SrcPath: main.go<br>Func: main.crash\n<br>Location: LocationUnknown\n</span>\nmain.go:4\n",
			},
			{
				// A //line x/c.go:1 directive with -gcflags=-trimpath=$PWD. go1.27.5
				// and go1.24.0.
				"Dir",
				"goroutine 1 [running]:\n" +
					"main.c(...)\n" +
					"\tx/c.go:1\n",
				[]Call{
					{
						Func:          newFunc("main.c"),
						Args:          Args{Elided: true},
						RemoteSrcPath: "x/c.go",
						Line:          1,
						SrcName:       "c.go",
						DirSrc:        "x/c.go",
						ImportPath:    "main",
					},
				},
				"\n<span class=\"tooltip\">SrcPath: x/c.go<br>Func: main.c\n<br>Location: LocationUnknown\n</span>\nc.go:1\n",
			},
			{
				// A package of a main module whose path starts with a standard library
				// name, which the local GOROOT does not hold. go1.27.5 and go1.24.0
				// with GOARCH=386 go build -trimpath.
				"ModuleStdName",
				"goroutine 1 [running]:\n" +
					"log/x/errors.Call(0x8152c00)\n" +
					"\tlog/x/errors/errors.go:7 +0x1a\n",
				[]Call{
					{
						Func:          newFunc("log/x/errors.Call"),
						Args:          Args{Values: []Arg{{Value: 0x8152c00, IsPtr: true}}},
						RemoteSrcPath: "log/x/errors/errors.go",
						Line:          7,
						SrcName:       "errors.go",
						DirSrc:        "errors/errors.go",
						ImportPath:    "log/x/errors",
					},
				},
				"\n<span class=\"tooltip\">SrcPath: log/x/errors/errors.go<br>Func: log/x/errors.Call\n<br>Location: LocationUnknown\n</span>\nerrors.go:7\n",
			},
		}
		for _, line := range data {
			t.Run(line.name, func(t *testing.T) {
				t.Parallel()
				s, suffix, err := ScanSnapshot(strings.NewReader(line.in), io.Discard, defaultOpts())
				compareErr(t, io.EOF, err)
				compareString(t, "", string(suffix))
				if s.guessPaths() {
					t.Error("expected no local path")
				}
				// No local path, so augment opens no file.
				compareErr(t, nil, s.augment())
				compareStacks(t, &Stack{Calls: line.want}, &s.Goroutines[0].Stack)
				buf := bytes.Buffer{}
				if err := s.ToHTML(&buf, ""); err != nil {
					t.Fatal(err)
				}
				_, got, _ := strings.Cut(buf.String(), "<td class=\"hastooltip\">")
				got, _, _ = strings.Cut(got, "</td>")
				compareString(t, line.html, got)
			})
		}
	})
	// A relative path resolves against the working directory, which is the
	// build directory here.
	t.Run("RelativePath", func(t *testing.T) {
		t.Parallel()
		// From a go1.27.5 capture: a main package calling
		// webstack.SnapshotHandler(nil, nil), built from the module root with
		// go build -gcflags=all=-trimpath=$PWD/stack. The line is moved from the
		// first statement to the middle of the function, so that an edit above
		// the function keeps the frame inside it.
		in := "panic: runtime error: invalid memory address or nil pointer dereference\n" +
			"[signal SIGSEGV: segmentation violation code=0x1 addr=0x8 pc=0x75622a]\n\n" +
			"goroutine 1 [running]:\n" +
			"github.com/maruel/panicparse/v2/stack/webstack.SnapshotHandler({0x0?, 0x0?}, 0x7386acea1e0?)\n" +
			"\twebstack/webstack.go:72 +0x2a\n"
		s, _, err := ScanSnapshot(strings.NewReader(in), io.Discard, defaultOpts())
		compareErr(t, io.EOF, err)
		if !s.guessPaths() {
			t.Error("expected a local path")
		}
		compareErr(t, nil, s.augment())
		c := &s.Goroutines[0].Stack.Calls[0]
		got := []string{c.LocalSrcPath, c.RelSrcPath, c.ImportPath, c.Location.String(), strings.Join(c.Args.Processed, ", ")}
		want := []string{"webstack/webstack.go", "webstack.go", "main", "GoMod", "ResponseWriter{0x0?, 0x0?}, *Request(0x7386acea1e0?)"}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("(-want +got):\n%s", diff)
		}
	})
	// A -trimpath build prints the path of a module, which the module cache
	// escapes when it holds upper case letters.
	t.Run("Trimpath", func(t *testing.T) {
		t.Parallel()
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		root = filepath.ToSlash(root)
		createTree(t, root, map[string]string{
			"gopath/pkg/mod/github.com/!acme/!upper@v1.2.3/upper.go": "package upper",
		})
		// From a go1.27.5 capture with go build -trimpath; go1.24.0 prints the same
		// path.
		in := "goroutine 18 [select (no cases)]:\n" +
			"github.com/Acme/Upper.Call(0x0?)\n" +
			"\tgithub.com/Acme/Upper@v1.2.3/upper.go:7 +0x12\n"
		opts := DefaultOpts()
		opts.LocalGOPATHs = []string{pathJoin(root, "gopath")}
		opts.AnalyzeSources = false
		opts.GuessPaths = false
		s, _, err := ScanSnapshot(strings.NewReader(in), io.Discard, opts)
		compareErr(t, io.EOF, err)
		if !s.guessPaths() {
			t.Error("expected local paths")
		}
		c := &s.Goroutines[0].Stack.Calls[0]
		got := []string{c.Location.String(), c.RelSrcPath, c.LocalSrcPath, c.ImportPath, string(c.srcURL()), string(c.pkgURL())}
		want := []string{
			"GoPkg",
			"github.com/!acme/!upper@v1.2.3/upper.go",
			pathJoin(root, "gopath/pkg/mod/github.com/!acme/!upper@v1.2.3/upper.go"),
			"github.com/!acme/!upper@v1.2.3",
			"https://github.com/Acme/Upper/blob/v1.2.3/upper.go#L7",
			"https://pkg.go.dev/github.com/Acme/Upper@v1.2.3#Call",
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("(-want +got):\n%s", diff)
		}
	})
	// A -trimpath module path whose file is not in the local module cache, e.g.
	// of a replaced module or of another host, has no local file.
	t.Run("TrimpathAbsent", func(t *testing.T) {
		t.Parallel()
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		root = filepath.ToSlash(root)
		// From a go1.27.5 capture with go build -trimpath; go1.24.0 prints the same
		// path. repoURL does not link a module with a major version suffix.
		in := "goroutine 24 [select (no cases)]:\n" +
			"github.com/acme/vn/v2.Call(0x0?)\n" +
			"\tgithub.com/acme/vn/v2@v2.1.0/vn.go:7 +0x12\n"
		opts := DefaultOpts()
		opts.LocalGOPATHs = []string{pathJoin(root, "gopath")}
		opts.AnalyzeSources = false
		opts.GuessPaths = false
		s, _, err := ScanSnapshot(strings.NewReader(in), io.Discard, opts)
		compareErr(t, io.EOF, err)
		if s.guessPaths() {
			t.Error("expected a missing file")
		}
		c := &s.Goroutines[0].Stack.Calls[0]
		got := []string{c.Location.String(), c.RelSrcPath, c.LocalSrcPath, c.ImportPath, string(c.srcURL()), string(c.pkgURL())}
		want := []string{"GoPkg", "github.com/acme/vn/v2@v2.1.0/vn.go", "", "github.com/acme/vn/v2@v2.1.0", "", "https://pkg.go.dev/github.com/acme/vn/v2@v2.1.0#Call"}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("(-want +got):\n%s", diff)
		}
	})
	// A function of the standard library can be in another of its packages and
	// GOROOT can hold "/src/". Without GOROOT, the directory of GOROOT/src/go.mod,
	// which declares module std, was a local module.
	t.Run("LinknameRoot", func(t *testing.T) {
		t.Parallel()
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		root = filepath.ToSlash(root)
		goroot := pathJoin(root, "src/go")
		createTree(t, root, map[string]string{
			"src/go/src/go.mod":          "module std\n",
			"src/go/src/runtime/time.go": "package runtime",
		})
		// From a go1.27.5 capture of a GOPATH mode build; go1.24.0 prints the same
		// frame.
		in := "goroutine 5 [sleep]:\n" +
			"time.Sleep(0x34630b8a000)\n" +
			"\t" + goroot + "/src/runtime/time.go:368 +0x165\n"
		opts := DefaultOpts()
		opts.LocalGOROOT = goroot
		opts.AnalyzeSources = false
		opts.GuessPaths = false
		s, _, err := ScanSnapshot(strings.NewReader(in), io.Discard, opts)
		compareErr(t, io.EOF, err)
		if !s.guessPaths() {
			t.Error("expected local paths")
		}
		compareString(t, goroot, s.RemoteGOROOT)
		c := &s.Goroutines[0].Stack.Calls[0]
		got := []string{c.Location.String(), c.RelSrcPath, c.LocalSrcPath, c.ImportPath}
		want := []string{"Stdlib", "runtime/time.go", goroot + "/src/runtime/time.go", "runtime"}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("(-want +got):\n%s", diff)
		}
	})
	// The standard library files are kept separate from cached modules.
	t.Run("ToolchainRoots", func(t *testing.T) {
		t.Parallel()
		packages := []struct{ pkg, file, fn string }{
			{"runtime", "proc.go", "gopark"},
			{"net/http", "server.go", "(*Server).Serve"},
		}
		roots := []string{
			"/remote/go",
			"/remote/gopath/pkg/mod/golang.org/toolchain@v0.0.1-go1.24.0.linux-amd64",
			"C:/Go",
			"C:/gopath/pkg/mod/golang.org/toolchain@v0.0.1-go1.24.0.windows-amd64",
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
										"\t" + remoteModule + "/" + modulePkg + "/" + line.file + ":1 +0x1d\n"
								}
								if stdlib {
									input += line.pkg + "." + line.fn + "(0x1)\n\t" + remoteRoot + "/src/" + line.pkg + "/" + line.file + ":1 +0x1d\n"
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
	})
	t.Run("GoRun", func(t *testing.T) {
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
		compareGoroutines(t, want, s.Goroutines)

		if !s.guessPaths() {
			t.Error("expected success")
		}
		want[0].Stack.Calls[0].LocalSrcPath = p
		want[0].Stack.Calls[0].RelSrcPath = "main.go"
		// This is not technically true, when using go run there's no need for a
		// go.mod file, but I don't think it's worth handling specifically.
		want[0].Stack.Calls[0].Location = GoMod
		compareGoroutines(t, want, s.Goroutines)
	})
	// Runs github.com/maruel/panicparse/v2/cmd/panic with every supported panic
	// mode, and parses each recording of a mode with the same assertions.
	t.Run("Panic", func(t *testing.T) {
		t.Parallel()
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
		custom := map[string]func(*testing.T, *Snapshot, *bytes.Buffer, []byte, string){
			"args_elided":         testPanicArgsElided,
			"args_stale":          testPanicArgsStale,
			"goroutine_ancestors": testPanicGoroutineAncestors,
			"goroutine_creators":  testPanicGoroutineCreators,
			"goroutine_labels":    testPanicGoroutineLabels,
			"mismatched":          testPanicMismatched,
			"race":                testPanicRace,
			"race_main":           testPanicRaceMain,
			"race_unnamed_struct": testPanicRaceUnnamedStruct,
			"sigquit":             testPanicSigquit,
			"stdlib_and_module":   testPanicStdlibAndModule,
			"str":                 testPanicStr,
			"unnamed_struct":      testPanicUnnamedStruct,
			"utf8":                testPanicUTF8,
		}
		// check parses data, the output of mode cmd, which prints the directory
		// of cmd/panic as dir: ppDir, or panicImportPath with -trimpath.
		check := func(t *testing.T, cmd string, data []byte, dir string) {
			prefix := bytes.Buffer{}
			r := bytes.NewReader(data)
			s, suffix, err := ScanSnapshot(r, &prefix, defaultOpts())
			if err != nil && !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			if s == nil {
				t.Fatal("context is nil")
			}
			// A method wrapper of an unnamed struct has no source file, nor has a
			// goroutine running on another thread, unless its thread prints it with
			// GOTRACEBACK=crash. A -trimpath build prints the files of the main
			// module without local directory.
			found := dir == ppDir && cmd != "race_unnamed_struct" && cmd != "unnamed_struct" &&
				(cmd != "sigquit" || bytes.HasPrefix(data, []byte("GOTRACEBACK=crash\n")))
			if got := s.guessPaths(); got != found {
				t.Fatalf("guessPaths() = %t, want %t", got, found)
			}
			// The text after the snapshot.
			suffix = append(suffix, data[len(data)-r.Len():]...)
			if f := custom[cmd]; f != nil {
				f(t, s, &prefix, suffix, dir)
				return
			}
			compareString(t, "", string(suffix))
			e := want[cmd]
			if e == 0 {
				e = 1
			}
			if got := len(s.Goroutines); got != e {
				t.Fatalf("unexpected Goroutines; want %d, got %d", e, got)
			}
		}

		t.Run("Live", func(t *testing.T) {
			t.Parallel()
			cmds := internaltest.PanicOutputs()
			race, err := internaltest.PanicRaceOutputs()
			if err != nil {
				t.Run("race", func(t *testing.T) {
					t.Parallel()
					t.Skip(err)
				})
			}
			maps.Copy(cmds, race)
			// Make sure all custom handlers are showing up in cmds.
			for n := range custom {
				if _, ok := cmds[n]; !ok && (err == nil || !internaltest.NeedsRace(n)) {
					t.Fatalf("untested mode %q", n)
				}
			}
			out, err := exec.CommandContext(t.Context(), "go", "env", "GOMODCACHE").Output()
			if err != nil {
				t.Fatal(err)
			}
			modCache := strings.ReplaceAll(strings.TrimSpace(string(out)), "\\", "/")
			for cmd, data := range cmds {
				t.Run(cmd, func(t *testing.T) {
					t.Parallel()
					// The words that a function leaves stale depend on the register
					// allocation of the architecture; the expectations are those of
					// the recording.
					if cmd == "args_stale" && runtime.GOARCH != "amd64" {
						t.Skip("stale words differ on " + runtime.GOARCH)
					}
					// Only Linux can send a signal to one thread of the process.
					if cmd == "sigquit" && runtime.GOOS != "linux" {
						t.Skip("sigquit needs Linux")
					}
					// Path guessing looks for the module cache in the first GOPATH, where
					// the go command places it by default.
					if cmd == "stdlib_and_module" && modCache != pathJoin(gopath, "pkg/mod") {
						t.Skip("the module cache is not in the first GOPATH: " + modCache)
					}
					check(t, cmd, data, ppDir)
				})
			}
			for cmd, data := range internaltest.PanicTrimpathOutputs() {
				t.Run("trimpath/"+cmd, func(t *testing.T) {
					t.Parallel()
					check(t, cmd, data, panicImportPath)
				})
			}
		})

		t.Run("Recorded", func(t *testing.T) {
			t.Parallel()
			for dir, scenario := range internaltest.Recordings() {
				if scenario == "panicweb" {
					// It is the output of cmd/panicweb; benchmarks read it.
					continue
				}
				t.Run(dir+"/"+scenario, func(t *testing.T) {
					t.Parallel()
					if strings.HasSuffix(dir, "_trimpath") {
						check(t, scenario, internaltest.Recording(dir, scenario), panicImportPath)
						return
					}
					// Replace the checkout path that capture.sh made generic with the
					// local one, so that the recording parses as the output of a local
					// run on the same sources.
					data := bytes.ReplaceAll(internaltest.Recording(dir, scenario), []byte("/gopath/src/github.com/maruel/panicparse/"), []byte(panicParseDir+"/"))
					check(t, scenario, data, ppDir)
				})
			}
		})
	})
	// Parses the panicweb output.
	//
	// panicweb is a separate binary from the rest of panic because importing the
	// "net" package causes a background thread to be started, which breaks "panic
	// asleep".
	t.Run("Panicweb", func(t *testing.T) {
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
	})
}

// TestGomoduleComplex is an integration test of ScanSnapshot that creates a
// non-trivial tree of go modules using the "replace" statement. It is not a
// subtest of TestScanSnapshot since it sets environment variables, which a
// parallel test cannot.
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
	if err = internaltest.Compile("./cmd", exe, filepath.Join(root, "pkg1")); err != nil {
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
						Line:          4,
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
	compareGoroutines(t, want, s.Goroutines)
}

func TestSnapshot(t *testing.T) {
	t.Parallel()
	t.Run("Aggregate", func(t *testing.T) {
		t.Parallel()
		t.Run("NotAggressive", func(t *testing.T) {
			t.Parallel()
			// 2 goroutines with similar but not exact same signature.
			data := []string{
				"panic: runtime error: index out of range",
				"",
				"goroutine 6 [chan receive]:",
				"main.mainImpl.func1({0x11000000, 0x2}, 0x3)",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:72 +0x49",
				"",
				"goroutine 7 [chan receive]:",
				"main.mainImpl.func1({0x21000000, 0x2}, 0x3)",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:72 +0x49",
				"",
			}
			s, suffix, err := ScanSnapshot(bytes.NewBufferString(strings.Join(data, "\n")), io.Discard, defaultOpts())
			if !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			if s == nil {
				t.Fatal("expected snapshot")
			}
			want := []*Bucket{
				{
					State: "chan receive",
					Stack: Stack{
						Calls: []Call{
							newCall(
								"main.mainImpl.func1",
								Args{Values: []Arg{
									{IsAggregate: true, Fields: Args{
										Values: []Arg{{Value: 0x11000000, IsPtr: true}, {Value: 2}},
									}},
									{Value: 3},
								}},
								"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
								72),
						},
					},
					IDs:   []int{6},
					First: true,
				},
				{
					State: "chan receive",
					Stack: Stack{
						Calls: []Call{
							newCall(
								"main.mainImpl.func1",
								Args{Values: []Arg{
									{IsAggregate: true, Fields: Args{
										Values: []Arg{{Value: 0x21000000, Name: "#1", IsPtr: true}, {Value: 2}},
									}},
									{Value: 3},
								}},
								"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
								72),
						},
					},
					IDs: []int{7},
				},
			}
			a := s.Aggregate(ExactLines)
			compareBuckets(t, want, a.Buckets)
			if a.Snapshot != s {
				t.Fatal("unexpected snapshot")
			}
			compareString(t, "", string(suffix))
		})
		t.Run("ExactMatching", func(t *testing.T) {
			t.Parallel()
			// 3 goroutines with the exact same signature, created by the same function
			// from different goroutines, with different labels.
			data := []string{
				"panic: runtime error: index out of range",
				"",
				"goroutine 6 [chan receive] {a: 1, b: x}:",
				"main.mainImpl.func1({0x11000000, 0x2}, 0x3)",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:72 +0x49",
				"created by main.mainImpl in goroutine 3",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:74 +0xeb",
				"",
				"goroutine 7 [chan receive] {a: 1, b: y}:",
				"main.mainImpl.func1({0x11000000, 0x2}, 0x3)",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:72 +0x49",
				"created by main.mainImpl in goroutine 1",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:74 +0xeb",
				"",
				"goroutine 8 [chan receive] {a: 1}:",
				"main.mainImpl.func1({0x11000000, 0x2}, 0x3)",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:72 +0x49",
				"created by main.mainImpl in goroutine 3",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:74 +0xeb",
				"",
			}
			s, suffix, err := ScanSnapshot(bytes.NewBufferString(strings.Join(data, "\n")), io.Discard, defaultOpts())
			if !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			if s == nil {
				t.Fatal("expected snapshot")
			}
			want := []*Bucket{
				{
					State: "chan receive",
					CreatedBy: Stack{
						Calls: []Call{
							newCall(
								"main.mainImpl",
								Args{},
								"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
								74),
						},
					},
					Stack: Stack{
						Calls: []Call{
							newCall(
								"main.mainImpl.func1",
								Args{Values: []Arg{
									{IsAggregate: true, Fields: Args{
										Values: []Arg{{Value: 0x11000000, Name: "#1", IsPtr: true}, {Value: 2}},
									}},
									{Value: 3},
								}},
								"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
								72),
						},
					},
					IDs:        []int{6, 7, 8},
					CreatorIDs: []int{1, 3},
					Labels:     []Label{{Key: "a", Value: "1"}},
					First:      true,
				},
			}
			compareBuckets(t, want, s.Aggregate(ExactLines).Buckets)
			compareString(t, "", string(suffix))
			t.Run("ancestors", func(t *testing.T) {
				t.Parallel()
				s := getAncestorsSnapshot(t)
				const mainGo = "/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go"
				want := []*Bucket{
					{
						State: "sleep",
						CreatedBy: Stack{
							Calls: []Call{newCall("main.spawnSleepers", Args{}, mainGo, 218)},
						},
						Ancestors: []Ancestor{
							{
								Stack: Stack{
									Calls: []Call{
										newCall("main.spawnSleepers", Args{Elided: true}, mainGo, 218),
										newCall("main.panicGoroutineCreators.func1", Args{Elided: true}, mainGo, 206),
									},
								},
								CreatedBy: Stack{
									Calls: []Call{newCall("main.panicGoroutineCreators", Args{}, mainGo, 204)},
								},
							},
							{
								Stack: Stack{
									Calls: []Call{newCall("main.panicGoroutineCreators", Args{Elided: true}, mainGo, 204)},
								},
							},
						},
						Stack: Stack{
							Calls: []Call{
								newCall("time.Sleep", Args{Values: []Arg{ptr64(0xdf8475800, "#1")}}, "/goroot/src/runtime/time.go", 368),
								newCall("main.spawnSleepers.func1", Args{}, mainGo, 220),
							},
						},
						IDs:                []int{9, 17},
						CreatorIDs:         []int{7, 8},
						AncestorCreatorIDs: [][]int{{1}},
						First:              true,
					},
				}
				compareBuckets(t, want, s.Aggregate(ExactLines).Buckets)
			})
			t.Run("ancestors differ", func(t *testing.T) {
				t.Parallel()
				// Captured from go1.27.5 with GODEBUG=tracebackancestors=2: goroutine 1,
				// then 2 goroutines with the same stack and creator, whose creators were
				// created by different calls. Their buckets tie and neither holds First.
				data := []string{
					"goroutine 1 [running]:",
					"main.main()",
					"\t/gopath/src/probe/main.go:54 +0xb8",
					"",
					"goroutine 17 [select (no cases)]:",
					"main.shared.func1()",
					"\t/gopath/src/probe/main.go:36 +0xf",
					"created by main.shared in goroutine 7",
					"\t/gopath/src/probe/main.go:36 +0x25",
					"[originating from goroutine 7]:",
					"main.shared(...)",
					"\t/gopath/src/probe/main.go:35 +0x25",
					"created by main.main",
					"\t/gopath/src/probe/main.go:51 +0x8d",
					"",
					"goroutine 9 [select (no cases)]:",
					"main.shared.func1()",
					"\t/gopath/src/probe/main.go:36 +0xf",
					"created by main.shared in goroutine 8",
					"\t/gopath/src/probe/main.go:36 +0x25",
					"[originating from goroutine 8]:",
					"main.shared(...)",
					"\t/gopath/src/probe/main.go:35 +0x25",
					"created by main.main",
					"\t/gopath/src/probe/main.go:52 +0x99",
					"",
				}
				s, _, err := ScanSnapshot(bytes.NewBufferString(strings.Join(data, "\n")), io.Discard, defaultOpts())
				if !errors.Is(err, io.EOF) {
					t.Fatal(err)
				}
				// Aggregate ranges over a map, so an order that depends on it fails in
				// some of the runs.
				for range 100 {
					buckets := s.Aggregate(AnyValue).Buckets
					got := make([][]int, 0, len(buckets))
					for _, b := range buckets {
						got = append(got, b.IDs)
					}
					if diff := cmp.Diff([][]int{{1}, {9}, {17}}, got); diff != "" {
						t.Fatalf("Bucket IDs mismatch (-want +got):\n%s", diff)
					}
				}
			})
		})
		t.Run("Aggressive", func(t *testing.T) {
			t.Parallel()
			// 3 goroutines with similar signatures, sharing no label.
			data := []string{
				"panic: runtime error: index out of range",
				"",
				"goroutine 6 [chan receive, 10 minutes] {a: 1}:",
				"main.mainImpl.func1({0x11000000, 0x2}, 0x3)",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:72 +0x49",
				"",
				"goroutine 7 [chan receive, 50 minutes] {a: 2}:",
				"main.mainImpl.func1({0x21000000, 0x2}, 0x3)",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:72 +0x49",
				"",
				"goroutine 8 [chan receive, 100 minutes]:",
				"main.mainImpl.func1({0x31000000, 0x2}, 0x3)",
				"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:72 +0x49",
				"",
			}
			s, suffix, err := ScanSnapshot(bytes.NewBufferString(strings.Join(data, "\n")), io.Discard, defaultOpts())
			if !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			if s == nil {
				t.Fatal("expected snapshot")
			}
			want := []*Bucket{
				{
					State:    "chan receive",
					SleepMin: 10,
					SleepMax: 100,
					Stack: Stack{
						Calls: []Call{
							newCall(
								"main.mainImpl.func1",
								Args{Values: []Arg{
									{IsAggregate: true, Fields: Args{
										Values: []Arg{{Value: 0x11000000, Name: "*", IsPtr: true}, {Value: 2}},
									}},
									{Value: 3},
								}},
								"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
								72),
						},
					},
					IDs:   []int{6, 7, 8},
					First: true,
				},
			}
			compareBuckets(t, want, s.Aggregate(AnyPointer).Buckets)
			compareString(t, "", string(suffix))
			t.Run("cgo", func(t *testing.T) {
				t.Parallel()
				// 3 goroutines in C without a symbolizer; the program counter tells apart
				// frames that print the same otherwise, and merging keeps it.
				data := []string{
					"goroutine 6 [syscall, locked to thread]:",
					"non-Go function at pc=0x485c3e",
					"main._Cfunc_crashC(0x1)",
					"\t_cgo_gotypes.go:82 +0x45",
					"",
					"goroutine 7 [syscall, locked to thread]:",
					"non-Go function at pc=0x485c3e",
					"main._Cfunc_crashC(0x2)",
					"\t_cgo_gotypes.go:82 +0x45",
					"",
					"goroutine 8 [syscall, locked to thread]:",
					"non-Go function at pc=0x485c5b",
					"main._Cfunc_crashC(0x1)",
					"\t_cgo_gotypes.go:82 +0x45",
					"",
				}
				s, _, err := ScanSnapshot(bytes.NewBufferString(strings.Join(data, "\n")), io.Discard, defaultOpts())
				if !errors.Is(err, io.EOF) {
					t.Fatal(err)
				}
				want := []*Bucket{
					{
						State:  "syscall",
						Locked: true,
						Stack: Stack{
							Calls: []Call{{PC: 0x485c3e, Args: Args{Values: []Arg{}}}, newCall("main._Cfunc_crashC", Args{Values: []Arg{{Name: "*", Value: 1}}}, "_cgo_gotypes.go", 82)},
						},
						IDs:   []int{6, 7},
						First: true,
					},
					{
						State:  "syscall",
						Locked: true,
						Stack: Stack{
							Calls: []Call{{PC: 0x485c5b}, newCall("main._Cfunc_crashC", Args{Values: []Arg{{Value: 1}}}, "_cgo_gotypes.go", 82)},
						},
						IDs: []int{8},
					},
				}
				compareBuckets(t, want, s.Aggregate(AnyValue).Buckets)
			})
		})
		t.Run("Goroutine0", func(t *testing.T) {
			t.Parallel()
			// A crash dump prints goroutine 0 of each thread; buckets that only
			// differ by their arguments keep the order of the dump.
			const n = 32
			data := make([]string, 0, 4*n)
			want := make([]*Bucket, 0, n)
			for i := range n {
				data = append(data,
					"goroutine 0 gp=0x9104c88 m=6 mp=0x9100808 [idle]:",
					fmt.Sprintf("runtime.mcall(0x%x)", i+1),
					"\t/goroot/src/runtime/asm_386.s:296 +0x4c",
					"",
				)
				want = append(want, &Bucket{
					State: "idle",
					Stack: Stack{
						Calls: []Call{newCall("runtime.mcall", Args{Values: []Arg{{Value: uint64(i + 1)}}}, "/goroot/src/runtime/asm_386.s", 296)},
					},
					IDs:   []int{0},
					First: i == 0,
				})
			}
			s, _, err := ScanSnapshot(bytes.NewBufferString(strings.Join(data, "\n")), io.Discard, defaultOpts())
			if !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			compareBuckets(t, want, s.Aggregate(ExactLines).Buckets)
		})
		t.Run("DeadlockPanic", func(t *testing.T) {
			t.Parallel()
			// Test for crash found at https://github.com/maruel/panicparse/issues/56.
			data := []string{
				"panic: deadlock detected at fmut",
				"",
				"goroutine 11 [select, 55 minutes]:",
				"foo.Bar()",
				"  foo/foo.go:467 +0x2b8",
				"foo.baz(0x3)",
				"  foo/foo.go:643 +0x69",
				"created by foo.main in goroutine 1",
				"  foo/foo.go:631 +0x4b",
				"",
				"goroutine 52 [select, 55 minutes]:",
				"foo.Bar()",
				"  foo/foo.go:467 +0x2b8",
				"created by foo.bozo in goroutine 1",
				"  foo/foo.go:420 +0x33",
				"",
				"goroutine 55 [select, 55 minutes]:",
				"foo.Bar()",
				"  foo/foo.go:467 +0x2b8",
				"foo.baz(0x1)",
				"  foo/foo.go:643 +0x69",
				"created by foo.main in goroutine 1",
				"  foo/foo.go:631 +0x4b",
			}
			s, suffix, err := ScanSnapshot(bytes.NewBufferString(strings.Join(data, "\n")), io.Discard, defaultOpts())
			if !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			if s == nil {
				t.Fatal("expected snapshot")
			}
			want := []*Bucket{
				{
					State: "select",
					CreatedBy: Stack{Calls: []Call{
						{
							Func:          Func{Complete: "foo.main", ImportPath: "foo", DirName: "foo", Name: "main"},
							RemoteSrcPath: "foo/foo.go",
							Line:          631,
							SrcName:       "foo.go",
							DirSrc:        "foo/foo.go",
							ImportPath:    "foo",
						},
					}},
					SleepMin: 55,
					SleepMax: 55,
					Stack: Stack{
						Calls: []Call{
							{
								Func: Func{
									Complete:   "foo.Bar",
									ImportPath: "foo",
									DirName:    "foo",
									Name:       "Bar",
									IsExported: true,
								},
								RemoteSrcPath: "foo/foo.go",
								Line:          467,
								SrcName:       "foo.go",
								DirSrc:        "foo/foo.go",
								ImportPath:    "foo",
							},
							{
								Func:          Func{Complete: "foo.baz", ImportPath: "foo", DirName: "foo", Name: "baz"},
								Args:          Args{Values: []Arg{{Value: 3}}},
								RemoteSrcPath: "foo/foo.go",
								Line:          643,
								SrcName:       "foo.go",
								DirSrc:        "foo/foo.go",
								ImportPath:    "foo",
							},
						},
					},
					IDs:        []int{11},
					CreatorIDs: []int{1},
					First:      true,
				},
				{
					State: "select",
					CreatedBy: Stack{Calls: []Call{
						{
							Func:          Func{Complete: "foo.main", ImportPath: "foo", DirName: "foo", Name: "main"},
							RemoteSrcPath: "foo/foo.go",
							Line:          631,
							SrcName:       "foo.go",
							DirSrc:        "foo/foo.go",
							ImportPath:    "foo",
						},
					}},
					SleepMin: 55,
					SleepMax: 55,
					Stack: Stack{
						Calls: []Call{
							{
								Func: Func{
									Complete:   "foo.Bar",
									ImportPath: "foo",
									DirName:    "foo",
									Name:       "Bar",
									IsExported: true,
								},
								RemoteSrcPath: "foo/foo.go",
								Line:          467,
								SrcName:       "foo.go",
								DirSrc:        "foo/foo.go",
								ImportPath:    "foo",
							},
							{
								Func:          Func{Complete: "foo.baz", ImportPath: "foo", DirName: "foo", Name: "baz"},
								Args:          Args{Values: []Arg{{Value: 1}}},
								RemoteSrcPath: "foo/foo.go",
								Line:          643,
								SrcName:       "foo.go",
								DirSrc:        "foo/foo.go",
								ImportPath:    "foo",
							},
						},
					},
					IDs:        []int{55},
					CreatorIDs: []int{1},
				},
				{
					State: "select",
					CreatedBy: Stack{
						Calls: []Call{
							{
								Func:          Func{Complete: "foo.bozo", ImportPath: "foo", DirName: "foo", Name: "bozo"},
								RemoteSrcPath: "foo/foo.go",
								Line:          420,
								SrcName:       "foo.go",
								DirSrc:        "foo/foo.go",
								ImportPath:    "foo",
							},
						},
					},
					SleepMin: 55,
					SleepMax: 55,
					Stack: Stack{
						Calls: []Call{
							{
								Func: Func{
									Complete:   "foo.Bar",
									ImportPath: "foo",
									DirName:    "foo",
									Name:       "Bar",
									IsExported: true,
								},
								RemoteSrcPath: "foo/foo.go",
								Line:          467,
								SrcName:       "foo.go",
								DirSrc:        "foo/foo.go",
								ImportPath:    "foo",
							},
						},
					},
					IDs:        []int{52},
					CreatorIDs: []int{1},
				},
			}
			compareBuckets(t, want, s.Aggregate(AnyPointer).Buckets)
			compareString(t, "", string(suffix))
		})
	})
	t.Run("augment", func(t *testing.T) {
		t.Parallel()
		t.Run("valid", func(t *testing.T) {
			t.Parallel()
			gm := map[string]string{"/root": "main"}
			newCallSrc := func(f string, a Args, s string, l int) Call {
				c := newCall(f, a, s, l)
				// Simulate findRoots().
				if !c.updateLocations(&Snapshot{LocalGOROOT: goroot, RemoteGOROOT: goroot, RemoteGOPATHs: gopaths, LocalGomods: gm}) {
					t.Fatalf("c.updateLocations() failed on %s with GOPATHs %v", s, gopaths)
				}
				return c
			}

			type testCase struct {
				name  string
				input string
				// archBlock lists the GOARCH values to skip this row on: the row
				// failed there with a 2022 toolchain in
				// https://github.com/maruel/panicparse/issues/80.
				//
				// TODO: Run the rows on each listed GOARCH with the pinned toolchain
				// and remove each entry whose row passes.
				archBlock goarchList
				want      Stack
			}
			data := []testCase{
				{
					"local function doesn't interfere",
					`func main() {
						f("yo")
					}
					func f(s string) {
						a := func(i int) int {
							return 1 + i
						}
						_ = a(3)
						panic("ooh")
					}`,
					goarchList{"arm", "arm64", "ppc64le", "riscv64"},
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{
										Values: []Arg{{IsPtr: true}, {Value: 2}},
									}}},
									Processed: []string{"string(0x0, len=2)"},
								},
								"/root/main.go",
								10),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"func",
					`func main() {
						f(func() string { return "ooh" })
					}
					func f(a func() string) {
						panic(a())
					}`,
					goarchList{"arm"},
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values:    []Arg{{IsPtr: true}},
									Processed: []string{"func(0x0)"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"func ellipsis",
					`func main() {
						f(func() string { return "ooh" })
					}
					func f(a ...func() string) {
						panic(a[0]())
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{
										Values: []Arg{{IsPtr: true}, {Value: 1}, {Value: 1}},
									}}},
									Processed: []string{"[]func(0x0 len=1 cap=1)"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"interface{}",
					`func main() {
						f(make([]interface{}, 5, 7))
					}
					func f(a []interface{}) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{
										Values: []Arg{{IsPtr: true}, {Value: 5}, {Value: 7}},
									}}},
									Processed: []string{"[]interface{}(0x0 len=5 cap=7)"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"[]int",
					`func main() {
						f(make([]int, 5, 7))
					}
					func f(a []int) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{
										Values: []Arg{{IsPtr: true}, {Value: 5}, {Value: 7}},
									}}},
									Processed: []string{"[]int(0x0 len=5 cap=7)"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"[]interface{}",
					`func main() {
						f([]interface{}{"ooh"})
					}
					func f(a []interface{}) {
						panic(a[0].(string))
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{
										Values: []Arg{{IsPtr: true}, {Value: 1}, {Value: 1}},
									}}},
									Processed: []string{"[]interface{}(0x0 len=1 cap=1)"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"map[int]int",
					`func main() {
						f(map[int]int{1: 2})
					}
					func f(a map[int]int) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values:    []Arg{{IsPtr: true}},
									Processed: []string{"map[int]int(0x0)"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"map[interface{}]interface{}",
					`func main() {
						f(make(map[interface{}]interface{}))
					}
					func f(a map[interface{}]interface{}) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values:    []Arg{{IsPtr: true}},
									Processed: []string{"map[interface{}]interface{}(0x0)"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"chan int",
					`func main() {
						f(make(chan int))
					}
					func f(a chan int) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values:    []Arg{{IsPtr: true}},
									Processed: []string{"chan int(0x0)"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"chan interface{}",
					`func main() {
						f(make(chan interface{}))
					}
					func f(a chan interface{}) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values:    []Arg{{IsPtr: true}},
									Processed: []string{"chan interface{}(0x0)"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"nested composite types",
					`func main() {
						f([1][1]int{{7}}, map[string][]int{}, make(chan int), make(chan int), &[]T{})
					}
					type T struct{}
					func f(a [1][1]int, m map[string][]int, r <-chan int, s chan<- int, p *[]T) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{
										{IsAggregate: true, Fields: Args{Values: []Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 7}}}}}}},
										{IsPtr: true},
										{IsPtr: true},
										{IsPtr: true},
										{IsPtr: true},
									},
									Processed: []string{
										"[1][1]int{[1]int{7}}", "map[string][]int(0x0)", "<-chan int(0x0)", "chan<- int(0x0)",
										"*[]T(0x0)",
									},
								},
								"/root/main.go",
								7),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"generic instantiations",
					`func main() {
						f(List[int]{}, Map[string, []int]{})
					}
					type List[E any] struct{ p *E }
					type Map[K comparable, V any] struct{ m map[K]V }
					func f(l List[int], m Map[string, []int]) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{
										{IsAggregate: true, Fields: Args{Values: []Arg{{}}}},
										{IsAggregate: true, Fields: Args{Values: []Arg{{}}}},
									},
									Processed: []string{"List[int]{*E(0x0)}", "Map[string,[]int]{map[K]V(0x0)}"},
								},
								"/root/main.go",
								8),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				// The runtime prints the instantiation dictionary in place of the receiver
				// of a method of a generic type.
				{
					"generic non-pointer method",
					`func main() {
						G[int]{}.f(42)
					}
					type G[E any] struct{ e E }
					func (g G[E]) f(n int) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.G[...].f",
								Args{
									Values:    []Arg{{IsPtr: true}, {Value: 42}},
									Processed: []string{"dict=0x0", "42"},
								},
								"/root/main.go",
								7),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"generic pointer method",
					`func main() {
						new(G[int]).f(42)
					}
					type G[E any] struct{ e E }
					func (g *G[E]) f(n int) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.(*G[...]).f",
								Args{
									Values:    []Arg{{IsPtr: true}, {Value: 42}},
									Processed: []string{"dict=0x0", "42"},
								},
								"/root/main.go",
								7),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"anonymous struct, constant length and func types",
					`const N = 2
					func main() {
						f(struct{ a int }{42}, [N]int{3, 4}, nil)
					}
					func f(s struct{ a int }, a [N]int, fn func(int) string) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{
										{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 42}}}},
										{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 3}, {Value: 4}}}},
										{},
									},
									Processed: []string{"struct{...}{42}", "[N]int{3, 4}", "func(0x0)"},
								},
								"/root/main.go",
								7),
							newCallSrc("main.main", Args{}, "/root/main.go", 4),
						},
					},
				},
				{
					"non-pointer method",
					`func main() {
						var s S
						s.f()
					}
					type S struct {}
					func (s S) f() {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.S.f",
								Args{
									Values:    []Arg{{IsAggregate: true, Fields: Args{}}},
									Processed: []string{"S{}"},
								},
								"/root/main.go",
								8),
							newCallSrc("main.main", Args{}, "/root/main.go", 4),
						},
					},
				},
				{
					"non-pointer method with zero-size and pointer-word arguments",
					`func main() {
						var c chan struct{}
						var m map[string]int
						var fn func()
						V{7}.f(struct{}{}, E{}, [0]int{}, c, m, fn, 42, struct{}{})
					}
					type V struct{ i int }
					type E struct{}
					func (v V) f(a struct{}, e E, z [0]int, c chan struct{}, m map[string]int, fn func(), n int, b struct{}) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.V.f",
								Args{
									Values: []Arg{
										{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 7}}}},
										{IsAggregate: true},
										{IsAggregate: true},
										{IsAggregate: true},
										{},
										{},
										{},
										{Value: 42},
										{IsAggregate: true},
									},
									Processed: []string{
										"V{7}", "struct{}{}", "E{}", "[0]int{}", "chan struct{}(0x0)", "map[string]int(0x0)", "func(0x0)", "42",
										"struct{}{}",
									},
								},
								"/root/main.go",
								11),
							newCallSrc("main.main", Args{}, "/root/main.go", 6),
						},
					},
				},
				{
					"pointer method",
					`func main() {
						var s S
						s.f()
					}
					type S struct {}
					func (s *S) f() {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.(*S).f",
								Args{
									Values:    []Arg{{IsPtr: true}},
									Processed: []string{"*S(0x0)"},
								},
								"/root/main.go",
								8),
							newCallSrc("main.main", Args{}, "/root/main.go", 4),
						},
					},
				},
				{
					"one-line method",
					`func main() {
						V{7}.f(struct{}{}, 42)
					}
					type V struct{ i int }
					func (v V) f(a struct{}, n int) { panic("ooh") }`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.V.f",
								Args{
									Values: []Arg{
										{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 7}}}},
										{IsAggregate: true},
										{Value: 42},
									},
									Processed: []string{"V{7}", "struct{}{}", "42"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"methods through an alias receiver",
					`func main() {
						(&A{7}).g(41)
					}
					type T struct{ i int }
					type A = T
					func (a *A) g(n int) { a.f(n + 1) }
					func (a A) f(n int) { panic("ooh") }`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.T.f",
								Args{
									Values: []Arg{
										{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 7}}}},
										{Value: 42},
									},
									Processed: []string{"A{7}", "42"},
								},
								"/root/main.go",
								8),
							newCallSrc(
								"main.(*T).g",
								Args{
									Values:    []Arg{{IsPtr: true}, {Value: 41}},
									Processed: []string{"*A(0x0)", "41"},
								},
								"/root/main.go",
								7),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"method through an alias of a pointer type",
					`func main() {
						P(&T{7}).m(42, true)
					}
					type T struct{ i int }
					type P = *T
					func (p P) m(n int, ok bool) { panic("ooh") }`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.(*T).m",
								Args{
									Values:    []Arg{{IsPtr: true}, {Value: 42}, {Value: 1}},
									Processed: []string{"P(0x0)", "42", "true"},
								},
								"/root/main.go",
								7),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"two functions on one line",
					`func main() {
						f(41)
					}
					func f(n int) { g("ooh", n+1) }; func g(s string, n int) { panic(s) }`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.g",
								Args{
									Values: []Arg{
										{IsAggregate: true, Fields: Args{Values: []Arg{{IsPtr: true}, {Value: 3}}}},
										{Value: 42},
									},
									Processed: []string{"string(0x0, len=3)", "42"},
								},
								"/root/main.go",
								5),
							newCallSrc("main.f", Args{Values: []Arg{{Value: 41}}, Processed: []string{"41"}}, "/root/main.go", 5),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"closure with arguments",
					`func main() {
						f(9)
					}
					func f(b byte) {
						func(s string, n int) {
							panic(s)
						}("ooh", 42)
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f.func1",
								Args{
									Values: []Arg{
										{IsAggregate: true, Fields: Args{Values: []Arg{{IsPtr: true}, {Value: 3}}}},
										{Value: 42},
									},
									Processed: []string{"string(0x0, len=3)", "42"},
								},
								"/root/main.go",
								7),
							newCallSrc("main.f", Args{Values: []Arg{{Value: 9}}, Processed: []string{"9"}}, "/root/main.go", 8),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"closure on its declaration line",
					`func main() {
						f(9)
					}
					func f(b byte) { func(s string, n int) { panic(s) }("ooh", 42) }`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f.func1",
								Args{
									Values: []Arg{
										{IsAggregate: true, Fields: Args{Values: []Arg{{IsPtr: true}, {Value: 3}}}},
										{Value: 42},
									},
									Processed: []string{"string(0x0, len=3)", "42"},
								},
								"/root/main.go",
								5),
							newCallSrc("main.f", Args{Values: []Arg{{Value: 9}}, Processed: []string{"9"}}, "/root/main.go", 5),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"closures sharing a line are not decoded",
					`func main() {
						f(9)
					}
					func f(b byte) { func(n int) {}(1); func(s string, n int) { panic(s) }("ooh", 42) }`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f.func2",
								Args{
									Values: []Arg{
										{IsAggregate: true, Fields: Args{Values: []Arg{{IsPtr: true}, {Value: 3}}}},
										{Value: 42},
									},
								},
								"/root/main.go",
								5),
							newCallSrc("main.f", Args{Values: []Arg{{Value: 9}}, Processed: []string{"9"}}, "/root/main.go", 5),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"string",
					`func main() {
					  f("ooh")
					}
					func f(s string) {
						panic(s)
					}`,
					goarchList{"arm", "arm64", "ppc64le", "riscv64"},
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{
										Values: []Arg{{IsPtr: true}, {Value: 3}},
									}}},
									Processed: []string{"string(0x0, len=3)"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"string and int",
					`func main() {
					  f("ooh", 42)
					}
					func f(s string, i int) {
						panic(s)
					}`,
					goarchList{"arm", "arm64", "ppc64le", "riscv64"},
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{
										{IsAggregate: true, Fields: Args{
											Values: []Arg{{IsPtr: true}, {Value: 3}},
										}},
										{Value: 42},
									},
									Processed: []string{"string(0x0, len=3)", "42"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"values are elided",
					`func main() {
						f(0, 0, 0, 0, 0, 0, 0, 0, 42, 43, 44, 45, nil)
					}
					func f(s1, s2, s3, s4, s5, s6, s7, s8, s9, s10, s11, s12 int, s13 interface{}) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values:    []Arg{{}, {}, {}, {}, {}, {}, {}, {}, {Value: 42}, {Value: 43}},
									Processed: []string{"0", "0", "0", "0", "0", "0", "0", "0", "42", "43"},
									Elided:    true,
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"error",
					`import "errors"
					func main() {
						f(errors.New("ooh"))
					}
					func f(err error) {
						panic(err.Error())
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{
										Values: []Arg{{IsPtr: true}, {IsPtr: true}},
									}}},
									Processed: []string{"error{0x0, 0x0}"},
								},
								"/root/main.go",
								7),
							newCallSrc("main.main", Args{}, "/root/main.go", 4),
						},
					},
				},
				{
					"error unnamed",
					`import "errors"
					func main() {
						f(errors.New("ooh"))
					}
					func f(error) {
						panic("ooh")
					}`,
					goarchList{"arm", "arm64", "mipsle", "mips64le", "ppc64le", "riscv64", "s390x"},
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{
										Values: []Arg{
											{IsPtr: true},
											{IsPtr: true},
										},
									}}},
									Processed: []string{"error{0x0, 0x0}"},
								},
								"/root/main.go",
								7),
							newCallSrc("main.main", Args{}, "/root/main.go", 4),
						},
					},
				},
				{
					"float32",
					`func main() {
						f(0.5)
					}
					func f(v float32) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								// The pointer guess takes the bits of 0.5 for an address.
								Args{
									Values:    []Arg{{Value: 0x3f000000, IsPtr: true}},
									Processed: []string{"0.5"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"float64",
					`func main() {
						f(0.5)
					}
					func f(v float64) {
						panic("ooh")
					}`,
					goarchList{"arm", "mipsle"},
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values:    []Arg{ptr64(0x3fe0000000000000, "")},
									Processed: []string{"0.5"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"uint",
					`func main() {
						f(123)
					}
					func f(v uint) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values:    []Arg{{Value: 123}},
									Processed: []string{"123"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"negative int32",
					`func main() {
						f(-123)
					}
					func f(v int32) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values:    []Arg{ptr64(0xffffff85, "")},
									Processed: []string{"-123"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"array",
					`func main() {
						f([3]byte{2, 3, 4})
					}
					func f(v2 [3]byte) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{
										{IsAggregate: true, Fields: Args{
											Values: []Arg{{Value: 2}, {Value: 3}, {Value: 4}},
										}},
									},
									Processed: []string{"[3]byte{2, 3, 4}"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"deeply nested aggregate type",
					`func main() {
						f(a{b{c{d{13}}}})
					}
					func f(v a) {
						panic("ooh")
					}
					type a struct{ b }
					type b struct{ c }
					type c struct{ d }
					type d struct{ i int }`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{
										Values: []Arg{{IsAggregate: true, Fields: Args{
											Values: []Arg{{IsAggregate: true, Fields: Args{
												Values: []Arg{{IsAggregate: true, Fields: Args{
													Values: []Arg{{Value: 13}},
												}}},
											}}},
										}}},
									}}},
									Processed: []string{"a{b{c{d{13}}}}"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"deeply nested aggregate type with elision",
					`func main() {
						f(a{b{c{d{e{13}}}}})
					}
					func f(v a) {
						panic("ooh")
					}
					type a struct{ b }
					type b struct{ c }
					type c struct{ d }
					type d struct{ e }
					type e struct{ i int }`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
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
									Processed: []string{"a{...}"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"named scalar types",
					`func main() {
						f(7, true, 1.5)
					}
					type I int
					type B bool
					type F float64
					func f(i I, b B, x F) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values:    []Arg{{Value: 7}, {Value: 1}, ptr64(0x3ff8000000000000, "")},
									Processed: []string{"I(7)", "B(true)", "F(1.5)"},
								},
								"/root/main.go",
								9),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"struct with mixed fields",
					`func main() {
						f(M{42, true, "abc", 1.5})
					}
					type M struct {
						N  int
						OK bool
						S  string
						F  float64
					}
					func f(m M) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{Values: []Arg{
										{Value: 42},
										{Value: 1},
										{IsAggregate: true, Fields: Args{Values: []Arg{{IsPtr: true}, {Value: 3}}}},
										ptr64(0x3ff8000000000000, ""),
									}}}},
									Processed: []string{"M{42, true, string(0x0, len=3), 1.5}"},
								},
								"/root/main.go",
								12),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"nested and embedded structs, arrays",
					`func main() {
						f(Out{In{1, 2}, nil, -3}, Emb{In{4, 5}, 6}, [2]int{7, 8})
					}
					type In struct{ A, B int }
					type Out struct {
						In In
						P  *In
						X  int8
					}
					type Emb struct {
						In
						Z uint16
					}
					func f(o Out, e Emb, a [2]int) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{
										{IsAggregate: true, Fields: Args{Values: []Arg{
											{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 1}, {Value: 2}}}},
											{},
											{Value: 0xfd},
										}}},
										{IsAggregate: true, Fields: Args{Values: []Arg{
											{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 4}, {Value: 5}}}},
											{Value: 6},
										}}},
										{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 7}, {Value: 8}}}},
									},
									Processed: []string{"Out{In{1, 2}, *In(0x0), -3}", "Emb{In{4, 5}, 6}", "[2]int{7, 8}"},
								},
								"/root/main.go",
								16),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"array of structs",
					`func main() {
						f([2]P{{1, 2}, {3, 4}})
					}
					type P struct{ X, Y int }
					func f(a [2]P) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{Values: []Arg{
										{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 1}, {Value: 2}}}},
										{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 3}, {Value: 4}}}},
									}}}},
									Processed: []string{"[2]P{P{1, 2}, P{3, 4}}"},
								},
								"/root/main.go",
								7),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"complex numbers and a nil interface",
					`func main() {
						f(1+2i, 3-4i, nil)
					}
					func f(a complex128, b complex64, err error) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{
										{IsAggregate: true, Fields: Args{Values: []Arg{
											ptr64(0x3ff0000000000000, ""), ptr64(0x4000000000000000, ""),
										}}},
										{IsAggregate: true, Fields: Args{Values: []Arg{
											{Value: 0x40400000, IsPtr: true}, ptr64(0xc0800000, ""),
										}}},
										{IsAggregate: true, Fields: Args{Values: []Arg{{}, {}}}},
									},
									Processed: []string{"complex128(1+2i)", "complex64(3-4i)", "error(nil)"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"named string and slice types",
					`func main() {
						f("abc", L{1, 2})
					}
					type S string
					type L []int
					func f(s S, l L) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{
										{IsAggregate: true, Fields: Args{Values: []Arg{{IsPtr: true}, {Value: 3}}}},
										{IsAggregate: true, Fields: Args{Values: []Arg{{IsPtr: true}, {Value: 2}, {Value: 2}}}},
									},
									Processed: []string{"S(0x0, len=3)", "L(0x0 len=2 cap=2)"},
								},
								"/root/main.go",
								8),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"type of the standard library",
					`import "time"
					func main() {
						f(time.Hour)
					}
					func f(d time.Duration) {
						panic("ooh")
					}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values:    []Arg{ptr64(3600000000000, "")},
									Processed: []string{"Duration(3600000000000)"},
								},
								"/root/main.go",
								7),
							newCallSrc("main.main", Args{}, "/root/main.go", 4),
						},
					},
				},
				{
					"argument offsets partially too large",
					`import "unsafe"
					func main() {
						f(a{b{c{d{e{}}}}}, 13, []int{14, 15})
					}
					func f(v a, i int, s []int) {
						panic("ooh")
					}
					type a struct{ b }
					type b struct{ c }
					type c struct{ d }
					type d struct{ e }
					// The traceback records no argument offset at or above
					// 0xf0; the capacity of s is the first word at 0xf0.
					type e struct{ i [0xf0 - 3*unsafe.Sizeof(0)]byte }`,
					goarchList{"arm", "mipsle"},
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{
										{IsAggregate: true, Fields: Args{
											Values: []Arg{{IsAggregate: true, Fields: Args{
												Values: []Arg{{IsAggregate: true, Fields: Args{
													Values: []Arg{{IsAggregate: true, Fields: Args{
														Values: []Arg{{IsAggregate: true, Fields: Args{
															Elided: true,
														}}},
													}}},
												}}},
											}}},
										}},
										{Value: 13},
										{IsAggregate: true, Fields: Args{
											Values: []Arg{
												{IsPtr: true},
												{Value: 2},
												{IsOffsetTooLarge: true},
											},
										}},
									},
									Processed: []string{"a{...}", "13", "[]int(0x0 len=2 cap=_)"},
								},
								"/root/main.go",
								7),
							newCallSrc("main.main", Args{}, "/root/main.go", 4),
						},
					},
				},
				{
					"argument offsets entirely too large",
					`func main() {
						f(a{b{c{d{e{}}}}}, 13, []int{14, 15})
					}
					func f(v a, i int, s []int) {
						panic("ooh")
					}
					type a struct{ b }
					type b struct{ c }
					type c struct{ d }
					type d struct{ e }
					// The traceback records no argument offset at or above
					// 0xf0; i is the first word at 0xf0.
					type e struct{ i [0xf0]byte }`,
					goarchList{"arm", "mipsle"},
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.f",
								Args{
									Values: []Arg{
										{IsAggregate: true, Fields: Args{
											Values: []Arg{{IsAggregate: true, Fields: Args{
												Values: []Arg{{IsAggregate: true, Fields: Args{
													Values: []Arg{{IsAggregate: true, Fields: Args{
														Values: []Arg{{IsAggregate: true, Fields: Args{
															Elided: true,
														}}},
													}}},
												}}},
											}}},
										}},
										{IsOffsetTooLarge: true},
										{IsAggregate: true, Fields: Args{
											Values: []Arg{
												{IsOffsetTooLarge: true},
												{IsOffsetTooLarge: true},
												{IsOffsetTooLarge: true},
											},
										}},
									},
									Processed: []string{"a{...}", "_", "[]int(_ len=_ cap=_)"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				// The following subtests are adapted from TestTracebackArgs in
				// src/runtime/traceback_test.go in the Go runtime.
				{
					"testTracebackArgs1",
					`func main() {
							testTracebackArgs1(1, 2, 3, 4, 5)
						}
						func testTracebackArgs1(a, b, c, d, e int) int {
							panic("ooh")
						}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.testTracebackArgs1",
								Args{
									Values: []Arg{
										{Value: 1}, {Value: 2}, {Value: 3}, {Value: 4}, {Value: 5},
									},
									Processed: []string{"1", "2", "3", "4", "5"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"testTracebackArgs2",
					`func main() {
							testTracebackArgs2(false, struct {
								a, b, c int
								x       [2]int
							}{1, 2, 3, [2]int{4, 5}}, [0]int{}, [3]byte{6, 7, 8})
						}
						func testTracebackArgs2(a bool, b struct {
							a, b, c int
							x       [2]int
						}, _ [0]int, d [3]byte) int {
							panic("ooh")
						}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.testTracebackArgs2",
								Args{
									Values: []Arg{
										{Value: 0},
										{IsAggregate: true, Fields: Args{
											Values: []Arg{
												{Value: 1},
												{Value: 2},
												{Value: 3},
												{IsAggregate: true, Fields: Args{
													Values: []Arg{
														{Value: 4},
														{Value: 5},
													},
												}},
											},
										}},
										{IsAggregate: true},
										{IsAggregate: true, Fields: Args{
											Values: []Arg{
												{Value: 6},
												{Value: 7},
												{Value: 8},
											},
										}},
									},
									Processed: []string{"false", "struct{...}{1, 2, 3, [2]int{4, 5}}", "[0]int{}", "[3]byte{6, 7, 8}"},
								},
								"/root/main.go",
								12),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"testTracebackArgs3",
					`func main() {
							testTracebackArgs3([3]byte{1, 2, 3}, 4, 5, 6, [3]byte{7, 8, 9})
						}
						func testTracebackArgs3(x [3]byte, a, b, c int, y [3]byte) int {
							panic("ooh")
						}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.testTracebackArgs3",
								Args{
									Values: []Arg{
										{IsAggregate: true, Fields: Args{
											Values: []Arg{
												{Value: 1},
												{Value: 2},
												{Value: 3},
											},
										}},
										{Value: 4},
										{Value: 5},
										{Value: 6},
										{IsAggregate: true, Fields: Args{
											Values: []Arg{
												{Value: 7},
												{Value: 8},
												{Value: 9},
											},
										}},
									},
									Processed: []string{"[3]byte{1, 2, 3}", "4", "5", "6", "[3]byte{7, 8, 9}"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"testTracebackArgs4",
					`func main() {
							testTracebackArgs4(true, [1][1][1][1][1][1][1][1][1][1]int{})
						}
						func testTracebackArgs4(a bool, x [1][1][1][1][1][1][1][1][1][1]int) int {
							panic("ooh")
						}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.testTracebackArgs4",
								Args{
									Values: []Arg{
										{Value: 1},
										{IsAggregate: true, Fields: Args{
											Values: []Arg{{IsAggregate: true, Fields: Args{
												Values: []Arg{{IsAggregate: true, Fields: Args{
													Values: []Arg{{IsAggregate: true, Fields: Args{
														Values: []Arg{{IsAggregate: true, Fields: Args{
															Elided: true,
														}}},
													}}},
												}}},
											}}},
										}},
									},
									Processed: []string{"true", "[1][1][1][1][1][1][1][1][1][1]int{...}"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"testTracebackArgs5",
					`func main() {
							z := [0]int{}
							testTracebackArgs5(false, struct {
								x int
								y [0]int
								z [2][0]int
							}{1, z, [2][0]int{}}, z, z, z, z, z, z, z, z, z, z, z, z)
						}
						func testTracebackArgs5(a bool, x struct {
							x int
							y [0]int
							z [2][0]int
						}, _, _, _, _, _, _, _, _, _, _, _, _ [0]int) {
							panic("ooh")
						}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.testTracebackArgs5",
								Args{
									Values: []Arg{
										{Value: 0},
										{IsAggregate: true, Fields: Args{
											Values: []Arg{
												{Value: 1},
												{IsAggregate: true},
												{IsAggregate: true, Fields: Args{
													Values: []Arg{
														{IsAggregate: true}, {IsAggregate: true},
													},
												}},
											},
										}},
										{IsAggregate: true}, {IsAggregate: true},
										{IsAggregate: true}, {IsAggregate: true},
										{IsAggregate: true},
									},
									Processed: []string{"false", "struct{...}{1, [0]int{}, [2][0]int{[0]int{}, [0]int{}}}", "[0]int{}", "[0]int{}", "[0]int{}", "[0]int{}", "[0]int{}"},
									Elided:    true,
								},
								"/root/main.go",
								15),
							newCallSrc("main.main", Args{}, "/root/main.go", 4),
						},
					},
				},
				{
					"testTracebackArgs6a",
					`func main() {
							testTracebackArgs6a(1, 2, 3, 4, 5, 6, 7, 8, 9, 10)
						}
						func testTracebackArgs6a(a, b, c, d, e, f, g, h, i, j int) int {
							panic("ooh")
						}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.testTracebackArgs6a",
								Args{
									Values: []Arg{
										{Value: 1}, {Value: 2}, {Value: 3}, {Value: 4}, {Value: 5},
										{Value: 6}, {Value: 7}, {Value: 8}, {Value: 9}, {Value: 10},
									},
									Processed: []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"testTracebackArgs6b",
					`func main() {
							testTracebackArgs6b(1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11)
						}
						func testTracebackArgs6b(a, b, c, d, e, f, g, h, i, j, k int) int {
							panic("ooh")
						}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.testTracebackArgs6b",
								Args{
									Values: []Arg{
										{Value: 1}, {Value: 2}, {Value: 3}, {Value: 4}, {Value: 5},
										{Value: 6}, {Value: 7}, {Value: 8}, {Value: 9}, {Value: 10},
									},
									Processed: []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"},
									Elided:    true,
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"testTracebackArgs7a",
					`func main() {
							testTracebackArgs7a([10]int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10})
						}
						func testTracebackArgs7a(a [10]int) int {
							panic("ooh")
						}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.testTracebackArgs7a",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{
										Values: []Arg{
											{Value: 1}, {Value: 2}, {Value: 3}, {Value: 4}, {Value: 5},
											{Value: 6}, {Value: 7}, {Value: 8}, {Value: 9}, {Value: 10},
										},
									}}},
									Processed: []string{"[10]int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"testTracebackArgs7b",
					`func main() {
							testTracebackArgs7b([11]int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11})
						}
						func testTracebackArgs7b(a [11]int) int {
							panic("ooh")
						}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.testTracebackArgs7b",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{
										Values: []Arg{
											{Value: 1}, {Value: 2}, {Value: 3}, {Value: 4}, {Value: 5},
											{Value: 6}, {Value: 7}, {Value: 8}, {Value: 9}, {Value: 10},
										},
										Elided: true,
									}}},
									Processed: []string{"[11]int{0x1, 0x2, 0x3, 0x4, 0x5, 0x6, 0x7, 0x8, 0x9, 0xa, ...}"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"testTracebackArgs7c",
					`func main() {
							testTracebackArgs7c([10]int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, 11)
						}
						func testTracebackArgs7c(a [10]int, b int) int {
							panic("ooh")
						}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.testTracebackArgs7c",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{
										Values: []Arg{
											{Value: 1}, {Value: 2}, {Value: 3}, {Value: 4}, {Value: 5},
											{Value: 6}, {Value: 7}, {Value: 8}, {Value: 9}, {Value: 10},
										},
									}}},
									Processed: []string{"[10]int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}"},
									Elided:    true,
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"testTracebackArgs7d",
					`func main() {
							testTracebackArgs7d([11]int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}, 12)
						}
						func testTracebackArgs7d(a [11]int, b int) int {
							panic("ooh")
						}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.testTracebackArgs7d",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{
										Values: []Arg{
											{Value: 1}, {Value: 2}, {Value: 3}, {Value: 4}, {Value: 5},
											{Value: 6}, {Value: 7}, {Value: 8}, {Value: 9}, {Value: 10},
										},
										Elided: true,
									}}},
									Processed: []string{"[11]int{0x1, 0x2, 0x3, 0x4, 0x5, 0x6, 0x7, 0x8, 0x9, 0xa, ...}"},
									Elided:    true,
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"testTracebackArgs8a",
					`func main() {
							testTracebackArgs8a(testArgsType8a{1, 2, 3, 4, 5, 6, 7, 8, [2]int{9, 10}})
						}
						func testTracebackArgs8a(a testArgsType8a) int {
							panic("ooh")
						}
						type testArgsType8a struct {
							a, b, c, d, e, f, g, h int
							i                      [2]int
						}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.testTracebackArgs8a",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{
										Values: []Arg{
											{Value: 1}, {Value: 2}, {Value: 3}, {Value: 4},
											{Value: 5}, {Value: 6}, {Value: 7}, {Value: 8},
											{IsAggregate: true, Fields: Args{
												Values: []Arg{{Value: 9}, {Value: 10}},
											}},
										},
									}}},
									Processed: []string{"testArgsType8a{1, 2, 3, 4, 5, 6, 7, 8, [2]int{9, 10}}"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"testTracebackArgs8b",
					`func main() {
							testTracebackArgs8b(testArgsType8b{1, 2, 3, 4, 5, 6, 7, 8, [3]int{9, 10, 11}})
						}
						func testTracebackArgs8b(a testArgsType8b) int {
							panic("ooh")
						}
						type testArgsType8b struct {
							a, b, c, d, e, f, g, h int
							i                      [3]int
						}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.testTracebackArgs8b",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{
										Values: []Arg{
											{Value: 1}, {Value: 2}, {Value: 3}, {Value: 4},
											{Value: 5}, {Value: 6}, {Value: 7}, {Value: 8},
											{IsAggregate: true, Fields: Args{
												Values: []Arg{{Value: 9}, {Value: 10}},
												Elided: true,
											}},
										},
									}}},
									Processed: []string{"testArgsType8b{0x1, 0x2, 0x3, 0x4, 0x5, 0x6, 0x7, 0x8, 0x9, 0xa, ...}"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"testTracebackArgs8c",
					`func main() {
							testTracebackArgs8c(testArgsType8c{1, 2, 3, 4, 5, 6, 7, 8, [2]int{9, 10}, 11})
						}
						func testTracebackArgs8c(a testArgsType8c) int {
							panic("ooh")
						}
						type testArgsType8c struct {
							a, b, c, d, e, f, g, h int
							i                      [2]int
							j                      int
						}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.testTracebackArgs8c",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{
										Values: []Arg{
											{Value: 1}, {Value: 2}, {Value: 3}, {Value: 4},
											{Value: 5}, {Value: 6}, {Value: 7}, {Value: 8},
											{IsAggregate: true, Fields: Args{
												Values: []Arg{{Value: 9}, {Value: 10}},
											}},
										},
										Elided: true,
									}}},
									Processed: []string{"testArgsType8c{0x1, 0x2, 0x3, 0x4, 0x5, 0x6, 0x7, 0x8, 0x9, 0xa, ...}"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
				{
					"testTracebackArgs8d",
					`func main() {
							testTracebackArgs8d(testArgsType8d{1, 2, 3, 4, 5, 6, 7, 8, [3]int{9, 10, 11}, 12})
						}
						func testTracebackArgs8d(a testArgsType8d) int {
							panic("ooh")
						}
						type testArgsType8d struct {
							a, b, c, d, e, f, g, h int
							i                      [3]int
							j                      int
						}`,
					allPlatforms,
					Stack{
						Calls: []Call{
							newCallSrc(
								"main.testTracebackArgs8d",
								Args{
									Values: []Arg{{IsAggregate: true, Fields: Args{
										Values: []Arg{
											{Value: 1}, {Value: 2}, {Value: 3}, {Value: 4},
											{Value: 5}, {Value: 6}, {Value: 7}, {Value: 8},
											{IsAggregate: true, Fields: Args{
												Values: []Arg{{Value: 9}, {Value: 10}},
												Elided: true,
											}},
										},
										Elided: true,
									}}},
									Processed: []string{"testArgsType8d{0x1, 0x2, 0x3, 0x4, 0x5, 0x6, 0x7, 0x8, 0x9, 0xa, ...}"},
								},
								"/root/main.go",
								6),
							newCallSrc("main.main", Args{}, "/root/main.go", 3),
						},
					},
				},
			}

			for i, line := range data {
				t.Run(fmt.Sprintf("%d-%s", i, line.name), func(t *testing.T) {
					t.Parallel()
					for _, arch := range line.archBlock {
						if runtime.GOARCH == arch {
							t.Skipf("skipping test on platform %s", arch)
						}
					}
					// Marshal the code a bit to make it nicer. Inject 'package main'.
					lines := append([]string{"package main"}, strings.Split(line.input, "\n")...)
					for j := 2; j < len(lines); j++ {
						// Strip the 5 first tab characters. It's very adhoc but good enough here
						// and makes test failure much more readable.
						if lines[j][:5] != "\t\t\t\t\t" {
							t.Fatal("expected line to start with 5 tab characters")
						}
						lines[j] = lines[j][5:]
					}
					input := strings.Join(lines, "\n")

					// Create one temporary directory by subtest.
					root := t.TempDir()
					main := filepath.Join(root, "main.go")
					if err := os.WriteFile(main, []byte(input), 0o600); err != nil {
						t.Fatalf("failed to write %q: %v", main, err)
					}

					if runtime.GOOS == "windows" {
						root = strings.ReplaceAll(root, pathSeparator, "/")
					}
					const prefix = "/root"
					for j, c := range line.want.Calls {
						if strings.HasPrefix(c.RemoteSrcPath, prefix) {
							line.want.Calls[j].RemoteSrcPath = root + c.RemoteSrcPath[len(prefix):]
						}
						if strings.HasPrefix(c.LocalSrcPath, prefix) {
							line.want.Calls[j].LocalSrcPath = root + c.LocalSrcPath[len(prefix):]
						}
						if strings.HasPrefix(c.DirSrc, "root") {
							line.want.Calls[j].DirSrc = path.Base(root) + c.DirSrc[4:]
						}
					}

					testAugmentCommon(t, getCrash(t, main), line.want)
				})
			}
			// A type declared in another file of the package and in another package
			// of the module.
			t.Run("packages", func(t *testing.T) {
				t.Parallel()
				// The go command resolves the module root through symbolic links and
				// rejects a package directory given through one, as the temporary
				// directory is on macOS.
				root, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				createTree(t, root, map[string]string{
					"go.mod": "module main\n\ngo 1.24\n",
					"main.go": `package main

import (
	"main/other"
	o "main/other"
	y "main/go-other"
)

func f(t T, d other.D, s other.S, r o.D, e y.E) {
	panic("ooh")
}

func main() {
	f(T{1, 2}, 3, other.S{N: 4, Inner: other.Inner{V: 5}}, 6, 7)
}
`,
					"types.go":       "package main\n\ntype T struct {\n\tA int\n\tB U\n}\n\ntype U int8\n",
					"other/other.go": "package other\n\ntype D int\n\ntype S struct {\n\tN int\n\tInner\n}\n",
					"other/types.go": "package other\n\ntype Inner struct{ V uint }\n",
					// The package name differs from the last element of the import path.
					"go-other/e.go": "package other\n\ntype E int\n",
				})
				content := getCrash(t, root+string(filepath.Separator)+".")
				s, _, err := ScanSnapshot(bytes.NewReader(content), &bytes.Buffer{}, defaultOpts())
				if err != nil || s == nil {
					t.Fatalf("parse panic: %v\n%s", err, content)
				}
				if !s.guessPaths() {
					t.Fatal("could not resolve sources")
				}
				if err := s.augment(); err != nil {
					t.Fatalf("analyze sources: %v", err)
				}
				want := []string{"T{1, U(2)}", "D(3)", "S{4, Inner{5}}", "D(6)", "E(7)"}
				if diff := cmp.Diff(want, s.Goroutines[0].Stack.Calls[0].Args.Processed); diff != "" {
					t.Fatalf("decoded arguments (-want +got):\n%s\n%s", diff, content)
				}
			})
			t.Run("linkname", func(t *testing.T) {
				t.Parallel()
				main := filepath.Join(t.TempDir(), "main.go")
				// The runtime declares time.Sleep as timeSleep under a linkname directive.
				const src = `package main

import "time"

func main() {
	go time.Sleep(time.Hour)
	time.Sleep(100 * time.Millisecond)
	panic("ooh")
}
`
				if err := os.WriteFile(main, []byte(src), 0o600); err != nil {
					t.Fatal(err)
				}
				content := getCrash(t, main)
				s, _, err := ScanSnapshot(bytes.NewReader(content), &bytes.Buffer{}, defaultOpts())
				if err != nil || s == nil {
					t.Fatalf("parse panic: %v\n%s", err, content)
				}
				if !s.guessPaths() {
					t.Fatal("could not resolve sources")
				}
				if err := s.augment(); err != nil {
					t.Fatalf("analyze sources: %v", err)
				}
				for _, g := range s.Goroutines {
					if c := g.Stack.Calls[0]; c.Func.Complete == "time.Sleep" {
						if diff := cmp.Diff([]string{"3600000000000"}, c.Args.Processed); diff != "" {
							t.Fatalf("time.Sleep arguments (-want +got):\n%s\n%s", diff, content)
						}
						return
					}
				}
				t.Fatalf("no goroutine in time.Sleep:\n%s", content)
			})
			t.Run("genericMethod", func(t *testing.T) {
				t.Parallel()
				main := filepath.Join(t.TempDir(), "main.go")
				const src = `package main

type sample struct{}

func (s *sample) Fail[T any]() {
	panic("ooh")
}

func main() {
	new(sample).Fail[int]()
}
`
				if err := os.WriteFile(main, []byte(src), 0o600); err != nil {
					t.Fatal(err)
				}
				content := getCrash(t, main)
				s, _, err := ScanSnapshot(bytes.NewReader(content), &bytes.Buffer{}, defaultOpts())
				if err != nil || s == nil {
					t.Fatalf("parse generic method panic: %v\n%s", err, content)
				}
				if !s.guessPaths() {
					t.Fatal("could not resolve generic method source")
				}
				if err := s.augment(); err != nil {
					t.Fatalf("analyze generic method source: %v", err)
				}
				call := s.Goroutines[0].Stack.Calls[0]
				if !strings.HasPrefix(call.Func.Name, "(*sample).Fail[") {
					t.Fatalf("generic method frame lost: %q", call.Func.Name)
				}
				if call.LocalSrcPath != filepath.ToSlash(main) || len(call.Args.Processed) != 1 || !strings.HasPrefix(call.Args.Processed[0], "dict=0x") {
					t.Fatalf("generic method source was not analyzed: %+v", call)
				}
			})
		})
		t.Run("error", func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()

			tree := map[string]string{
				"bad.go":       "bad content",
				"foo.asm":      "; good but ignored",
				"good.go":      "package main",
				"no_access.go": "package main",
			}
			createTree(t, root, tree)

			type dataLine struct {
				name  string
				src   string
				line  int
				args  Args
				errRe string
			}
			// Note: these tests assumes an OS running in English-US locale. That should
			// eventually be fixed, maybe by using regexes?
			msgRe := ".+"
			if runtime.GOOS != "windows" {
				msgRe = "no such file or directory"
			}
			data := []dataLine{
				{
					name:  "assembly is skipped",
					src:   "foo.asm",
					args:  Args{Values: []Arg{{}}},
					errRe: regexp.QuoteMeta(fmt.Sprintf("cannot load non-go file %q", filepath.Join(root, "foo.asm"))),
				},
				{
					name: "assembly is skipped (no arg)",
					src:  "foo.asm",
				},
				{
					name:  "invalid line number",
					src:   "good.go",
					line:  2,
					args:  Args{Values: []Arg{{}}},
					errRe: "line 2 is over line count of 1",
				},
				{
					name: "invalid line number (no arg)",
					src:  "good.go",
					line: 2,
				},
				{
					name:  "missing file",
					src:   "missing.go",
					args:  Args{Values: []Arg{{}}},
					errRe: regexp.QuoteMeta(fmt.Sprintf("open %s: ", filepath.Join(root, "missing.go"))) + msgRe,
				},
				{
					name: "missing file (no arg)",
					src:  "missing.go",
				},
				{
					name: "invalid go code (no arg)",
					src:  "bad.go",
				},
				{
					name: "no I/O access (no arg)",
					src:  "no_access.go",
				},
			}
			data = append(data, dataLine{
				name:  "invalid go code",
				src:   "bad.go",
				args:  Args{Values: []Arg{{}}},
				errRe: regexp.QuoteMeta(fmt.Sprintf("failed to parse %s:1:1: expected 'package', found bad", filepath.Join(root, "bad.go"))),
			})
			if runtime.GOOS != "windows" {
				// Chmod has no effect on Windows.
				compareErr(t, nil, os.Chmod(filepath.Join(root, "no_access.go"), 0))
				data = append(data, dataLine{
					name:  "no I/O access",
					src:   "no_access.go",
					args:  Args{Values: []Arg{{}}},
					errRe: regexp.QuoteMeta(fmt.Sprintf("open %s: permission denied", filepath.Join(root, "no_access.go"))),
				})
			}

			for i, line := range data {
				t.Run(fmt.Sprintf("%d-%s", i, line.name), func(t *testing.T) {
					t.Parallel()
					l := line.line
					if l == 0 {
						l = 1
					}
					s := Snapshot{
						Goroutines: []*Goroutine{
							{Stack: Stack{Calls: []Call{
								{LocalSrcPath: filepath.Join(root, line.src), Args: line.args, Line: l},
							}}},
						}}
					if err := s.augment(); (line.errRe == "") != (err == nil) {
						t.Fatalf("want: %q; got:  %q", line.errRe, err)
					} else if err != nil {
						if m, err2 := regexp.MatchString(line.errRe, err.Error()); err2 != nil {
							t.Fatal(err2)
						} else if !m {
							t.Fatalf("want: %q; got: %q", line.errRe, err)
						}
					}
				})
			}
		})
	})
	t.Run("importDirs", func(t *testing.T) {
		t.Parallel()
		calls := []Call{
			{ImportPath: "main", LocalSrcPath: "/src/m/main.go"},
			{ImportPath: "example.com/m@v1.2.0/sub", LocalSrcPath: "/gopath/pkg/mod/example.com/m@v1.2.0/sub/a.go"},
			{ImportPath: "example.com/n@v1.0.0", LocalSrcPath: "/gopath/pkg/mod/example.com/n@v1.0.0/a.go"},
			{ImportPath: "example.com/n@v1.1.0", LocalSrcPath: "/gopath/pkg/mod/example.com/n@v1.1.0/a.go"},
			{ImportPath: "net/http", LocalSrcPath: "/goroot/src/net/http/server.go"},
			{ImportPath: "net/http", LocalSrcPath: "/goroot/src/net/http/transport.go"},
			{ImportPath: "unknown"},
		}
		// A package that only an ancestor executes.
		ancestors := []Ancestor{{Stack: Stack{Calls: []Call{{ImportPath: "example.com/o@v1.0.0", LocalSrcPath: "/gopath/pkg/mod/example.com/o@v1.0.0/a.go"}}}}}
		s := Snapshot{Goroutines: []*Goroutine{{Stack: Stack{Calls: calls}, Ancestors: ancestors}}}
		want := map[string]string{
			"example.com/m/sub": "/gopath/pkg/mod/example.com/m@v1.2.0/sub",
			"example.com/o":     "/gopath/pkg/mod/example.com/o@v1.0.0",
			// Two versions of a module.
			"example.com/n": "",
			"net/http":      "/goroot/src/net/http",
		}
		if diff := cmp.Diff(want, s.importDirs()); diff != "" {
			t.Fatalf("importDirs (-want +got):\n%s", diff)
		}
	})
	t.Run("ToHTML", func(t *testing.T) {
		t.Parallel()
		t.Run("race", func(t *testing.T) {
			t.Parallel()
			race, err := internaltest.PanicRaceOutputs()
			if err != nil {
				t.Skip(err)
			}
			s, _, err := ScanSnapshot(bytes.NewReader(race["race"]), io.Discard, DefaultOpts())
			if err != nil {
				t.Fatal(err)
			}
			if s.Goroutines == nil {
				t.Fatal("missing context")
			}
			if s.Goroutines[0].RaceAddr == 0 {
				t.Fatal("expected a race")
			}
			if !s.IsRace() {
				t.Fatal("expected a race")
			}
			if err := s.ToHTML(io.Discard, ""); err != nil {
				t.Fatal(err)
			}
		})
		t.Run("creators", func(t *testing.T) {
			t.Parallel()
			buf := bytes.Buffer{}
			if err := getHeadersSnapshot(t).ToHTML(&buf, ""); err != nil {
				t.Fatal(err)
			}
			for _, w := range []string{"</span> in goroutine 3</span>", "</span> in goroutine 1</span>"} {
				if !strings.Contains(buf.String(), w) {
					t.Errorf("HTML misses %q", w)
				}
			}
		})
		t.Run("creator_link", func(t *testing.T) {
			t.Parallel()
			in := "goroutine 6 [IO wait]:\n" +
				"net/http.(*conn).serve(0x1)\n" +
				"\t/goroot/src/net/http/server.go:2100 +0x1\n" +
				"created by net/http.(*Server).Serve in goroutine 1\n" +
				"\t/goroot/src/net/http/server.go:3500 +0x2\n"
			s, _, err := ScanSnapshot(strings.NewReader(in), io.Discard, defaultOpts())
			compareErr(t, io.EOF, err)
			buf := bytes.Buffer{}
			if err := s.ToHTML(&buf, ""); err != nil {
				t.Fatal(err)
			}
			want := `<span class="created">Created by: <span class="call hastooltip"><span class="tooltip">` +
				"SrcPath: /goroot/src/net/http/server.go<br>Func: net/http.(*Server).Serve\n<br>Location: LocationUnknown\n" +
				`</span><a href="file:///goroot/src/net/http/server.go">server.go:3500</a> <span class="FuncLocationUnknown Exported">` +
				"\n" + `<a href="https://pkg.go.dev/net/http#Server.Serve">http.(*Server).Serve</a></span>()` + "\n</span> in goroutine 1</span>"
			if !strings.Contains(buf.String(), want) {
				t.Errorf("HTML misses %q", want)
			}
		})
		t.Run("ancestors", func(t *testing.T) {
			t.Parallel()
			buf := bytes.Buffer{}
			if err := getAncestorsSnapshot(t).ToHTML(&buf, ""); err != nil {
				t.Fatal(err)
			}
			want := []string{
				"Originating from goroutine 8" + ancestorsCreatedBy,
				"Originating from goroutine 1",
				"Originating from goroutine 7" + ancestorsCreatedBy,
				"Originating from goroutine 1",
			}
			got := ancestorSummaries(buf.String())
			if diff := cmp.Diff(want, got); diff != "" {
				t.Fatalf("summary mismatch (-want +got):\n%s", diff)
			}
			// The stack of an ancestor follows its summary; the runtime prints no
			// argument.
			wantStack := "</summary><table class=\"stack\"><tr>\n" +
				"<td>0</td>\n<td>\nmain\n</td>\n<td class=\"hastooltip\">\n" +
				"<span class=\"tooltip\">SrcPath: /gopath/src/github.com/maruel/panicparse/cmd/panic/main.go<br>Func: main.panicGoroutineCreators\n<br>Location: LocationUnknown\n</span>\n" +
				"<a href=\"file:///gopath/src/github.com/maruel/panicparse/cmd/panic/main.go\">main.go:204</a>\n</td>\n" +
				"<td>\n<span class=\"FuncMain Exported\">panicGoroutineCreators</span>(<span class=\"args\"><span>…</span></span>)\n</td>\n" +
				"</tr></table></details>"
			_, last, _ := strings.Cut(buf.String(), "<summary>Originating from goroutine 1")
			last, _, _ = strings.Cut(last, "</details>")
			compareString(t, wantStack, last+"</details>")
		})
		t.Run("cgo", func(t *testing.T) {
			t.Parallel()
			data := []string{
				"goroutine 1 gp=0x1ada84e781e0 m=0 mp=0x5597a0 [syscall]:",
				"non-Go function",
				"\tpc=0x70b641b01d6f",
				"crashC2",
				"\t/src/cgprobe/c.c:89 pc=0x485c3e",
				"runtime.cgocall(0x48584b, 0x1ada84f1be88)",
				"\t/goroot/src/runtime/cgocall.go:167 +0x4b fp=0x1ada84f1be60 sp=0x1ada84f1be28 pc=0x4777ab",
				"",
			}
			s, _, err := ScanSnapshot(strings.NewReader(strings.Join(data, "\n")), io.Discard, defaultOpts())
			if !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			buf := bytes.Buffer{}
			if err := s.ToHTML(&buf, ""); err != nil {
				t.Fatal(err)
			}
			want := "<table class=\"stack\"><tr>\n" +
				"<td>0</td>\n<td>\n\n</td>\n<td class=\"hastooltip\">\n" +
				"<span class=\"tooltip\">SrcPath: <br>Func: \n<br>Location: LocationUnknown\n</span>\n</td>\n" +
				"<td>\n<span class=\"FuncLocationUnknown\">non-Go function</span> pc=0x70b641b01d6f\n</td>\n" +
				"</tr><tr>\n" +
				"<td>1</td>\n<td>\n\n</td>\n<td class=\"hastooltip\">\n" +
				"<span class=\"tooltip\">SrcPath: /src/cgprobe/c.c<br>Func: crashC2\n<br>Location: LocationUnknown\n</span>\n" +
				"<a href=\"file:///src/cgprobe/c.c\">c.c:89</a>\n</td>\n" +
				"<td>\n<span class=\"FuncLocationUnknown\">crashC2</span> pc=0x485c3e\n</td>\n" +
				"</tr><tr>\n" +
				"<td>2</td>\n<td>\n<a href=\"https://pkg.go.dev/runtime\">runtime</a>\n</td>\n<td class=\"hastooltip\">\n" +
				"<span class=\"tooltip\">SrcPath: /goroot/src/runtime/cgocall.go<br>Func: runtime.cgocall\n<br>Location: LocationUnknown\n</span>\n" +
				"<a href=\"file:///goroot/src/runtime/cgocall.go\">cgocall.go:167</a>\n</td>\n" +
				"<td>\n<span class=\"FuncLocationUnknown\"><a href=\"https://pkg.go.dev/runtime\">cgocall</a></span>(<span class=\"args\"><span>0x48584b, 0x1ada84f1be88</span></span>)\n</td>\n" +
				"</tr></table>"
			_, got, _ := strings.Cut(buf.String(), "<table class=\"stack\">")
			got, _, _ = strings.Cut(got, "</table>")
			compareString(t, want, "<table class=\"stack\">"+got+"</table>")
		})
		t.Run("testmain", func(t *testing.T) {
			t.Parallel()
			// go1.27.5 go test with GOTRACEBACK=all; the main of the test binary
			// has no source and no package documentation to link.
			data := []string{
				"goroutine 1 [chan receive]:",
				"testing.(*M).Run(0x2235b9c083c0)",
				"\t/goroot/src/testing/testing.go:2602 +0x6af",
				"main.main()",
				"\t_testmain.go:48 +0x9b",
				"",
			}
			s, _, err := ScanSnapshot(strings.NewReader(strings.Join(data, "\n")), io.Discard, defaultOpts())
			if !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			buf := bytes.Buffer{}
			if err := s.ToHTML(&buf, ""); err != nil {
				t.Fatal(err)
			}
			want := "<table class=\"stack\"><tr>\n" +
				"<td>0</td>\n<td>\n<a href=\"https://pkg.go.dev/testing#M.Run\">testing</a>\n</td>\n<td class=\"hastooltip\">\n" +
				"<span class=\"tooltip\">SrcPath: /goroot/src/testing/testing.go<br>Func: testing.(*M).Run\n<br>Location: LocationUnknown\n</span>\n" +
				"<a href=\"file:///goroot/src/testing/testing.go\">testing.go:2602</a>\n</td>\n" +
				"<td>\n<span class=\"FuncLocationUnknown Exported\"><a href=\"https://pkg.go.dev/testing#M.Run\">(*M).Run</a></span>(<span class=\"args\"><span>0x2235b9c083c0</span></span>)\n</td>\n" +
				"</tr><tr>\n" +
				"<td>1</td>\n<td>\nmain\n</td>\n<td class=\"hastooltip\">\n" +
				"<span class=\"tooltip\">SrcPath: _testmain.go (generated by go test)<br>Func: main.main\n<br>Location: Stdlib\n</span>\n" +
				"_testmain.go:48\n</td>\n" +
				"<td>\n<span class=\"FuncMain Exported\">main</span>(<span class=\"args\"><span></span></span>)\n</td>\n" +
				"</tr></table>"
			_, got, _ := strings.Cut(buf.String(), "<table class=\"stack\">")
			got, _, _ = strings.Cut(got, "</table>")
			compareString(t, want, "<table class=\"stack\">"+got+"</table>")
		})
		t.Run("labels", func(t *testing.T) {
			t.Parallel()
			buf := bytes.Buffer{}
			if err := getHeadersSnapshot(t).ToHTML(&buf, ""); err != nil {
				t.Fatal(err)
			}
			for _, w := range []string{
				`<span class="labels">{a: &#34;&lt;x y&gt;&#34;, b: 1}</span>`,
				`<span class="labels">{a: &#34;&lt;x y&gt;&#34;}</span>`,
			} {
				if !strings.Contains(buf.String(), w) {
					t.Errorf("HTML misses %q", w)
				}
			}
		})
	})
}

func TestGetFiles(t *testing.T) {
	t.Parallel()
	data := []struct {
		name  string
		calls []Call
		want  []string
	}{
		{
			// The main of a test binary has no file to look up. go1.27.5 go test.
			"TestMain",
			[]Call{
				newCall("testing.(*M).Run", Args{}, "/goroot/src/testing/testing.go", 2602),
				newCall("main.main", Args{}, "_testmain.go", 48),
			},
			[]string{"/goroot/src/testing/testing.go"},
		},
		{
			// A //line _testmain.go:1 directive in a package other than main with
			// -gcflags=all=-trimpath=$PWD. go1.24.0.
			"TestMainPackage",
			[]Call{
				newCall("example.com/line/q.F", Args{Elided: true}, "_testmain.go", 1),
				newCall("main.main", Args{}, "main.go", 7),
			},
			[]string{"_testmain.go", "main.go"},
		},
	}
	for _, line := range data {
		t.Run(line.name, func(t *testing.T) {
			t.Parallel()
			g := []*Goroutine{{Stack: Stack{Calls: line.calls}}}
			if diff := cmp.Diff(line.want, getFiles(g)); diff != "" {
				t.Fatalf("files (-want +got):\n%s", diff)
			}
		})
	}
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

func TestGomodCache(t *testing.T) {
	t.Parallel()
	t.Run("isGoModule", func(t *testing.T) {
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
	})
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
	data := internaltest.Recording("linux_amd64", "panicweb")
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

func BenchmarkSnapshot(b *testing.B) {
	b.Run("Aggregate", func(b *testing.B) {
		b.ReportAllocs()
		s, suffix, err := ScanSnapshot(bytes.NewReader(internaltest.Recording("linux_amd64", "panicweb")), io.Discard, defaultOpts())
		if !errors.Is(err, io.EOF) {
			b.Fatal(err)
		}
		if s == nil {
			b.Fatal("missing context")
		}
		if len(suffix) != 0 {
			b.Fatalf("unexpected suffix: %q", string(suffix))
		}
		b.ResetTimer()
		for range b.N {
			buckets := s.Aggregate(AnyPointer).Buckets
			if len(buckets) < 5 {
				b.Fatal("expected more buckets")
			}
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

func testPanicArgsElided(t *testing.T, s *Snapshot, b *bytes.Buffer, suffix []byte, ppDir string) {
	compareString(t, "", string(suffix))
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
						115),
					newCallLocal("main.init.func1", Args{}, pathJoin(ppDir, "main.go"), 919),
					newCallLocal("main.main", Args{}, pathJoin(ppDir, "main.go"), 82),
				},
			},
			ID:    1,
			First: true,
		},
	}
	compareGoroutines(t, want, s.Goroutines)
}

func testPanicArgsStale(t *testing.T, s *Snapshot, b *bytes.Buffer, suffix []byte, ppDir string) {
	compareString(t, "GOTRACEBACK=all\npanic: stale\n\n", b.String())
	compareString(t, "", string(suffix))
	if err := s.augment(); err != nil {
		t.Fatal(err)
	}
	ptr := Arg{IsPtr: true}
	internalGo := pathJoin(ppDir, "internal", "internal.go")
	want := []*Goroutine{
		{
			State: "running",
			CreatedBy: Stack{
				Calls: []Call{newCallLocal("main.init.func2", Args{}, pathJoin(ppDir, "main.go"), 931)},
			},
			Stack: Stack{
				Calls: []Call{
					newCallLocal("github.com/maruel/panicparse/v2/cmd/panic/internal.fail", Args{}, internalGo, 68),
					newCallLocal(
						"github.com/maruel/panicparse/v2/cmd/panic/internal.staleWords",
						Args{
							Values: []Arg{
								agg(ptr64(0x3ff0000000000000, ""), stale(Arg{})),
								agg(stale(Arg{}), ptr64(0xc0800000, "")),
								agg(agg(stale(Arg{}), stale(Arg{})), stale(Arg{}), agg(stale(Arg{}), stale(Arg{}))),
							},
							Processed: []string{
								"complex128{0x3ff0000000000000, 0x0?}",
								"complex64{0x0?, 0xc0800000}",
								"Words{complex64{0x0?, 0x0?}, 0x0?, string(0x0?, len=0x0?)}",
							},
						},
						internalGo,
						62),
					newCallLocal(
						"github.com/maruel/panicparse/v2/cmd/panic/internal.StaleWords",
						Args{
							Values: []Arg{
								agg(stale(ptr), Arg{Value: 4}),
								stale(Arg{}),
								agg(stale(ptr), Arg{Value: 1}, stale(Arg{})),
								agg(ptr, stale(ptr)),
							},
							Processed: []string{
								"string(0x0?, len=4)",
								"0x0?",
								"[]byte(0x0? len=1 cap=0x0?)",
								"any{0x0, 0x0?}",
							},
						},
						internalGo,
						47),
				},
			},
			CreatorID: 1,
			First:     true,
		},
	}
	// The ID depends on the runtime.
	for _, g := range s.Goroutines {
		g.ID = 0
	}
	compareGoroutinesAnyPtr(t, want, s.Goroutines)
}

func testPanicGoroutineAncestors(t *testing.T, s *Snapshot, _ *bytes.Buffer, suffix []byte, ppDir string) {
	compareString(t, "", string(suffix))
	if got := len(s.Goroutines); got != 7 {
		t.Fatalf("want 7 goroutines, got %d", got)
	}
	// The runtime records an ancestor when it creates a goroutine, so they do
	// not depend on scheduling, unlike the stacks of the goroutines.
	mainGo := pathJoin(ppDir, "main.go")
	root := Ancestor{
		Stack: Stack{
			Calls: []Call{
				newCallLocal("main.panicGoroutineCreators", Args{Elided: true}, mainGo, 319),
				newCallLocal("main.panicGoroutineAncestors", Args{Elided: true}, mainGo, 311),
				newCallLocal("main.main", Args{Elided: true}, mainGo, 83),
			},
		},
	}
	parent := Ancestor{
		Stack: Stack{
			Calls: []Call{
				newCallLocal("main.spawnSleepers", Args{Elided: true}, mainGo, 333),
				newCallLocal("main.panicGoroutineCreators.func1", Args{Elided: true}, mainGo, 321),
			},
		},
		CreatedBy: Stack{
			Calls: []Call{newCallLocal("main.panicGoroutineCreators", Args{}, mainGo, 319)},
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

func testPanicGoroutineCreators(t *testing.T, s *Snapshot, _ *bytes.Buffer, suffix []byte, _ string) {
	compareString(t, "", string(suffix))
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

func testPanicGoroutineLabels(t *testing.T, s *Snapshot, _ *bytes.Buffer, suffix []byte, _ string) {
	compareString(t, "", string(suffix))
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

func testPanicMismatched(t *testing.T, s *Snapshot, b *bytes.Buffer, suffix []byte, ppDir string) {
	compareString(t, "", string(suffix))
	if s.RemoteGOROOT != "" {
		t.Fatalf("RemoteGOROOT is %q", s.RemoteGOROOT)
	}
	if b.String() != "GOTRACEBACK=all\npanic: 42\n\n" {
		t.Fatalf("output: %q", b.String())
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
						"github.com/maruel/panicparse/v2/cmd/panic/internal/incorrect.Panic",
						Args{},
						pathJoin(ppDir, "internal", "incorrect", "correct.go"),
						11),
					newCallLocal("main.init.func13", Args{}, pathJoin(ppDir, "main.go"), 1067),
					newCallLocal("main.main", Args{}, pathJoin(ppDir, "main.go"), 82),
				},
			},
			ID:    1,
			First: true,
		},
	}
	compareGoroutines(t, want, s.Goroutines)
}

func testPanicRace(t *testing.T, s *Snapshot, b *bytes.Buffer, suffix []byte, ppDir string) {
	compareString(t, "", string(suffix))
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
						212,
					),
					newCallLocal(
						"main.main",
						Args{},
						pathJoin(ppDir, "main.go"),
						82,
					),
				},
			},
			Stack: Stack{
				Calls: []Call{
					newCallLocal(
						"main.panicDoRaceRead",
						Args{},
						pathJoin(ppDir, "main.go"),
						174),
					newCallLocal(
						"main.panicRace.func2",
						Args{},
						pathJoin(ppDir, "main.go"),
						214),
				},
			},
			RaceAddr: pointer,
			ID:       1,
			First:    true,
		},
		{
			State: "running",
			CreatedBy: Stack{
				Calls: []Call{
					newCallLocal(
						"main.panicRace",
						Args{},
						pathJoin(ppDir, "main.go"),
						207,
					),
					newCallLocal(
						"main.main",
						Args{},
						pathJoin(ppDir, "main.go"),
						82,
					),
				},
			},
			Stack: Stack{
				Calls: []Call{
					newCallLocal(
						"main.panicDoRaceWrite",
						Args{},
						pathJoin(ppDir, "main.go"),
						170),
					newCallLocal(
						"main.panicRace.func1",
						Args{},
						pathJoin(ppDir, "main.go"),
						208),
				},
			},
			RaceWrite: true,
			RaceAddr:  pointer,
			ID:        2,
		},
	}
	// The IDs depend on the runtime and the address on the binary.
	for i, g := range s.Goroutines {
		g.ID = i + 1
		if g.RaceAddr != 0 {
			g.RaceAddr = pointer
		}
	}
	compareGoroutines(t, want, s.Goroutines)
}

func testPanicRaceMain(t *testing.T, s *Snapshot, b *bytes.Buffer, suffix []byte, ppDir string) {
	compareString(t, "GOTRACEBACK=all\n", b.String())
	// The second report follows the first one.
	prefix := bytes.Buffer{}
	s2, suffix, err := ScanSnapshot(bytes.NewReader(suffix), &prefix, defaultOpts())
	if err != nil {
		t.Fatal(err)
	}
	if !s2.guessPaths() {
		t.Fatal("expected GuessPaths to work")
	}
	compareString(t, "", prefix.String())
	compareString(t, "Found 2 data race(s)\n", string(suffix))
	mainGo := pathJoin(ppDir, "main.go")
	main := newCallLocal("main.main", Args{}, mainGo, 82)
	want := [][]*Goroutine{
		{
			{
				State: "running",
				CreatedBy: Stack{
					Calls: []Call{newCallLocal("main.panicRaceMain", Args{}, mainGo, 230), main},
				},
				Stack: Stack{
					Calls: []Call{
						newCallLocal("main.panicDoRaceRead", Args{}, mainGo, 174),
						newCallLocal("main.panicRaceMain.func1", Args{}, mainGo, 232),
					},
				},
				RaceAddr: pointer,
				First:    true,
			},
			{
				Stack: Stack{
					Calls: []Call{
						newCallLocal("main.panicDoRaceWrite", Args{}, mainGo, 170),
						newCallLocal("main.panicRaceMain", Args{}, mainGo, 235),
						main,
					},
				},
				RaceWrite: true,
				RaceAddr:  pointer,
				ID:        1,
			},
		},
		{
			{
				Stack: Stack{
					Calls: []Call{
						newCallLocal("main.panicDoRaceRead", Args{}, mainGo, 174),
						newCallLocal("main.panicRaceMain", Args{}, mainGo, 246),
						main,
					},
				},
				RaceAddr: pointer,
				ID:       1,
				First:    true,
			},
			{
				State: "running",
				CreatedBy: Stack{
					Calls: []Call{newCallLocal("main.panicRaceMain", Args{}, mainGo, 240), main},
				},
				Stack: Stack{
					Calls: []Call{
						newCallLocal("main.panicDoRaceWrite", Args{}, mainGo, 170),
						newCallLocal("main.panicRaceMain.func2", Args{}, mainGo, 241),
					},
				},
				RaceWrite: true,
				RaceAddr:  pointer,
			},
		},
	}
	for i, got := range [][]*Goroutine{s.Goroutines, s2.Goroutines} {
		// The race detector names the goroutine with ID 1 the main goroutine. The
		// IDs of the others depend on the runtime and the address on the binary.
		for _, g := range got {
			if g.ID != 1 {
				g.ID = 0
			}
			g.RaceAddr = pointer
		}
		compareGoroutines(t, want[i], got)
	}
}

func testPanicRaceUnnamedStruct(t *testing.T, s *Snapshot, b *bytes.Buffer, suffix []byte, ppDir string) {
	compareString(t, "GOTRACEBACK=all\n", b.String())
	compareString(t, "", string(suffix))
	mainGo := pathJoin(ppDir, "main.go")
	main := newCallLocal("main.main", Args{}, mainGo, 82)
	// newCall parses the name with the code under test, so it is spelled out.
	gen := newCallLocal(`github.com/maruel/panicparse/v2/cmd/panic/internal.Gen[go.shape.struct { X int "fmt:\"%02d\"" }]`, Args{}, pathJoin(ppDir, "internal", "internal.go"), 30)
	gen.Func = Func{
		Complete:   `github.com/maruel/panicparse/v2/cmd/panic/internal.Gen[go.shape.struct { X int "fmt:\"%02d\"" }]`,
		ImportPath: "github.com/maruel/panicparse/v2/cmd/panic/internal",
		DirName:    "internal",
		Name:       `Gen[go.shape.struct { X int "fmt:\"%02d\"" }]`,
		IsExported: true,
	}
	m := newCallLocal("github.com/maruel/panicparse/v2/cmd/panic/internal.(*T).M", Args{}, pathJoin(ppDir, "internal", "internal.go"), 20)
	wrapper := newCall(unnamedStructM.Complete, Args{}, "<autogenerated>", 1)
	wrapper.Func = unnamedStructM
	callM := newCallLocal("main.callM", Args{}, mainGo, 262)
	want := []*Goroutine{
		{
			State: "running",
			CreatedBy: Stack{
				Calls: []Call{newCallLocal("main.panicRaceUnnamedStruct", Args{}, mainGo, 293), main},
			},
			Stack: Stack{
				Calls: []Call{gen, m, wrapper, callM, newCallLocal("main.panicRaceUnnamedStruct.func2", Args{}, mainGo, 295)},
			},
			RaceAddr: pointer,
			ID:       1,
			First:    true,
		},
		{
			State: "running",
			CreatedBy: Stack{
				Calls: []Call{newCallLocal("main.panicRaceUnnamedStruct", Args{}, mainGo, 288), main},
			},
			Stack: Stack{
				Calls: []Call{gen, m, wrapper, callM, newCallLocal("main.panicRaceUnnamedStruct.func1", Args{}, mainGo, 289)},
			},
			RaceWrite: true,
			RaceAddr:  pointer,
			ID:        2,
		},
	}
	// The IDs depend on the runtime and the address on the binary.
	for i, g := range s.Goroutines {
		g.ID = i + 1
		g.RaceAddr = pointer
	}
	compareGoroutines(t, want, s.Goroutines)
}

// testPanicSigquit checks the dump of "sigquit". Live, with
// GOTRACEBACK=all, the thread of the main goroutine prints every goroutine,
// then its registers; only the frames of the main package are compared, since
// the others depend on the architecture. Recorded, with GOTRACEBACK=crash,
// each other thread then prints its registers, the relay lines and the
// goroutine that it runs, which replaces the earlier print of that goroutine.
func testPanicSigquit(t *testing.T, s *Snapshot, b *bytes.Buffer, suffix []byte, _ string) {
	crash := strings.HasPrefix(b.String(), "GOTRACEBACK=crash\n")
	// One line per goroutine and per call.
	var got []string
	for _, g := range s.Goroutines {
		h := fmt.Sprintf("%d [%s] locked=%t first=%t", g.ID, g.State, g.Locked, g.First)
		if g.CreatorID != 0 {
			h += fmt.Sprintf(" creator=%d", g.CreatorID)
		}
		got = append(got, h)
		for i := range g.Stack.Calls {
			c := &g.Stack.Calls[i]
			if crash {
				got = append(got, fmt.Sprintf("  %s(%s) %s:%d", c.Func.Complete, c.Args.hostIndependentText(), c.RelSrcPath, c.Line))
			} else if strings.HasPrefix(c.Func.Complete, "main.") {
				got = append(got, fmt.Sprintf("  %s %s:%d", c.Func.Complete, c.RelSrcPath, c.Line))
			}
		}
		for i := range g.CreatedBy.Calls {
			if c := &g.CreatedBy.Calls[i]; crash || strings.HasPrefix(c.Func.Complete, "main.") {
				got = append(got, fmt.Sprintf("  created by %s %s:%d", c.Func.Complete, c.RelSrcPath, c.Line))
			}
		}
	}
	if !crash {
		if !regexp.MustCompile(`^GOTRACEBACK=all\nSIGQUIT: quit\nPC=0x[0-9a-f]+ m=\d+ sigcode=\d+\n\n$`).MatchString(b.String()) {
			t.Fatalf("output: %q", b.String())
		}
		if len(suffix) == 0 {
			t.Fatal("no registers")
		}
		for l := range bytes.Lines(suffix) {
			if !reRegisters.Match(bytes.TrimSuffix(l, []byte("\n"))) {
				t.Fatalf("suffix line %q is not a register", l)
			}
		}
		want := []string{
			"1 [running] locked=false first=true",
			"  main.panicSigquit cmd/panic/main_linux.go:63",
			"  main.main cmd/panic/main.go:82",
			"2 [force gc (idle)] locked=false first=false creator=1",
			"3 [GC sweep wait] locked=false first=false creator=1",
			"4 [GC scavenge wait] locked=false first=false creator=1",
			"5 [GOMAXPROCS updater (idle)] locked=false first=false creator=1",
			"6 [finalizer wait] locked=false first=false creator=1",
			"7 [syscall] locked=false first=false creator=1",
			"  main.readBlocked cmd/panic/main_linux.go:72",
			"  main.panicSigquit.gowrap1 cmd/panic/main_linux.go:49",
			"  created by main.panicSigquit cmd/panic/main_linux.go:49",
			"8 [running] locked=false first=false creator=1",
			"  created by main.panicSigquit cmd/panic/main_linux.go:59",
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("goroutines (-want +got):\n%s", diff)
		}
		return
	}
	// The number of the thread depends on the threads that the runtime started
	// before the scenario.
	if !regexp.MustCompile(`^GOTRACEBACK=crash\nSIGQUIT: quit\nPC=0x40dece m=\d+ sigcode=18446744073709551610\n\n$`).MatchString(b.String()) {
		t.Fatalf("output: %q", b.String())
	}
	// The registers of the last thread, which capture.sh made generic.
	compareString(t, "rax    0x0\nrbx    0x0\nrcx    0x0\nrdx    0x0\nrdi    0x0\nrsi    0x0\nrbp    0x0\nrsp    0x0\n"+
		"r8     0x0\nr9     0x0\nr10    0x0\nr11    0x0\nr12    0x0\nr13    0x0\nr14    0x0\nr15    0x0\n"+
		"rip    0x0\nrflags 0x0\ncs     0x0\nfs     0x0\ngs     0x0\n", string(suffix))
	want := []string{
		"1 [running] locked=false first=true",
		"  internal/runtime/syscall/linux.Syscall6() internal/runtime/syscall/linux/asm_linux_amd64.s:36",
		"  syscall.RawSyscall6(0x0?, 0x0?, 0x0?, 0x0?, 0x0?, 0x0?, 0x0?) syscall/syscall_linux.go:65",
		"  syscall.RawSyscall(0x0?, 0x0?, 0x0?, 0x0?) syscall/syscall_linux.go:56",
		"  syscall.Tgkill(0x0?, 0x0?, 0x0?) syscall/zsyscall_linux_amd64.go:894",
		"  main.panicSigquit() cmd/panic/main_linux.go:63",
		"  main.main() cmd/panic/main.go:82",
		"  runtime.main() runtime/proc.go:302",
		"  runtime.goexit({}) runtime/asm_amd64.s:1264",
		"2 [force gc (idle)] locked=false first=false creator=1",
		"  runtime.gopark(0x0?, 0x0?, 0x0?, 0x0?, 0x0?) runtime/proc.go:474",
		"  runtime.goparkunlock(...) runtime/proc.go:480",
		"  runtime.forcegchelper() runtime/proc.go:387",
		"  runtime.goexit({}) runtime/asm_amd64.s:1264",
		"  created by runtime.init.7 runtime/proc.go:375",
		"3 [GC sweep wait] locked=false first=false creator=1",
		"  runtime.gopark(0x0?, 0x0?, 0x0?, 0x0?, 0x0?) runtime/proc.go:474",
		"  runtime.goparkunlock(...) runtime/proc.go:480",
		"  runtime.bgsweep(0xc00003c000) runtime/mgcsweep.go:279",
		"  runtime.gcenable.gowrap1() runtime/mgc.go:214",
		"  runtime.goexit({}) runtime/asm_amd64.s:1264",
		"  created by runtime.gcenable runtime/mgc.go:214",
		"4 [GC scavenge wait] locked=false first=false creator=1",
		"  runtime.gopark(0x0?, 0x0?, 0x0?, 0x0?, 0x0?) runtime/proc.go:474",
		"  runtime.goparkunlock(...) runtime/proc.go:480",
		"  runtime.(*scavengerState).park(0x604860) runtime/mgcscavenge.go:425",
		"  runtime.bgscavenge(0xc00003c000) runtime/mgcscavenge.go:653",
		"  runtime.gcenable.gowrap2() runtime/mgc.go:215",
		"  runtime.goexit({}) runtime/asm_amd64.s:1264",
		"  created by runtime.gcenable runtime/mgc.go:215",
		"5 [GOMAXPROCS updater (idle)] locked=false first=false creator=1",
		"  runtime.gopark(0x0?, 0x0?, 0x0?, 0x0?, 0x0?) runtime/proc.go:474",
		"  runtime.goparkunlock(...) runtime/proc.go:480",
		"  runtime.updateMaxProcsGoroutine() runtime/proc.go:7146",
		"  runtime.goexit({}) runtime/asm_amd64.s:1264",
		"  created by runtime.defaultGOMAXPROCSUpdateEnable runtime/proc.go:7134",
		"6 [finalizer wait] locked=false first=false creator=1",
		"  runtime.gopark(0x0?, 0x0?, 0x0?, 0x0?, 0x0?) runtime/proc.go:474",
		"  runtime.runFinalizers() runtime/mfinal.go:210",
		"  runtime.goexit({}) runtime/asm_amd64.s:1264",
		"  created by runtime.createfing runtime/mfinal.go:172",
		"7 [syscall] locked=false first=false creator=1",
		"  syscall.Syscall(0x0, 0x4, 0xc000030f57, 0x1) syscall/syscall_linux.go:74",
		"  syscall.read(0x0?, {0x0?, 0x0?, 0x0?}) syscall/zsyscall_linux_amd64.go:736",
		"  syscall.Read(0x0?, {0x0?, 0x0?, 0x0?}) syscall/syscall_unix.go:183",
		"  main.readBlocked(0x4, 0xc000016060) cmd/panic/main_linux.go:72",
		"  main.panicSigquit.gowrap1() cmd/panic/main_linux.go:49",
		"  runtime.goexit({}) runtime/asm_amd64.s:1264",
		"  created by main.panicSigquit cmd/panic/main_linux.go:49",
		"0 [idle] locked=false first=false",
		"  runtime.futex(0x606180, 0x80, 0x0, 0xc000021ea0, 0x0, 0x0) runtime/sys_linux_amd64.s:576",
		"  runtime.futexsleep(0x0?, 0x0?, 0x0?) runtime/os_linux.go:79",
		"  runtime.notetsleep_internal(0x606180, 0xdf8475800) runtime/lock_futex.go:89",
		"  runtime.notetsleep(0x0?, 0x0?) runtime/lock_futex.go:112",
		"  runtime.sysmon() runtime/proc.go:6593",
		"  runtime.mstart1() runtime/proc.go:1948",
		"  runtime.mstart0() runtime/proc.go:1901",
		"  runtime.mstart() runtime/asm_amd64.s:393",
		"8 [running] locked=false first=false creator=1",
		"  internal/runtime/syscall/linux.Syscall6() internal/runtime/syscall/linux/asm_linux_amd64.s:35",
		"  syscall.RawSyscall6(0x0?, 0x0?, 0x0?, 0x0?, 0x0?, 0x0?, 0x0?) syscall/syscall_linux.go:65",
		"  syscall.RawSyscall(0x0?, 0x0?, 0x0?, 0x0?) syscall/syscall_linux.go:56",
		"  main.readRunning(0x4, 0xc000016068) cmd/panic/main_linux.go:81",
		"  main.panicSigquit.gowrap2() cmd/panic/main_linux.go:59",
		"  runtime.goexit({}) runtime/asm_amd64.s:1264",
		"  created by main.panicSigquit cmd/panic/main_linux.go:59",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("goroutines (-want +got):\n%s", diff)
	}
}

// hostIndependentText returns the words of a as the runtime prints them,
// which do not depend on the word size of the host, unlike the names of
// pointers.
func (a *Args) hostIndependentText() string {
	v := make([]string, 0, len(a.Values)+1)
	for i := range a.Values {
		w := &a.Values[i]
		switch {
		case w.IsAggregate:
			v = append(v, "{"+w.Fields.hostIndependentText()+"}")
		case w.IsInaccurate:
			v = append(v, fmt.Sprintf("0x%x?", w.Value))
		default:
			v = append(v, fmt.Sprintf("0x%x", w.Value))
		}
	}
	if a.Elided {
		v = append(v, "...")
	}
	return strings.Join(v, ", ")
}

// panicImportPath is the directory of cmd/panic that a -trimpath build prints.
const panicImportPath = "github.com/maruel/panicparse/v2/cmd/panic"

// testPanicStdlibAndModule checks the location and the links of a frame of
// the module cache, of the standard library and of the main module. A
// -trimpath build prints the same frames with source paths that start with the
// import path instead of a local directory. Such a path names the file of the
// standard library in the local GOROOT, and the file of a module when the
// module cache of the first GOPATH holds it, where the go command places it by
// default. A file of the main module has no local path.
func testPanicStdlibAndModule(t *testing.T, s *Snapshot, b *bytes.Buffer, suffix []byte, ppDir string) {
	compareString(t, "", string(suffix))
	if !reNilDerefPrefix.MatchString(b.String()) {
		t.Fatalf("output: %q", b.String())
	}
	const modFile = "github.com/mattn/go-colorable@v0.1.16/noncolorable.go"
	const stdFile = "bytes/reader.go"
	modLocal := pathJoin(gopath, "pkg/mod", modFile)
	stdLocal := pathJoin(goroot, "src", stdFile)
	mainGo := pathJoin(ppDir, "main.go")
	modRemote, stdRemote := modFile, stdFile
	// Location, RelSrcPath, LocalSrcPath, ImportPath and the links of main.go.
	mainLoc := []string{"LocationUnknown", "", "", "main", "", ""}
	if ppDir != panicImportPath {
		modRemote, stdRemote = modLocal, stdLocal
		mainLoc = []string{"GoMod", "cmd/panic/main.go", mainGo, panicImportPath, "file:///" + strings.TrimPrefix(mainGo, "/"), "https://pkg.go.dev/" + panicImportPath}
	} else if !isFile(modLocal) {
		modLocal = ""
	}
	want := [][]string{
		{
			"github.com/mattn/go-colorable.(*NonColorable).Write", modRemote, "23",
			"GoPkg", modFile, modLocal, "github.com/mattn/go-colorable@v0.1.16",
			"https://github.com/mattn/go-colorable/blob/v0.1.16/noncolorable.go#L23",
			"https://pkg.go.dev/github.com/mattn/go-colorable@v0.1.16#NonColorable.Write",
		},
		{
			"bytes.(*Reader).WriteTo", stdRemote, "143",
			"Stdlib", stdFile, stdLocal, "bytes",
			"https://github.com/golang/go/blob/" + url.QueryEscape(runtime.Version()) + "/src/bytes/reader.go#L143",
			"https://pkg.go.dev/bytes#Reader.WriteTo",
		},
		append([]string{"main.init.func20", mainGo, "1153"}, mainLoc...),
		append([]string{"main.main", mainGo, "82"}, mainLoc...),
	}
	var got [][]string
	for _, g := range s.Goroutines {
		for i := range g.Stack.Calls {
			c := &g.Stack.Calls[i]
			got = append(got, []string{
				c.Func.Complete, c.RemoteSrcPath, strconv.Itoa(c.Line),
				c.Location.String(), c.RelSrcPath, c.LocalSrcPath, c.ImportPath,
				string(c.srcURL()), string(c.pkgURL()),
			})
		}
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("calls (-want +got):\n%s", diff)
	}
}

func testPanicStr(t *testing.T, s *Snapshot, b *bytes.Buffer, suffix []byte, ppDir string) {
	compareString(t, "", string(suffix))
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
							Values: []Arg{{IsPtr: true}, {Value: 4}},
						}}}},
						pathJoin(ppDir, "main.go"),
						107),
					newCallLocal("main.init.func22", Args{}, pathJoin(ppDir, "main.go"), 1172),
					newCallLocal("main.main", Args{}, pathJoin(ppDir, "main.go"), 82),
				},
			},
			ID:    1,
			First: true,
		},
	}
	compareGoroutinesAnyPtr(t, want, s.Goroutines)
}

func testPanicUnnamedStruct(t *testing.T, s *Snapshot, b *bytes.Buffer, suffix []byte, ppDir string) {
	compareString(t, "", string(suffix))
	// The signal line depends on the platform.
	if !reNilDerefPrefix.MatchString(b.String()) {
		t.Fatalf("output: %q", b.String())
	}
	mainGo := pathJoin(ppDir, "main.go")
	// The runtime prints the wrapper since it faults.
	wrapper := newCall(unnamedStructM.Complete, Args{Values: []Arg{{}}}, "<autogenerated>", 1)
	wrapper.Func = unnamedStructM
	want := []*Goroutine{
		{
			State: "running",
			Stack: Stack{
				Calls: []Call{
					wrapper,
					newCallLocal(
						"main.callM",
						Args{Values: []Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{IsPtr: true}, {}}}}}},
						mainGo,
						262),
					newCallLocal("main.init.func23", Args{}, mainGo, 1180),
					newCallLocal("main.main", Args{}, mainGo, 82),
				},
			},
			ID:    1,
			First: true,
		},
	}
	compareGoroutinesAnyPtr(t, want, s.Goroutines)
}

func testPanicUTF8(t *testing.T, s *Snapshot, b *bytes.Buffer, suffix []byte, ppDir string) {
	compareString(t, "", string(suffix))
	if s.RemoteGOROOT != "" {
		t.Fatalf("RemoteGOROOT is %q", s.RemoteGOROOT)
	}
	if b.String() != "GOTRACEBACK=all\npanic: 42\n\n" {
		t.Fatalf("output: %q", b.String())
	}
	// The register ABI prints the spilled receiver as inaccurate; the stack ABI
	// prints the pointer.
	recv := Arg{Value: 1, IsInaccurate: true}
	if !regabiArgs() {
		recv = Arg{IsPtr: true}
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
						"github.com/maruel/panicparse/v2/cmd/panic/internal/utf8.(*Strùct).Pànic",
						Args{Values: []Arg{recv}},
						// See the UTF8 case of TestCall in stack_test.go for exercising the
						// methods on Call in this situation.
						pathJoin(ppDir, "internal", "utf8", "utf8.go"),
						17),
					newCallLocal("main.init.func24", Args{}, pathJoin(ppDir, "main.go"), 1188),
					newCallLocal("main.main", Args{}, pathJoin(ppDir, "main.go"), 82),
				},
			},
			ID:    1,
			First: true,
		},
	}
	compareGoroutinesAnyPtr(t, want, s.Goroutines)
}

// reNilDerefPrefix matches the text before the goroutines of a nil pointer
// dereference of cmd/panic.
var reNilDerefPrefix = regexp.MustCompile(`^GOTRACEBACK=all\npanic: runtime error: invalid memory address or nil pointer dereference\n\[signal [^\n]*\]\n\n$`)

// unnamedStructM is the method M of the unnamed struct of cmd/panic, a wrapper
// that the compiler generates. It is spelled out since newCall parses the name
// with the code under test.
var unnamedStructM = Func{
	Complete:   `go:(*struct { github.com/maruel/panicparse/v2/cmd/panic/internal.T "fmt:\"%02d\"" }).M`,
	ImportPath: "go:",
	DirName:    "go:",
	Name:       `(*struct { github.com/maruel/panicparse/v2/cmd/panic/internal.T "fmt:\"%02d\"" }).M`,
	IsExported: true,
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
func identifyPanicwebSignature(t *testing.T, b *Bucket, pwebDir string) panicwebSignatureType {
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
					newCallLocal("main.main", Args{}, pathJoin(pwebDir, "main.go"), 155),
				},
			},
		}
		if diff := cmp.Diff(want, b.Signature); diff != "" {
			t.Fatalf("Signature mismatch (-want +got):\n%s", diff)
		}
		return pstMain
	}

	// We should find exactly 10 sleeping routines in the URL1Handler handler
	// signature and 3 in URL2Handler.
	if s := b.Stack.Calls[0].Func.Name; s == "URL1Handler" || s == "URL2Handler" {
		if b.State != "chan receive" {
			t.Fatalf("suspicious: %#v", b)
			return pstUnknown
		}
		if b.Stack.Calls[0].ImportPath != "github.com/maruel/panicparse/v2/cmd/panicweb/internal" {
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
	if b.CreatedBy.Calls[0].ImportPath == "github.com/maruel/panicparse/v2/cmd/panicweb/internal" && b.CreatedBy.Calls[0].Func.Name == "GetAsync" {
		// TODO(maruel): More checks.
		return pstClient
	}

	// Now find the two goroutine started by main.
	if b.CreatedBy.Calls[0].ImportPath == "github.com/maruel/panicparse/v2/cmd/panicweb" && b.CreatedBy.Calls[0].Func.ImportPath == "main" && b.CreatedBy.Calls[0].Func.Name == "main" {
		if b.State == "IO wait" {
			return pstServe
		}
		if b.State == "chan receive" {
			// Warning: This is brittle and will fail whenever go-colorable is
			// updated so only check the string minimum here.
			if !b.Locked {
				t.Fatal("expected Locked")
			}
			// This is a change detector on cmd/panicweb/main.go.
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
						newCallLocal("main.main", Args{}, pathJoin(pwebDir, "main.go"), 138),
					},
				}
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
			sysHangLine := 14
			const prefix = "golang.org/x/sys@"
			if runtime.GOOS == "windows" {
				// SleepEx is preceded by syscall.syscalln and syscall.SyscallN.
				callIdx = 2
				importPath = "golang.org/x/sys/windows"
				fn = "SleepEx"
				mainOS = "main_windows.go"
				sysHangLine = 15
			}
			if b.Stack.Calls[callIdx].Func.ImportPath != importPath || b.Stack.Calls[callIdx].Func.Name != fn {
				t.Fatalf("expected %q & %q, got %#v", importPath, fn, b.Stack.Calls[callIdx].Func)
			}
			if !strings.HasPrefix(b.Stack.Calls[callIdx].RelSrcPath, prefix) {
				t.Fatalf("expected %q, got %q", prefix, b.Stack.Calls[callIdx].RelSrcPath)
			}
			// Assert that it's using v0.1.0 format.
			ver, _, _ := strings.Cut(b.Stack.Calls[callIdx].RelSrcPath[len(prefix):], "/")
			if !regexp.MustCompile(`^v\d+\.\d+\.\d+$`).MatchString(ver) {
				t.Fatalf("unexpected version string %q", ver)
			}
			{
				want := []Call{
					newCallLocal("main.sysHang", Args{}, pathJoin(pwebDir, mainOS), sysHangLine),
					newCallLocal(
						"main.main.func3",
						Args{},
						pathJoin(pwebDir, "main.go"),
						140),
				}
				if diff := cmp.Diff(want, b.Stack.Calls[callIdx+1:]); diff != "" {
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

// goarchList is a list of GOARCH values.
type goarchList []string

var allPlatforms goarchList

const pointer uint64 = 0x2fffffff

// testAugmentCommon compares the first goroutine of the snapshot in content to
// want, where an expected pointer without a value matches any address.
func testAugmentCommon(t *testing.T, content []byte, want Stack) {
	// Analyze it.
	prefix := bytes.Buffer{}
	s, suffix, err := ScanSnapshot(bytes.NewBuffer(content), &prefix, defaultOpts())
	if err != nil {
		t.Fatalf("failed to parse input: %v", err)
	}
	if got := prefix.String(); got != "panic: ooh\n\n" {
		t.Fatalf("Unexpected panic output:\n%#v", got)
	}
	compareString(t, "exit status 2\n", string(suffix))
	if !s.guessPaths() {
		t.Error("expected success")
	}

	if err := s.augment(); err != nil {
		t.Errorf("augment() returned %v", err)
	}
	got := s.Goroutines[0].Stack
	zapAnyPtr(&want, &got)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Logf("Different (-want +got):\n%s", diff)
		t.Logf("Output:\n%s", content)
		t.FailNow()
	}
}

func overrideEnv(env []string, key, value string) []string {
	prefix := key + "="
	for i, e := range env {
		if strings.HasPrefix(e, prefix) {
			env[i] = prefix + value
			return env
		}
	}
	return append(env, prefix+value)
}

// getCrash returns the output of "go run main", a file or a package directory,
// built without optimization (-N) or inlining (-l) so that each frame prints
// its arguments, run in the directory of main.
func getCrash(t *testing.T, main string) []byte {
	cmd := exec.CommandContext(t.Context(), "go", "run", "-gcflags", "-N -l", main)
	cmd.Dir = filepath.Dir(main)
	cmd.Env = overrideEnv(os.Environ(), "GOTRACEBACK", "all")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("expected error since this is supposed to crash")
	}
	return out
}

func compareBuckets(t *testing.T, want, got []*Bucket) {
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("Bucket mismatch (-want +got):\n%s", diff)
	}
}

// getHeadersSnapshot returns two goroutines created by one function from
// goroutines 3 and 1, sharing one of their labels.
func getHeadersSnapshot(t *testing.T) *Snapshot {
	data := []string{
		"goroutine 6 [chan receive] {a: \"<x y>\", b: 1}:",
		"main.mainImpl.func1()",
		"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:72 +0x49",
		"created by main.mainImpl in goroutine 3",
		"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:74 +0xeb",
		"",
		"goroutine 7 [chan receive] {a: \"<x y>\"}:",
		"main.mainImpl.func1()",
		"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:72 +0x49",
		"created by main.mainImpl in goroutine 1",
		"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:74 +0xeb",
		"",
	}
	s, _, err := ScanSnapshot(strings.NewReader(strings.Join(data, "\n")), io.Discard, defaultOpts())
	if !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	return s
}

// ancestorsCreatedBy is the HTML of the creator of goroutines 8 and 7 of
// getAncestorsSnapshot.
const ancestorsCreatedBy = ` <span class="created">Created by: <span class="call hastooltip"><span class="tooltip">` +
	"SrcPath: /gopath/src/github.com/maruel/panicparse/cmd/panic/main.go<br>Func: main.panicGoroutineCreators\n<br>Location: LocationUnknown\n" +
	`</span><a href="file:///gopath/src/github.com/maruel/panicparse/cmd/panic/main.go">main.go:204</a> <span class="FuncMain Exported">` +
	"\n" + `main.panicGoroutineCreators</span>()` + "\n</span></span>"

// reAncestorSummary matches the summary of an ancestor in the HTML output.
var reAncestorSummary = regexp.MustCompile(`(?s)<details class="ancestor"><summary>(.*?)</summary>`)

// ancestorSummaries returns the summaries of the ancestors in the HTML output.
func ancestorSummaries(html string) []string {
	matches := reAncestorSummary.FindAllStringSubmatch(html, -1)
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		out = append(out, m[1])
	}
	return out
}

// getAncestorsSnapshot returns two goroutines with the same signature,
// created by goroutines 8 and 7 that goroutine 1 created, captured from
// "panic goroutine_ancestors".
func getAncestorsSnapshot(t *testing.T) *Snapshot {
	data := []string{
		"goroutine 9 [sleep]:",
		"time.Sleep(0xdf8475800)",
		"\t/goroot/src/runtime/time.go:368 +0x165",
		"main.spawnSleepers.func1()",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:220 +0x2b",
		"created by main.spawnSleepers in goroutine 8",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:218 +0x9f",
		"[originating from goroutine 8]:",
		"main.spawnSleepers(...)",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:218 +0x9f",
		"main.panicGoroutineCreators.func1(...)",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:206 +0x1c",
		"created by main.panicGoroutineCreators",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:204 +0xc6",
		"[originating from goroutine 1]:",
		"main.panicGoroutineCreators(...)",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:204 +0xc6",
		"",
		"goroutine 17 [sleep]:",
		"time.Sleep(0xdf8475800)",
		"\t/goroot/src/runtime/time.go:368 +0x165",
		"main.spawnSleepers.func1()",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:220 +0x2b",
		"created by main.spawnSleepers in goroutine 7",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:218 +0x9f",
		"[originating from goroutine 7]:",
		"main.spawnSleepers(...)",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:218 +0x9f",
		"main.panicGoroutineCreators.func1(...)",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:206 +0x1c",
		"created by main.panicGoroutineCreators",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:204 +0xc6",
		"[originating from goroutine 1]:",
		"main.panicGoroutineCreators(...)",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:204 +0xc6",
		"",
	}
	s, suffix, err := ScanSnapshot(strings.NewReader(strings.Join(data, "\n")), io.Discard, defaultOpts())
	if !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if len(suffix) != 0 {
		t.Fatalf("unexpected suffix %q", suffix)
	}
	return s
}

// blockedReader fails where a read from an open pipe without data blocks.
type blockedReader struct{}

func (blockedReader) Read([]byte) (int, error) {
	return 0, errors.New("read would block")
}

// chanWriter sends a copy of each write.
type chanWriter chan []byte

func (c chanWriter) Write(p []byte) (int, error) {
	c <- bytes.Clone(p)
	return len(p), nil
}
