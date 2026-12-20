// Copyright 2015 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Tests stack functions, call signatures, arguments, and goroutine comparisons.

package stack

import (
	"encoding/binary"
	"flag"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io"
	"log"
	"math/bits"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestFunc(t *testing.T) {
	t.Parallel()
	t.Run("Init", func(t *testing.T) {
		t.Parallel()
		data := []struct {
			raw  string
			want Func
		}{
			{
				"github.com/maruel/panicparse/cmd/panic/internal/%c3%b9tf8.(*Strùct).Pànic",
				Func{
					Complete:   "github.com/maruel/panicparse/cmd/panic/internal/ùtf8.(*Strùct).Pànic",
					ImportPath: "github.com/maruel/panicparse/cmd/panic/internal/ùtf8",
					DirName:    "ùtf8",
					Name:       "(*Strùct).Pànic",
					IsExported: true,
				},
			},
			{
				"gopkg.in/yaml%2ev2.handleErr",
				Func{
					Complete:   "gopkg.in/yaml.v2.handleErr",
					ImportPath: "gopkg.in/yaml.v2",
					DirName:    "yaml.v2",
					Name:       "handleErr",
				},
			},
			{
				"github.com/maruel/panicparse/vendor/golang.org/x/sys/unix.Nanosleep",
				Func{
					Complete:   "github.com/maruel/panicparse/vendor/golang.org/x/sys/unix.Nanosleep",
					ImportPath: "github.com/maruel/panicparse/vendor/golang.org/x/sys/unix",
					DirName:    "unix",
					Name:       "Nanosleep",
					IsExported: true,
				},
			},
			{
				"main.func·001",
				Func{
					Complete:   "main.func·001",
					ImportPath: "main",
					DirName:    "main",
					Name:       "func·001",
					IsPkgMain:  true,
				},
			},
			{
				"gc",
				Func{
					Complete: "gc",
					Name:     "gc",
				},
			},
		}
		for _, line := range data {
			got := newFunc(line.raw)
			if diff := cmp.Diff(line.want, got); diff != "" {
				t.Fatalf("Call mismatch (-want +got):\n%s", diff)
			}
		}
	})
}

func TestCall(t *testing.T) {
	t.Parallel()
	t.Run("augment", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		for i, line := range augmentCases() {
			t.Run(fmt.Sprintf("%d/%s", i, line.src), func(t *testing.T) {
				t.Parallel()
				r, sig, ok := parseSignature(dir, line.src)
				if !ok {
					t.Fatal("expected function declaration")
				}
				call := Call{Args: Args{Values: line.args}}
				call.augment(r, sig)
				if diff := cmp.Diff(line.want, call.Args.Processed); diff != "" {
					t.Fatalf("decoded arguments (-want +got):\n%s", diff)
				}
			})
		}
	})
}

// FuzzCall checks that Call.augment returns and decodes each trace value to one
// non-empty string, for any declarations and argument tree.
func FuzzCall(f *testing.F) {
	for _, line := range augmentCases() {
		var tree fuzzTree
		tree.encode(&Args{Values: line.args})
		f.Add(line.src, []byte(tree))
	}
	dir := f.TempDir()
	f.Fuzz(func(t *testing.T, src string, b []byte) {
		r, sig, ok := parseSignature(dir, src)
		if !ok {
			return
		}
		tree := fuzzTree(b)
		call := Call{Args: tree.decode()}
		tree = b
		want := tree.decode()
		done := make(chan struct{})
		go func() {
			call.augment(r, sig)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("augment did not return")
		}
		if len(call.Args.Processed) != len(call.Args.Values) {
			t.Fatalf("got %d decoded values for %d trace values: %q", len(call.Args.Processed), len(call.Args.Values), call.Args.Processed)
		}
		for i, s := range call.Args.Processed {
			if s == "" {
				t.Fatalf("decoded value %d is empty: %q", i, call.Args.Processed)
			}
		}
		if diff := cmp.Diff(want.Values, call.Args.Values); diff != "" {
			t.Fatalf("trace values mutated (-want +got):\n%s", diff)
		}
	})
}

