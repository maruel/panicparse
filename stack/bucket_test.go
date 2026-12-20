// Copyright 2018 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Tests and benchmarks goroutine grouping and argument matching.

package stack

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/maruel/panicparse/v2/internal/internaltest"
)

func TestAggregateNotAggressive(t *testing.T) {
	t.Parallel()
	// 2 goroutines with similar but not exact same signature.
	data := []string{
		"panic: runtime error: index out of range",
		"",
		"goroutine 6 [chan receive]:",
		"main.func·001({0x11000000, 2}, 3)",
		"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:72 +0x49",
		"",
		"goroutine 7 [chan receive]:",
		"main.func·001({0x21000000, 2}, 3)",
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
						"main.func·001",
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
						"main.func·001",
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
}

func TestAggregateExactMatching(t *testing.T) {
	t.Parallel()
	// 3 goroutines with the exact same signature, created by the same function
	// from different goroutines, with different labels.
	data := []string{
		"panic: runtime error: index out of range",
		"",
		"goroutine 6 [chan receive] {a: 1, b: x}:",
		"main.func·001({0x11000000, 2}, 3)",
		"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:72 +0x49",
		"created by main.mainImpl in goroutine 3",
		"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:74 +0xeb",
		"",
		"goroutine 7 [chan receive] {a: 1, b: y}:",
		"main.func·001({0x11000000, 2}, 3)",
		"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:72 +0x49",
		"created by main.mainImpl in goroutine 1",
		"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:74 +0xeb",
		"",
		"goroutine 8 [chan receive] {a: 1}:",
		"main.func·001({0x11000000, 2}, 3)",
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
						"main.func·001",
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
}

func TestAggregateAggressive(t *testing.T) {
	t.Parallel()
	// 3 goroutines with similar signatures, sharing no label.
	data := []string{
		"panic: runtime error: index out of range",
		"",
		"goroutine 6 [chan receive, 10 minutes] {a: 1}:",
		"main.func·001({0x11000000, 2}, 3)",
		"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:72 +0x49",
		"",
		"goroutine 7 [chan receive, 50 minutes] {a: 2}:",
		"main.func·001({0x21000000, 2}, 3)",
		"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:72 +0x49",
		"",
		"goroutine 8 [chan receive, 100 minutes]:",
		"main.func·001({0x31000000, 2}, 3)",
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
						"main.func·001",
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
}

func TestAggregateDeadlockPanic(t *testing.T) {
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
		"created by main",
		"  foo/foo.go:631 +0x4b",
		"",
		"goroutine 52 [select, 55 minutes]:",
		"foo.Bar()",
		"  foo/foo.go:467 +0x2b8",
		"created by bozo",
		"  foo/foo.go:420 +0x33",
		"",
		"goroutine 55 [select, 55 minutes]:",
		"foo.Bar()",
		"  foo/foo.go:467 +0x2b8",
		"foo.baz(0x1)",
		"  foo/foo.go:643 +0x69",
		"created by main",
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
					Func:          Func{Complete: "main", Name: "main"},
					RemoteSrcPath: "foo/foo.go",
					Line:          631,
					SrcName:       "foo.go",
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
						ImportPath:    "foo",
					},
					{
						Func:          Func{Complete: "foo.baz", ImportPath: "foo", DirName: "foo", Name: "baz"},
						Args:          Args{Values: []Arg{{Value: 3}}},
						RemoteSrcPath: "foo/foo.go",
						Line:          643,
						SrcName:       "foo.go",
						ImportPath:    "foo",
					},
				},
			},
			IDs:   []int{11},
			First: true,
		},
		{
			State: "select",
			CreatedBy: Stack{Calls: []Call{
				{
					Func:          Func{Complete: "main", Name: "main"},
					RemoteSrcPath: "foo/foo.go",
					Line:          631,
					SrcName:       "foo.go",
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
						ImportPath:    "foo",
					},
					{
						Func:          Func{Complete: "foo.baz", ImportPath: "foo", DirName: "foo", Name: "baz"},
						Args:          Args{Values: []Arg{{Value: 1}}},
						RemoteSrcPath: "foo/foo.go",
						Line:          643,
						SrcName:       "foo.go",
						ImportPath:    "foo",
					},
				},
			},
			IDs: []int{55},
		},
		{
			State: "select",
			CreatedBy: Stack{
				Calls: []Call{
					{
						Func:          Func{Complete: "bozo", Name: "bozo"},
						RemoteSrcPath: "foo/foo.go",
						Line:          420,
						SrcName:       "foo.go",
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
						ImportPath:    "foo",
					},
				},
			},
			IDs: []int{52},
		},
	}
	compareBuckets(t, want, s.Aggregate(AnyPointer).Buckets)
	compareString(t, "", string(suffix))
}

func BenchmarkAggregate(b *testing.B) {
	b.ReportAllocs()
	s, suffix, err := ScanSnapshot(bytes.NewReader(internaltest.StaticPanicwebOutput()), io.Discard, defaultOpts())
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
}

func compareBuckets(t *testing.T, want, got []*Bucket) {
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("Bucket mismatch (-want +got):\n%s", diff)
	}
}
