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
		for i, line := range augmentCases() {
			t.Run(fmt.Sprintf("%d/%s", i, line.sig), func(t *testing.T) {
				t.Parallel()
				f, err := parser.ParseFile(token.NewFileSet(), "args.go", "package main; func "+line.sig+" {}", 0)
				if err != nil {
					t.Fatal(err)
				}
				decl, ok := f.Decls[0].(*ast.FuncDecl)
				if !ok {
					t.Fatal("expected function declaration")
				}
				call := Call{Args: Args{Values: line.args}}
				call.augment(declFields(decl))
				if diff := cmp.Diff(line.want, call.Args.Processed); diff != "" {
					t.Fatalf("decoded arguments (-want +got):\n%s", diff)
				}
			})
		}
	})
}

// FuzzCall checks that Call.augment returns and decodes each trace value to one
// non-empty string, for any signature and argument tree.
func FuzzCall(f *testing.F) {
	for _, line := range augmentCases() {
		var tree fuzzTree
		tree.encode(&Args{Values: line.args})
		f.Add(line.sig, []byte(tree))
	}
	f.Fuzz(func(t *testing.T, sig string, b []byte) {
		file, err := parser.ParseFile(token.NewFileSet(), "args.go", "package main; func "+sig+" {}", parser.SkipObjectResolution)
		if err != nil {
			// Not a Go function declaration.
			return
		}
		decl, ok := file.Decls[0].(*ast.FuncDecl)
		if !ok {
			return
		}
		tree := fuzzTree(b)
		call := Call{Args: tree.decode()}
		tree = b
		want := tree.decode()
		done := make(chan struct{})
		go func() {
			call.augment(declFields(decl))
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

// augmentCase is a signature, the trace values of a call to it and their
// decoding.
type augmentCase struct {
	sig  string
	args []Arg
	want []string
}

// augmentCases covers signed stack words, unused high bits of narrow values,
// receivers, variadics, composite and generic type names, nested and elided
// aggregates, and traces that do not match the source. It also seeds FuzzCall.
func augmentCases() []augmentCase {
	wantInt := "1311768467015204864"
	if strconv.IntSize == 32 {
		wantInt = "-2147483648"
	}
	return []augmentCase{
		{"f(v int)", []Arg{{Value: 0x1234567880000000}}, []string{wantInt}},
		{"f(v int8)", []Arg{{Value: 0xffffffffffff007f}}, []string{"127"}},
		{"f(v int8)", []Arg{{Value: 0xffffffffffff0080}}, []string{"-128"}},
		{"f(v int8)", []Arg{{Value: 0xffffffffffffffff}}, []string{"-1"}},
		{"f(v int16)", []Arg{{Value: 0xffffffff00007fff}}, []string{"32767"}},
		{"f(v int16)", []Arg{{Value: 0xffffffff00008000}}, []string{"-32768"}},
		{"f(v int32)", []Arg{{Value: 0x123456787fffffff}}, []string{"2147483647"}},
		{"f(v int32)", []Arg{{Value: 0x1234567880000000}}, []string{"-2147483648"}},
		{"f(v int64)", []Arg{{Value: 0x7fffffffffffffff}}, []string{"9223372036854775807"}},
		{"f(v int64)", []Arg{{Value: 0x8000000000000000}}, []string{"-9223372036854775808"}},
		{"f(v int64)", []Arg{{Value: 0xffffffffffffffff}}, []string{"-1"}},
		{"f(v float32)", []Arg{{Value: 0x123456783fc00000}}, []string{"1.5"}},
		{"f(v float32)", []Arg{{Value: 0x1234567880000000}}, []string{"-0"}},
		{
			"f(b byte, r rune, p uintptr, n int)",
			[]Arg{{Value: 7}, {Value: 0x12345678ffffffff}, {Value: 8}, {Value: 42}},
			[]string{"7", "-1", "8", "42"},
		},
		{"f(a, b int8)", []Arg{{Value: 1}, {Value: 0xff}}, []string{"1", "-1"}},
		{
			"f(b int8, s ...struct{})",
			[]Arg{{Value: 7}, {IsAggregate: true, Fields: Args{Values: []Arg{{Value: 0x1234}, {Value: 2}, {Value: 2}}}}},
			[]string{"7", "[]struct{}(0x1234 len=2 cap=2)"},
		},
		{"f(v ...int)", []Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{}, {}, {}}}}}, []string{"[]int(0x0 len=0 cap=0)"}},
		{
			"f[T any](v T, s []T)",
			[]Arg{{Value: 7}, {IsAggregate: true, Fields: Args{Values: []Arg{{Value: 1}, {Value: 2}, {Value: 3}}}}},
			[]string{"T(0x7)", "[]T(0x1 len=2 cap=3)"},
		},
		// A receiver that is not an aggregate is one word.
		{"(i I) f(n int)", []Arg{{Value: 7}, {Value: 42}}, []string{"I(0x7)", "42"}},
		{"(p *T) f(b bool)", []Arg{{Value: 0xc000010000}, {Value: 1}}, []string{"*T(0xc000010000)", "true"}},
		{
			"(m M) f(s string, n int)",
			[]Arg{{}, {IsAggregate: true, Fields: Args{Values: []Arg{{Value: 0x1234}, {Value: 3}}}}, {Value: 42}},
			[]string{"M(0x0)", "string(0x1234, len=3)", "42"},
		},
		{"(s S) f()", []Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 1}, {Value: 2}}}}}, []string{"S{0x1, 0x2}"}},
		// A value of a named type that is not an aggregate is one word.
		{"f(i I, n int)", []Arg{{Value: 7}, {Value: 42}}, []string{"I(0x7)", "42"}},
		// Composite types are named at any depth.
		{
			"f(a [1][1]int, m map[string][]int, p *[]T)",
			[]Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 7}}}}}}}, {Value: 1}, {Value: 2}},
			[]string{"[1][1]int{0x7}", "map[string][]int(0x1)", "*[]T(0x2)"},
		},
		{
			"f(r <-chan int, s chan<- int, c chan (<-chan int), d chan<- <-chan int)",
			[]Arg{{Value: 1}, {Value: 2}, {Value: 3}, {Value: 4}},
			[]string{"<-chan int(0x1)", "chan<- int(0x2)", "chan (<-chan int)(0x3)", "chan<- <-chan int(0x4)"},
		},
		{
			"f(s ...[]int)",
			[]Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 1}, {Value: 2}, {Value: 3}}}}},
			[]string{"[][]int(0x1 len=2 cap=3)"},
		},
		{"(g G[T]) f(n int)", []Arg{{Value: 7}, {Value: 42}}, []string{"G[T](0x7)", "42"}},
		{"(g *G[K, V]) f()", []Arg{{Value: 7}}, []string{"*G[K,V](0x7)"}},
		{
			"f(l List[int], m Map[string, []T], q pkg.List[pkg.T])",
			[]Arg{{Value: 1}, {Value: 2}, {Value: 3}},
			[]string{"List[int](0x1)", "Map[string,[]T](0x2)", "List[T](0x3)"},
		},
		{"f(n (int), p *(T))", []Arg{{Value: 42}, {Value: 1}}, []string{"42", "*T(0x1)"}},
		{
			"f(a [N]int, b [2*N]int, c [len(x)-1]int, d [pkg.N]int)",
			[]Arg{{IsAggregate: true}, {IsAggregate: true}, {IsAggregate: true}, {IsAggregate: true}},
			[]string{"[N]int{}", "[2 * N]int{}", "[len(x) - 1]int{}", "[pkg.N]int{}"},
		},
		{
			"f(e interface{ Error() string }, a any, fn func(int) string)",
			[]Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 1}, {Value: 2}}}}, {IsAggregate: true, Fields: Args{Values: []Arg{{Value: 3}, {Value: 4}}}}, {Value: 5}},
			[]string{"interface{...}{0x1, 0x2}", "any{0x3, 0x4}", "func(0x5)"},
		},
		// Nested aggregates are flattened.
		{
			"f(s struct{ A struct{ B, C int }; D int }, n int)",
			[]Arg{
				{IsAggregate: true, Fields: Args{Values: []Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 1}, {Value: 2}}}}, {Value: 3}}}},
				{Value: 42},
			},
			[]string{"struct{...}{0x1, 0x2, 0x3}", "42"},
		},
		// The runtime stops printing after 10 words.
		{
			"f(s string)",
			[]Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 0x1234}}, Elided: true}}},
			[]string{"string{0x1234, ...}"},
		},
		{
			"f(s struct{ N int }, e struct{})",
			[]Arg{{IsAggregate: true, Fields: Args{Elided: true}}},
			[]string{"struct{...}{...}"},
		},
		{
			"f(a [2]string)",
			[]Arg{{IsAggregate: true, Fields: Args{Values: []Arg{
				{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 0x1234}, {Value: 3}}}},
				{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 0x5678}}, Elided: true}},
			}}}},
			[]string{"[2]string{0x1234, 0x3, 0x5678, ...}"},
		},
		// The runtime prints _ for a word at a frame offset too large.
		{
			"f(s string, n int)",
			[]Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 0x1234}, {IsOffsetTooLarge: true}}}}, {IsOffsetTooLarge: true}},
			[]string{"string(0x1234, len=_)", "_"},
		},
		// The source does not match the trace.
		{"f(n int)", []Arg{{Value: 42}, {IsAggregate: true}, {Value: 43}}, []string{"42", "{}", "0x2b"}},
		{"f(n int)", []Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 42}}}}}, []string{"int{0x2a}"}},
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