func TestCallPkg(t *testing.T) {
	t.Parallel()
	data := []struct {
		name string
		f    string
		s    string
		// Expectations
		DirSrc       string
		SrcName      string
		LocalSrcPath string
		RelSrcPath   string
		ImportPath   string
		Location     Location
	}{
		{
			name:         "Pkg",
			f:            "gopkg.in/yaml%2ev2.handleErr",
			s:            "/gpremote/src/gopkg.in/yaml.v2/yaml.go",
			DirSrc:       pathJoin("yaml.v2", "yaml.go"),
			SrcName:      "yaml.go",
			LocalSrcPath: "/gplocal/src/gopkg.in/yaml.v2/yaml.go",
			RelSrcPath:   "gopkg.in/yaml.v2/yaml.go",
			ImportPath:   "gopkg.in/yaml.v2",
			Location:     GOPATH,
		},
		{
			name:         "PkgMod",
			f:            "gopkg.in/yaml%2ev2.handleErr",
			s:            "/gpremote/pkg/mod/gopkg.in/yaml.v2@v2.3.0/yaml.go",
			DirSrc:       pathJoin("yaml.v2@v2.3.0", "yaml.go"),
			SrcName:      "yaml.go",
			LocalSrcPath: "/gplocal/pkg/mod/gopkg.in/yaml.v2@v2.3.0/yaml.go",
			RelSrcPath:   "gopkg.in/yaml.v2@v2.3.0/yaml.go",
			ImportPath:   "gopkg.in/yaml.v2@v2.3.0",
			Location:     GoPkg,
		},
		{
			name:         "PkgMethod",
			f:            "gopkg.in/yaml%2ev2.(*decoder).unmarshal",
			s:            "/gpremote/src/gopkg.in/yaml.v2/yaml.go",
			DirSrc:       pathJoin("yaml.v2", "yaml.go"),
			SrcName:      "yaml.go",
			LocalSrcPath: "/gplocal/src/gopkg.in/yaml.v2/yaml.go",
			RelSrcPath:   "gopkg.in/yaml.v2/yaml.go",
			ImportPath:   "gopkg.in/yaml.v2",
			Location:     GOPATH,
		},
		{
			name:         "Stdlib",
			f:            "reflect.Value.assignTo",
			s:            "/grremote/src/reflect/value.go",
			DirSrc:       pathJoin("reflect", "value.go"),
			SrcName:      "value.go",
			LocalSrcPath: "/grlocal/src/reflect/value.go",
			RelSrcPath:   "reflect/value.go",
			ImportPath:   "reflect",
			Location:     Stdlib,
		},
		{
			name:         "Main",
			f:            "main.main",
			s:            "/gpremote/src/github.com/maruel/panicparse/cmd/pp/main.go",
			DirSrc:       pathJoin("pp", "main.go"),
			SrcName:      "main.go",
			LocalSrcPath: "/gplocal/src/github.com/maruel/panicparse/cmd/pp/main.go",
			RelSrcPath:   "github.com/maruel/panicparse/cmd/pp/main.go",
			ImportPath:   "github.com/maruel/panicparse/cmd/pp",
			Location:     GOPATH,
		},
		{
			// See testPanicMismatched in context_test.go.
			name:         "Mismatched",
			f:            "github.com/maruel/panicparse/cmd/panic/internal/incorrect.Panic",
			s:            "/gpremote/src/github.com/maruel/panicparse/cmd/panic/internal/incorrect/correct.go",
			DirSrc:       pathJoin("incorrect", "correct.go"),
			SrcName:      "correct.go",
			LocalSrcPath: "/gplocal/src/github.com/maruel/panicparse/cmd/panic/internal/incorrect/correct.go",
			RelSrcPath:   "github.com/maruel/panicparse/cmd/panic/internal/incorrect/correct.go",
			ImportPath:   "github.com/maruel/panicparse/cmd/panic/internal/incorrect",
			Location:     GOPATH,
		},
		{
			// See testPanicUTF8 in context_test.go.
			name:         "UTF8",
			f:            "github.com/maruel/panicparse/cmd/panic/internal/%c3%b9tf8.(*Strùct).Pànic",
			s:            "/gpremote/src/github.com/maruel/panicparse/cmd/panic/internal/ùtf8/utf8.go",
			DirSrc:       pathJoin("ùtf8", "utf8.go"),
			SrcName:      "utf8.go",
			LocalSrcPath: "/gplocal/src/github.com/maruel/panicparse/cmd/panic/internal/ùtf8/utf8.go",
			RelSrcPath:   "github.com/maruel/panicparse/cmd/panic/internal/ùtf8/utf8.go",
			ImportPath:   "github.com/maruel/panicparse/cmd/panic/internal/ùtf8",
			Location:     GOPATH,
		},
		{
			name:         "NoPackage",
			f:            "findrunnable",
			s:            "/grremote/src/runtime/proc.go",
			DirSrc:       pathJoin("runtime", "proc.go"),
			SrcName:      "proc.go",
			LocalSrcPath: "/grlocal/src/runtime/proc.go",
			RelSrcPath:   "runtime/proc.go",
			ImportPath:   "runtime",
			Location:     Stdlib,
		},
		{
			name:         "Gomod",
			f:            "example.com/foo/bar.Func",
			s:            "/gomod/bar/baz.go",
			DirSrc:       "bar/baz.go",
			SrcName:      "baz.go",
			LocalSrcPath: "/gomod/bar/baz.go",
			RelSrcPath:   "bar/baz.go",
			ImportPath:   "example.com/foo/bar",
			Location:     GoMod,
		},
		{
			name:         "GomodMain",
			f:            "main.main",
			s:            "/gomod/cmd/panic/main.go",
			DirSrc:       "panic/main.go",
			SrcName:      "main.go",
			LocalSrcPath: "/gomod/cmd/panic/main.go",
			RelSrcPath:   "cmd/panic/main.go",
			ImportPath:   "example.com/foo/cmd/panic",
			Location:     GoMod,
		},
	}
	for i, line := range data {
		t.Run(fmt.Sprintf("%d-%s", i, line.name), func(t *testing.T) {
			t.Parallel()
			c := newCall(line.f, Args{}, line.s, 153)
			compareString(t, line.DirSrc, c.DirSrc)
			compareString(t, line.SrcName, c.SrcName)
			// Equivalent of calling GuessPaths().
			gp := map[string]string{"/gpremote": "/gplocal"}
			gm := map[string]string{"/gomod": "example.com/foo"}
			if !c.updateLocations("/grremote", "/grlocal", gm, gp) {
				t.Error("Unexpected")
			}
			compareString(t, line.ImportPath, c.ImportPath)
			if line.Location != c.Location {
				t.Errorf("want %s, got %s", line.Location, c.Location)
			}
			compareString(t, line.LocalSrcPath, c.LocalSrcPath)
			compareString(t, line.RelSrcPath, c.RelSrcPath)
		})
	}
}

