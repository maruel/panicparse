// Copyright 2018 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Tests and benchmarks the HTML rendering of aggregated goroutines.

package stack

import (
	"bytes"
	"errors"
	"go/build"
	"io"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/maruel/panicparse/v2/internal/internaltest"
)

func TestAggregated(t *testing.T) {
	t.Parallel()
	t.Run("ToHTML", func(t *testing.T) {
		t.Parallel()
		t.Run("2 buckets", func(t *testing.T) {
			t.Parallel()
			buf := bytes.Buffer{}
			if err := getBuckets().ToHTML(&buf, ""); err != nil {
				t.Fatal(err)
			}
			// We expect this to be fairly static across Go versions. We want to know if
			// it changes significantly, thus assert the approximate size. This is being
			// tested on travis.
			if l := buf.Len(); l < 4000 || l > 10000 {
				t.Fatalf("unexpected length %d", l)
			}
		})
		t.Run("1 bucket", func(t *testing.T) {
			t.Parallel()
			// Exercise a condition when there's only one bucket.
			buf := bytes.Buffer{}
			a := getBuckets()
			a.Buckets = a.Buckets[:1]
			if err := a.ToHTML(&buf, ""); err != nil {
				t.Fatal(err)
			}
			// We expect this to be fairly static across Go versions. We want to know if
			// it changes significantly, thus assert the approximate size. This is being
			// tested on travis.
			if l := buf.Len(); l < 4000 || l > 10000 {
				t.Fatalf("unexpected length %d", l)
			}
			if strings.Contains(buf.String(), "foo-bar") {
				t.Fatal("unexpected")
			}
		})
		t.Run("creators", func(t *testing.T) {
			t.Parallel()
			buf := bytes.Buffer{}
			if err := getHeadersSnapshot(t).Aggregate(AnyPointer).ToHTML(&buf, ""); err != nil {
				t.Fatal(err)
			}
			if w := "</span> in 2 goroutines</span>"; !strings.Contains(buf.String(), w) {
				t.Fatalf("HTML misses %q", w)
			}
		})
		t.Run("ancestors", func(t *testing.T) {
			t.Parallel()
			buf := bytes.Buffer{}
			if err := getAncestorsSnapshot(t).Aggregate(AnyPointer).ToHTML(&buf, ""); err != nil {
				t.Fatal(err)
			}
			want := []string{"Originating from 2 goroutines" + ancestorsCreatedBy, "Originating from goroutine 1"}
			if diff := cmp.Diff(want, ancestorSummaries(buf.String())); diff != "" {
				t.Fatalf("summary mismatch (-want +got):\n%s", diff)
			}
		})
		t.Run("labels", func(t *testing.T) {
			t.Parallel()
			buf := bytes.Buffer{}
			if err := getHeadersSnapshot(t).Aggregate(AnyPointer).ToHTML(&buf, ""); err != nil {
				t.Fatal(err)
			}
			if w := `<span class="labels">{a: &#34;&lt;x y&gt;&#34;}</span>`; !strings.Contains(buf.String(), w) {
				t.Fatalf("HTML misses %q", w)
			}
		})
		t.Run("footer", func(t *testing.T) {
			t.Parallel()
			buf := bytes.Buffer{}
			a := getBuckets()
			a.Buckets = a.Buckets[:1]
			if err := a.ToHTML(&buf, "foo-bar"); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(buf.String(), "foo-bar") {
				t.Fatal("expected")
			}
		})
	})
}

func BenchmarkAggregated(b *testing.B) {
	b.Run("ToHTML", func(b *testing.B) {
		b.ReportAllocs()
		s, _, err := ScanSnapshot(bytes.NewReader(internaltest.StaticPanicwebOutput()), io.Discard, DefaultOpts())
		if !errors.Is(err, io.EOF) {
			b.Fatal(err)
		}
		if s == nil {
			b.Fatal("missing context")
		}
		a := s.Aggregate(AnyPointer)
		b.ResetTimer()
		for range b.N {
			if err := a.ToHTML(io.Discard, ""); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// getBuckets returns a slice for testing.
func getBuckets() *Aggregated {
	return &Aggregated{
		Snapshot: &Snapshot{
			LocalGOROOT:   build.Default.GOROOT,
			LocalGOPATHs:  []string{"/gopath"},
			RemoteGOROOT:  "/golang",
			RemoteGOPATHs: map[string]string{"/gopath": "/gopath"},
			LocalGomods:   map[string]string{"/tmp": "example.com/foo"},
		},
		Buckets: []*Bucket{
			{
				State: "chan receive",
				Stack: Stack{
					Calls: []Call{
						newCall(
							"main.mainImpl.func1",
							Args{Values: []Arg{{Value: 0x11000000}, {Value: 2}}},
							"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
							72),
						{
							Func:          newFunc("sort.pdqsort_func"),
							Args:          Args{Values: []Arg{{Value: 0x11000000}, {Value: 2}}},
							RemoteSrcPath: "/golang/src/sort/zsortfunc.go",
							Line:          72,
							Location:      Stdlib,
						},
						{
							Func:          newFunc("sort.Slice"),
							Args:          Args{Values: []Arg{{Value: 0x11000000}, {Value: 2}}},
							RemoteSrcPath: "/golang/src/sort/slice.go",
							Line:          72,
							Location:      Stdlib,
						},
						newCall(
							"foo.DoStuff",
							Args{Values: []Arg{{Value: 0x11000000}, {Value: 2}}},
							"/gopath/src/foo/bar.go",
							72),
						newCall(
							"foo.doStuffInternal",
							Args{
								Values: []Arg{{Value: 0x11000000}, {Value: 2}},
								Elided: true,
							},
							"/gopath/src/foo/bar.go",
							72),
					},
				},
				IDs:   []int{1, 2},
				First: true,
			},
			{
				IDs:   []int{3},
				State: "running",
				Stack: Stack{Elided: true},
			},
		},
	}
}