func TestArgs(t *testing.T) {
	t.Parallel()
	a := Args{
		Values: []Arg{
			{Value: 0x4},
			{Value: 0x7fff671c7118},
			{Value: 0xffffffff00000080},
			{},
			{Value: 0xffffffff0028c1be},
			{Name: "foo"},
			{},
			{},
			{IsOffsetTooLarge: true},
			{IsAggregate: true},
			{IsAggregate: true, Fields: Args{
				Values: []Arg{{IsAggregate: true, Fields: Args{
					Values: []Arg{{IsAggregate: true}},
				}}},
			}},
			{IsAggregate: true, Fields: Args{
				Values: []Arg{{Value: 0x1}, {Value: 0x7fff671c7118}},
			}},
			{IsAggregate: true, Fields: Args{
				Values: []Arg{{IsAggregate: true, Fields: Args{
					Values: []Arg{{Value: 0x5}}, Elided: true,
				}}},
			}},
			{IsAggregate: true, Fields: Args{Elided: true}},
			{IsAggregate: true, Fields: Args{
				Values: []Arg{{IsAggregate: true, Fields: Args{
					Values: []Arg{{IsOffsetTooLarge: true}, {IsOffsetTooLarge: true}},
				}}},
			}},
		},
		Elided: true,
	}
	compareString(t, "4, 0x7fff671c7118, 0xffffffff00000080, 0, 0xffffffff0028c1be, foo, "+
		"0, 0, _, {}, {{{}}}, {1, 0x7fff671c7118}, {{5, ...}}, {...}, {{_, _}}, ...", a.String())

	a = Args{Processed: []string{"yo"}}
	compareString(t, "yo", a.String())
}

func TestSignature(t *testing.T) {
	t.Parallel()
	t.Run("SleepString", func(t *testing.T) {
		t.Parallel()
		s := getSignature()
		compareString(t, "", s.SleepString())
		s.SleepMax = 10
		compareString(t, "0~10 minutes", s.SleepString())
		s.SleepMin = 10
		compareString(t, "10 minutes", s.SleepString())
	})
	t.Run("Equal", func(t *testing.T) {
		t.Parallel()
		s1 := getSignature()
		s2 := getSignature()
		if !s1.equal(s2) {
			t.Fatal("equal")
		}
		s2.State = "foo"
		if s1.equal(s2) {
			t.Fatal("inequal")
		}
		s1.Ancestors = getAncestors()
		s2 = getSignature()
		s2.Ancestors = getAncestors()
		if !s1.equal(s2) {
			t.Fatal("equal ancestors")
		}
		s2.Ancestors[0].Stack.Calls[0].Line++
		if s1.equal(s2) {
			t.Fatal("inequal ancestor stack")
		}
		s2.Ancestors = s2.Ancestors[:1]
		if s1.equal(s2) {
			t.Fatal("inequal ancestors")
		}
	})
	t.Run("Similar", func(t *testing.T) {
		t.Parallel()
		s1 := getSignature()
		s2 := getSignature()
		if !s1.similar(s2, ExactFlags) {
			t.Fatal("equal")
		}
		s2.State = "foo"
		if s1.similar(s2, ExactFlags) {
			t.Fatal("inequal")
		}
		s1.Ancestors = getAncestors()
		s2 = getSignature()
		s2.Ancestors = getAncestors()
		if !s1.similar(s2, AnyValue) {
			t.Fatal("similar ancestors")
		}
		s2.Ancestors[0].CreatedBy.Calls[0].Line++
		if s1.similar(s2, AnyValue) {
			t.Fatal("dissimilar ancestor creator")
		}
	})
	t.Run("Less", func(t *testing.T) {
		t.Parallel()
		s1 := getSignature()
		s2 := getSignature()
		if s1.less(s2) || s2.less(s1) {
			t.Fatal("less")
		}
		s2.State = "foo"
		if !s1.less(s2) || s2.less(s1) {
			t.Fatal("not less")
		}
		s2 = getSignature()
		s2.Stack.Calls = s2.Stack.Calls[:1]
		if !s1.less(s2) || s2.less(s1) {
			t.Fatal("not less")
		}
	})
}

//

var (
	goroot     string
	gopaths    map[string]string
	gopath     string
	gomods     map[string]string
	isInGOPATH bool
)

func init() {
	goroot = strings.ReplaceAll(build.Default.GOROOT, "\\", "/")
	gopaths = map[string]string{}
	for i, p := range getGOPATHs() {
		gopaths[p] = p
		if i == 0 {
			gopath = p
		}
	}

	// Assumes pwd == this directory.
	pwd, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	// Our internal functions work with '/' as path separator.
	pwd = strings.ReplaceAll(pwd, "\\", "/")
	gomods = map[string]string{}
	gmc := gomodCache{}
	if prefix, path := gmc.isGoModule(splitPath(pwd)); prefix != "" {
		gomods[prefix] = path
	}

	// When inside GOPATH, no version is added. When outside, the version path is
	// added from the reading of module statement in go.mod.
	for _, p := range getGOPATHs() {
		if strings.HasPrefix(pwd, p) {
			isInGOPATH = true
			break
		}
	}
}

// TestMain manages a temporary directory to build on first use ../cmd/panic
// and clean up at the end.
func TestMain(m *testing.M) {
	flag.Parse()
	if !testing.Verbose() {
		log.SetOutput(io.Discard)
	}
	os.Exit(m.Run())
}

// parseSignature parses the declarations src of package main as a file of
// directory dir, and returns the signature of its first function.
func parseSignature(dir, src string) (*cacheAST, *signature, bool) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, dir+"/args.go", "package main; "+src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, nil, false
	}
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok {
			sig := newParsedFile(fset, f).declSignature(fn)
			return newCacheAST("", nil, nil), &sig, true
		}
	}
	return nil, nil, false
}

func newFunc(s string) Func {
	f := Func{}
	if s != "" {
		if err := f.Init(s); err != nil {
			panic(err)
		}
	}
	return f
}

func newCall(f string, a Args, s string, l int) Call {
	c := Call{Func: newFunc(f), Args: a}
	c.init(s, l)
	return c
}

// ptr64 returns the argument v named name as parsed on a 64-bit host, or as
// parsed on a 32-bit host, where v is above the pointer range.
func ptr64(v uint64, name string) Arg {
	if strconv.IntSize == 32 {
		return Arg{Value: v}
	}
	return Arg{Value: v, Name: name, IsPtr: true}
}

// newCCall returns a frame of code outside Go that a cgo symbolizer named f.
func newCCall(f, s string, l int, pc uint64) Call {
	c := Call{Func: Func{Complete: f, Name: f}, PC: pc}
	c.init(s, l)
	return c
}

func newCallLocal(f string, a Args, s string, l int) Call {
	c := newCall(f, a, s, l)
	r := c.updateLocations(goroot, goroot, gomods, gopaths)
	if !r {
		panic("Unexpected")
	}
	if c.LocalSrcPath == "" || c.RelSrcPath == "" {
		panic(fmt.Sprintf("newCallLocal(%q, %q): invariant failed; gomods=%v, GOPATHs=%v", f, s, gomods, gopaths))
	}
	return c
}

func compareErr(t *testing.T, want, got error) {
	if want == nil && got == nil {
		return
	}
	if want == nil || got == nil {
		t.Errorf("want: %v, got: %v", want, got)
	} else if want.Error() != got.Error() {
		t.Errorf("want: %q, got: %q", want.Error(), got.Error())
	}
}

func compareString(t *testing.T, want, got string) {
	if want != got {
		t.Fatalf("%q != %q", want, got)
	}
}

// similarGoroutines compares slice of Goroutine to be similar enough.
//
// Warning: it mutates inputs.
func similarGoroutines(t *testing.T, want, got []*Goroutine) {
	zapGoroutines(t, want, got)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("Goroutine mismatch (-want +got):\n%s", diff)
	}
}

func zapGoroutines(t *testing.T, want, got []*Goroutine) {
	if len(want) != len(got) {
		t.Error("different []*Goroutine length")
		return
	}
	for i := range want {
		// &(*Goroutine).Signature
		zapSignatures(t, &want[i].Signature, &got[i].Signature)
	}
}

// similarSignatures compares Signature to be similar enough.
//
// Warning: it mutates inputs.
func similarSignatures(t *testing.T, want, got *Signature) {
	zapSignatures(t, want, got)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("Signature mismatch (-want +got):\n%s", diff)
	}
}

func zapSignatures(t *testing.T, want, got *Signature) {
	// Signature.Stack.([]Call)
	if len(want.Stack.Calls) != len(got.Stack.Calls) {
		t.Error("different call length")
		return
	}
	if len(want.CreatedBy.Calls) != 0 && len(got.CreatedBy.Calls) != 0 {
		if want.CreatedBy.Calls[0].Line != 0 && got.CreatedBy.Calls[0].Line != 0 {
			want.CreatedBy.Calls[0].Line = 42
			got.CreatedBy.Calls[0].Line = 42
		}
	}
	zapStacks(t, &want.Stack, &got.Stack)
}

func zapStacks(t *testing.T, want, got *Stack) {
	if len(want.Calls) != len(got.Calls) {
		t.Error("different Stack.[]Call length")
		return
	}
	for i := range want.Calls {
		zapCalls(t, &want.Calls[i], &got.Calls[i])
	}
}

func zapCalls(t *testing.T, want, got *Call) {
	if want.Line != 0 && got.Line != 0 {
		want.Line = 42
		got.Line = 42
	}
	zapArgs(t, &want.Args, &got.Args)
}

func zapArgs(t *testing.T, want, got *Args) {
	if len(want.Values) != len(got.Values) {
		t.Error("different Args.Values length")
		return
	}
	for i := range want.Values {
		if want.Values[i].Value != 0 && got.Values[i].Value != 0 {
			want.Values[i].Value = 42
			got.Values[i].Value = 42
		}
		if want.Values[i].IsAggregate && got.Values[i].IsAggregate {
			zapArgs(t, &want.Values[i].Fields, &got.Values[i].Fields)
		}
		if want.Values[i].Name != "" && got.Values[i].Name != "" {
			want.Values[i].Name = "foo"
			got.Values[i].Name = "foo"
		}
		if want.Values[i].IsInaccurate && !got.Values[i].IsInaccurate {
			want.Values[i].IsInaccurate = false
		}
	}
}

func compareGoroutines(t *testing.T, want, got []*Goroutine) {
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("Goroutine mismatch (-want +got):\n%s", diff)
	}
}

func compareStacks(t *testing.T, want, got *Stack) {
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("Stack mismatch (-want +got):\n%s", diff)
	}
}

func getSignature() *Signature {
	return &Signature{
		State: "chan receive",
		Stack: Stack{
			Calls: []Call{
				{
					Func:          newFunc("main.func·001"),
					Args:          Args{Values: []Arg{{Value: 0x11000000}, {Value: 2}}},
					RemoteSrcPath: "/gopath/src/github.com/maruel/panicparse/stack/stack.go",
					Line:          72,
				},
				{
					Func:          newFunc("sliceInternal"),
					Args:          Args{Values: []Arg{{Value: 0x11000000}, {Value: 2}}},
					RemoteSrcPath: "/golang/src/sort/slices.go",
					Line:          72,
					Location:      Stdlib,
				},
				{
					Func:          newFunc("Slice"),
					Args:          Args{Values: []Arg{{Value: 0x11000000}, {Value: 2}}},
					RemoteSrcPath: "/golang/src/sort/slices.go",
					Line:          72,
					Location:      Stdlib,
				},
				{
					Func:          newFunc("DoStuff"),
					Args:          Args{Values: []Arg{{Value: 0x11000000}, {Value: 2}}},
					RemoteSrcPath: "/gopath/src/foo/bar.go",
					Line:          72,
				},
				{
					Func: newFunc("doStuffInternal"),
					Args: Args{
						Values: []Arg{{Value: 0x11000000}, {Value: 2}},
						Elided: true,
					},
					RemoteSrcPath: "/gopath/src/foo/bar.go",
					Line:          72,
				},
			},
		},
	}
}

// getAncestors returns the ancestors of a goroutine created by goroutine 8
// that goroutine 1 created.
func getAncestors() []Ancestor {
	return []Ancestor{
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
				Calls: []Call{newCall("main.main", Args{Elided: true}, "/gopath/src/probe/main.go", 45)},
			},
		},
	}
}

// augmentCase is the declarations of package main, the trace values of a call
// to its first function and their decoding.
type augmentCase struct {
	src  string
	args []Arg
	want []string
}

// augmentCases covers signed stack words, unused high bits of narrow values,
// receivers, variadics, composite and generic type names, values decoded
// through type declarations, nested and elided aggregates, and traces that do
// not match the source. It also seeds FuzzCall.
func augmentCases() []augmentCase {
	wantInt := "1311768467015204864"
	if strconv.IntSize == 32 {
		wantInt = "-2147483648"
	}
	w := func(v uint64) Arg { return Arg{Value: v} }
	agg := func(v ...Arg) Arg { return Arg{IsAggregate: true, Fields: Args{Values: v}} }
	return []augmentCase{
		{"func f(v int) {}", []Arg{{Value: 0x1234567880000000}}, []string{wantInt}},
		{"func f(v int8) {}", []Arg{{Value: 0xffffffffffff007f}}, []string{"127"}},
		{"func f(v int8) {}", []Arg{{Value: 0xffffffffffff0080}}, []string{"-128"}},
		{"func f(v int8) {}", []Arg{{Value: 0xffffffffffffffff}}, []string{"-1"}},
		{"func f(v int16) {}", []Arg{{Value: 0xffffffff00007fff}}, []string{"32767"}},
		{"func f(v int16) {}", []Arg{{Value: 0xffffffff00008000}}, []string{"-32768"}},
		{"func f(v int32) {}", []Arg{{Value: 0x123456787fffffff}}, []string{"2147483647"}},
		{"func f(v int32) {}", []Arg{{Value: 0x1234567880000000}}, []string{"-2147483648"}},
		{"func f(v int64) {}", []Arg{{Value: 0x7fffffffffffffff}}, []string{"9223372036854775807"}},
		{"func f(v int64) {}", []Arg{{Value: 0x8000000000000000}}, []string{"-9223372036854775808"}},
		{"func f(v int64) {}", []Arg{{Value: 0xffffffffffffffff}}, []string{"-1"}},
		{"func f(v float32) {}", []Arg{{Value: 0x123456783fc00000}}, []string{"1.5"}},
		{"func f(v float32) {}", []Arg{{Value: 0x1234567880000000}}, []string{"-0"}},
		{
			"func f(b byte, r rune, p uintptr, n int) {}",
			[]Arg{{Value: 7}, {Value: 0x12345678ffffffff}, {Value: 8}, {Value: 42}},
			[]string{"7", "-1", "8", "42"},
		},
		{"func f(a, b int8) {}", []Arg{{Value: 1}, {Value: 0xff}}, []string{"1", "-1"}},
		{
			"func f(b int8, s ...struct{}) {}",
			[]Arg{{Value: 7}, {IsAggregate: true, Fields: Args{Values: []Arg{{Value: 0x1234}, {Value: 2}, {Value: 2}}}}},
			[]string{"7", "[]struct{}(0x1234 len=2 cap=2)"},
		},
		{"func f(v ...int) {}", []Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{}, {}, {}}}}}, []string{"[]int(0x0 len=0 cap=0)"}},
		{
			"func f[T any](v T, s []T) {}",
			[]Arg{{Value: 7}, {IsAggregate: true, Fields: Args{Values: []Arg{{Value: 1}, {Value: 2}, {Value: 3}}}}},
			[]string{"T(0x7)", "[]T(0x1 len=2 cap=3)"},
		},
		// A receiver that is not an aggregate is one word.
		{"func (i I) f(n int) {}", []Arg{{Value: 7}, {Value: 42}}, []string{"I(0x7)", "42"}},
		{"func (p *T) f(b bool) {}", []Arg{{Value: 0xc000010000}, {Value: 1}}, []string{"*T(0xc000010000)", "true"}},
		{
			"func (m M) f(s string, n int) {}",
			[]Arg{{}, {IsAggregate: true, Fields: Args{Values: []Arg{{Value: 0x1234}, {Value: 3}}}}, {Value: 42}},
			[]string{"M(0x0)", "string(0x1234, len=3)", "42"},
		},
		{"func (s S) f() {}", []Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 1}, {Value: 2}}}}}, []string{"S{0x1, 0x2}"}},
		// A value of a named type that is not an aggregate is one word.
		{"func f(i I, n int) {}", []Arg{{Value: 7}, {Value: 42}}, []string{"I(0x7)", "42"}},
		// Composite types are named at any depth.
		{
			"func f(a [1][1]int, m map[string][]int, p *[]T) {}",
			[]Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 7}}}}}}}, {Value: 1}, {Value: 2}},
			[]string{"[1][1]int{[1]int{7}}", "map[string][]int(0x1)", "*[]T(0x2)"},
		},
		{
			"func f(r <-chan int, s chan<- int, c chan (<-chan int), d chan<- <-chan int) {}",
			[]Arg{{Value: 1}, {Value: 2}, {Value: 3}, {Value: 4}},
			[]string{"<-chan int(0x1)", "chan<- int(0x2)", "chan (<-chan int)(0x3)", "chan<- <-chan int(0x4)"},
		},
		{
			"func f(s ...[]int) {}",
			[]Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 1}, {Value: 2}, {Value: 3}}}}},
			[]string{"[][]int(0x1 len=2 cap=3)"},
		},
		// The runtime prints the instantiation dictionary in the receiver slot of a
		// method of a generic type and of a generic method.
		{"func (g G[T]) f(n int) {}", []Arg{{Value: 7}, {Value: 42}}, []string{"dict=0x7", "42"}},
		{"func (g *G[K, V]) f() {}", []Arg{{Value: 7}}, []string{"dict=0x7"}},
		{"type S struct{ n int }; func (s S) f[T any]() {}", []Arg{{Value: 7}}, []string{"dict=0x7"}},
		{
			"func f(l List[int], m Map[string, []T], q pkg.List[pkg.T]) {}",
			[]Arg{{Value: 1}, {Value: 2}, {Value: 3}},
			[]string{"List[int](0x1)", "Map[string,[]T](0x2)", "List[T](0x3)"},
		},
		{"func f(n (int), p *(T)) {}", []Arg{{Value: 42}, {Value: 1}}, []string{"42", "*T(0x1)"}},
		{
			"func f(a [N]int, b [2*N]int, c [len(x)-1]int, d [pkg.N]int) {}",
			[]Arg{{IsAggregate: true}, {IsAggregate: true}, {IsAggregate: true}, {IsAggregate: true}},
			[]string{"[N]int{}", "[2 * N]int{}", "[len(x) - 1]int{}", "[pkg.N]int{}"},
		},
		{
			"func f(e interface{ Error() string }, a any, fn func(int) string) {}",
			[]Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 1}, {Value: 2}}}}, {IsAggregate: true, Fields: Args{Values: []Arg{{Value: 3}, {Value: 4}}}}, {Value: 5}},
			[]string{"interface{...}{0x1, 0x2}", "any{0x3, 0x4}", "func(0x5)"},
		},
		// Fields of an anonymous struct decode by their own types.
		{
			"func f(s struct{ A struct{ B, C int }; D int }, n int) {}",
			[]Arg{
				{IsAggregate: true, Fields: Args{Values: []Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 1}, {Value: 2}}}}, {Value: 3}}}},
				{Value: 42},
			},
			[]string{"struct{...}{struct{...}{1, 2}, 3}", "42"},
		},
		// The runtime stops printing after 10 words.
		{
			"func f(s string) {}",
			[]Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 0x1234}}, Elided: true}}},
			[]string{"string{0x1234, ...}"},
		},
		{
			"func f(s struct{ N int }, e struct{}) {}",
			[]Arg{{IsAggregate: true, Fields: Args{Elided: true}}},
			[]string{"struct{...}{...}"},
		},
		{
			"func f(a [2]string) {}",
			[]Arg{{IsAggregate: true, Fields: Args{Values: []Arg{
				{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 0x1234}, {Value: 3}}}},
				{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 0x5678}}, Elided: true}},
			}}}},
			[]string{"[2]string{0x1234, 0x3, 0x5678, ...}"},
		},
		// The runtime prints _ for a word at a frame offset too large.
		{
			"type I int; func f(s string, n int, i I, p *I, e error, l []int) {}",
			[]Arg{
				{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 0x1234}, {IsOffsetTooLarge: true}}}},
				{IsOffsetTooLarge: true},
				{IsOffsetTooLarge: true},
				{IsOffsetTooLarge: true},
				agg(Arg{IsOffsetTooLarge: true}, w(0)),
				agg(w(0x1234), w(2), Arg{IsOffsetTooLarge: true}),
			},
			[]string{"string(0x1234, len=_)", "_", "I(_)", "*I(_)", "error{_, 0x0}", "[]int(0x1234 len=2 cap=_)"},
		},
		// Named types decode through their declaration.
		{"type I int; func f(i I, n int) {}", []Arg{{Value: 7}, {Value: 42}}, []string{"I(7)", "42"}},
		{
			"type B bool; type F float64; type G float32; type A = I; type I int8; func f(b B, f F, g G, a A) {}",
			[]Arg{{Value: 1}, {Value: 0x3ff8000000000000}, {Value: 0x40200000}, {Value: 0xff}},
			[]string{"B(true)", "F(1.5)", "G(2.5)", "A(-1)"},
		},
		{
			"type S string; type L []int; type P *S; func f(s S, l L, p P, q *S) {}",
			[]Arg{agg(w(0x1234), w(3)), agg(w(0x5678), w(2), w(3)), w(0x9abc), w(0)},
			[]string{"S(0x1234, len=3)", "L(0x5678 len=2 cap=3)", "P(0x9abc)", "*S(0x0)"},
		},
		{
			"type C complex128; func f(a complex128, b complex64, c C) {}",
			[]Arg{
				agg(w(0x3ff0000000000000), w(0x4000000000000000)),
				agg(w(0x40400000), w(0xc0800000)),
				agg(w(0), w(0x8000000000000000)),
			},
			[]string{"complex128(1+2i)", "complex64(3-4i)", "C(0-0i)"},
		},
		{
			"type M struct { N int; OK bool; S string; F float64 }; func f(m M) {}",
			[]Arg{agg(w(42), w(1), agg(w(0x1234), w(3)), w(0x3ff8000000000000))},
			[]string{"M{42, true, string(0x1234, len=3), 1.5}"},
		},
		{
			`type In struct{ A, B int }
			type Out struct { In; P *In; x, _ int8 }
			func f(o Out, a [2]In, b [0]In, c [1]Out) {}`,
			[]Arg{
				agg(agg(w(1), w(2)), w(0x1234), w(0xfd), w(0)),
				agg(agg(w(1), w(2)), agg(w(3), w(4))),
				agg(),
				agg(agg(agg(w(5), w(6)), w(0), w(7), w(8))),
			},
			[]string{
				"Out{In{1, 2}, *In(0x1234), -3, 0}",
				"[2]In{In{1, 2}, In{3, 4}}",
				"[0]In{}",
				"[1]Out{Out{In{5, 6}, *In(0x0), 7, 8}}",
			},
		},
		{
			"type E interface{ M() }; func f(a error, b any, c E, d interface{ N() }) {}",
			[]Arg{agg(w(0), w(0)), agg(w(0x1234), w(0x5678)), agg(w(0), w(0)), agg(w(1), w(2))},
			[]string{"error(nil)", "any{0x1234, 0x5678}", "E(nil)", "interface{...}{0x1, 0x2}"},
		},
		{
			`import "unsafe"
			func f(p unsafe.Pointer, m map[int]int, c chan int, fn func()) {}`,
			[]Arg{w(0x1234), w(0), w(0x5678), w(0x9abc)},
			[]string{"Pointer(0x1234)", "map[int]int(0x0)", "chan int(0x5678)", "func(0x9abc)"},
		},
		// A declaration in the file shadows a predeclared type.
		{"type int string; func f(n int) {}", []Arg{agg(w(0x1234), w(3))}, []string{"int(0x1234, len=3)"}},
		// Type parameters are not resolved: a value of a type parameter keeps its
		// raw words, a pointer or slice of it decodes.
		{
			"type G[E any] struct{ p *E; e E }; type L[E any] struct{ p *E }; func f[T any](g G[int], l L[T], v T, s []T) {}",
			[]Arg{agg(w(0x1234), w(7)), agg(w(0x1234)), w(7), agg(w(1), w(2), w(3))},
			[]string{"G[int]{0x1234, 0x7}", "L[T]{*E(0x1234)}", "T(0x7)", "[]T(0x1 len=2 cap=3)"},
		},
		// A layout that does not match the declaration keeps the raw words.
		{
			"type M struct{ a, b int }; type C B; type B C; func f(a M, b M, c [2]int, d C, e M, z complex128) {}",
			[]Arg{
				agg(w(1), w(2), w(3)),
				agg(w(1)),
				agg(w(1), w(2), w(3)),
				w(7),
				{IsAggregate: true, Fields: Args{Values: []Arg{w(1)}, Elided: true}},
				agg(w(0x1234), Arg{IsOffsetTooLarge: true}),
			},
			[]string{"M{0x1, 0x2, 0x3}", "M{0x1}", "[2]int{0x1, 0x2, 0x3}", "C(0x7)", "M{0x1, ...}", "complex128{0x1234, _}"},
		},
		// A type of another package that cannot be located.
		{
			`import "example.com/p"
			func f(d p.D, s p.S) {}`,
			[]Arg{w(7), agg(w(1), w(2))},
			[]string{"D(0x7)", "S{0x1, 0x2}"},
		},
		// The source does not match the trace.
		{"func f(n int) {}", []Arg{{Value: 42}, {IsAggregate: true}, {Value: 43}}, []string{"42", "{}", "0x2b"}},
		{"func f(n int) {}", []Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 42}}}}}, []string{"int{0x2a}"}},
	}
}

// fuzzTree is an argument tree encoded for FuzzCall, one operation per byte so
// that a single byte mutation adds or removes a value. The low 2 bits select the
// operation. A word has the fuzzOffsetTooLarge flag and, from bit 3, the number
// of little-endian value bytes that follow it, up to 8.
type fuzzTree []byte

// encode appends a, terminated by fuzzEnd or fuzzElidedEnd.
func (t *fuzzTree) encode(a *Args) {
	for i := range a.Values {
		v := &a.Values[i]
		if v.IsAggregate {
			*t = append(*t, fuzzAggregate)
			t.encode(&v.Fields)
			continue
		}
		n := (bits.Len64(v.Value) + 7) / 8
		op := fuzzWord | byte(n)<<3 //nolint:gosec // n is at most 8.
		if v.IsOffsetTooLarge {
			op |= fuzzOffsetTooLarge
		}
		var w [8]byte
		binary.LittleEndian.PutUint64(w[:], v.Value)
		*t = append(append(*t, op), w[:n]...)
	}
	end := fuzzEnd
	if a.Elided {
		end = fuzzElidedEnd
	}
	*t = append(*t, end)
}

// decode consumes one argument list up to its end operation or the end of t.
func (t *fuzzTree) decode() Args {
	var a Args
	for len(*t) > 0 {
		op := (*t)[0]
		*t = (*t)[1:]
		switch op & 3 {
		case fuzzWord:
			var v [8]byte
			n := copy(v[:min(int(op>>3), 8)], *t)
			*t = (*t)[n:]
			a.Values = append(a.Values, Arg{Value: binary.LittleEndian.Uint64(v[:]), IsOffsetTooLarge: op&fuzzOffsetTooLarge != 0})
		case fuzzAggregate:
			a.Values = append(a.Values, Arg{IsAggregate: true, Fields: t.decode()})
		case fuzzEnd:
			return a
		case fuzzElidedEnd:
			a.Elided = true
			return a
		}
	}
	return a
}

const (
	fuzzWord byte = iota
	fuzzAggregate
	fuzzEnd
	fuzzElidedEnd
)

// fuzzOffsetTooLarge flags a fuzzWord.
const fuzzOffsetTooLarge byte = 4
