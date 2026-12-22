// Copyright 2015 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Tests functions, calls, their links, signatures, arguments, and goroutines.

package stack

import (
	"encoding/binary"
	"flag"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"html/template"
	"io"
	"log"
	"math/bits"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"runtime"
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
				"main.main.func1",
				Func{
					Complete:   "main.main.func1",
					ImportPath: "main",
					DirName:    "main",
					Name:       "main.func1",
					IsPkgMain:  true,
				},
			},
			{
				"_cgoexp_02303fd3a117_goCrash",
				Func{
					Complete: "_cgoexp_02303fd3a117_goCrash",
					Name:     "_cgoexp_02303fd3a117_goCrash",
				},
			},
			{
				"example.com/probe/lib._Cfunc_callGo",
				Func{
					Complete:   "example.com/probe/lib._Cfunc_callGo",
					ImportPath: "example.com/probe/lib",
					DirName:    "lib",
					Name:       "_Cfunc_callGo",
				},
			},
			{
				"runtime.init.7",
				Func{
					Complete:   "runtime.init.7",
					ImportPath: "runtime",
					DirName:    "runtime",
					Name:       "init.7",
				},
			},
			{
				"example.com/probe/lib.Closures.func1",
				Func{
					Complete:   "example.com/probe/lib.Closures.func1",
					ImportPath: "example.com/probe/lib",
					DirName:    "lib",
					Name:       "Closures.func1",
				},
			},
			{
				"example.com/probe/lib.Closures.func1.1",
				Func{
					Complete:   "example.com/probe/lib.Closures.func1.1",
					ImportPath: "example.com/probe/lib",
					DirName:    "lib",
					Name:       "Closures.func1.1",
				},
			},
			{
				"example.com/probe/lib.Gen[...]",
				Func{
					Complete:   "example.com/probe/lib.Gen[...]",
					ImportPath: "example.com/probe/lib",
					DirName:    "lib",
					Name:       "Gen[...]",
					IsExported: true,
				},
			},
			{
				"example.com/probe/lib.gen[...]",
				Func{
					Complete:   "example.com/probe/lib.gen[...]",
					ImportPath: "example.com/probe/lib",
					DirName:    "lib",
					Name:       "gen[...]",
				},
			},
			// Race detector form.
			{
				"example.com/probe/lib.Gen2[go.shape.int]",
				Func{
					Complete:   "example.com/probe/lib.Gen2[go.shape.int]",
					ImportPath: "example.com/probe/lib",
					DirName:    "lib",
					Name:       "Gen2[go.shape.int]",
					IsExported: true,
				},
			},
			{
				"example.com/probe/lib.(*G[...]).M",
				Func{
					Complete:   "example.com/probe/lib.(*G[...]).M",
					ImportPath: "example.com/probe/lib",
					DirName:    "lib",
					Name:       "(*G[...]).M",
					IsExported: true,
				},
			},
			// Range-over-func loop bodies.
			{
				"example.com/probe/lib.RangeBody-range1",
				Func{
					Complete:   "example.com/probe/lib.RangeBody-range1",
					ImportPath: "example.com/probe/lib",
					DirName:    "lib",
					Name:       "RangeBody-range1",
				},
			},
			{
				"example.com/probe/lib.RangeBody-range1-range1",
				Func{
					Complete:   "example.com/probe/lib.RangeBody-range1-range1",
					ImportPath: "example.com/probe/lib",
					DirName:    "lib",
					Name:       "RangeBody-range1-range1",
				},
			},
			{
				"example.com/probe/lib.GenRange[...]-range1",
				Func{
					Complete:   "example.com/probe/lib.GenRange[...]-range1",
					ImportPath: "example.com/probe/lib",
					DirName:    "lib",
					Name:       "GenRange[...]-range1",
				},
			},
			{
				"example.com/probe/lib.(*T).PRng-range1",
				Func{
					Complete:   "example.com/probe/lib.(*T).PRng-range1",
					ImportPath: "example.com/probe/lib",
					DirName:    "lib",
					Name:       "(*T).PRng-range1",
				},
			},
			// Race detector forms whose type argument holds an import path.
			{
				"example.com/probe/lib.GenP[go.shape.struct { example.com/probe/lib.x int }]",
				Func{
					Complete:   "example.com/probe/lib.GenP[go.shape.struct { example.com/probe/lib.x int }]",
					ImportPath: "example.com/probe/lib",
					DirName:    "lib",
					Name:       "GenP[go.shape.struct { example.com/probe/lib.x int }]",
					IsExported: true,
				},
			},
			{
				"example.com/probe/lib.GenP[go.shape.struct { example.com/probe/lib.y *example.com/probe/lib.P }]",
				Func{
					Complete:   "example.com/probe/lib.GenP[go.shape.struct { example.com/probe/lib.y *example.com/probe/lib.P }]",
					ImportPath: "example.com/probe/lib",
					DirName:    "lib",
					Name:       "GenP[go.shape.struct { example.com/probe/lib.y *example.com/probe/lib.P }]",
					IsExported: true,
				},
			},
			{
				"example.com/probe/lib.GenE[go.shape.struct { example.com/probe/a%2eb.x int }]",
				Func{
					Complete:   "example.com/probe/lib.GenE[go.shape.struct { example.com/probe/a.b.x int }]",
					ImportPath: "example.com/probe/lib",
					DirName:    "lib",
					Name:       "GenE[go.shape.struct { example.com/probe/a.b.x int }]",
					IsExported: true,
				},
			},
			// Equality and hash functions that the compiler generates, from Go 1.27 then Go 1.24.
			{
				"type:.eq.M8ES",
				Func{
					Complete:   "type:.eq.M8ES",
					ImportPath: "type:",
					DirName:    "type:",
					Name:       "eq.M8ES",
				},
			},
			{
				"type:.hash.M8ES",
				Func{
					Complete:   "type:.hash.M8ES",
					ImportPath: "type:",
					DirName:    "type:",
					Name:       "hash.M8ES",
				},
			},
			{
				"type:.eq.example.com/probe/alg.Pair",
				Func{
					Complete:   "type:.eq.example.com/probe/alg.Pair",
					ImportPath: "type:",
					DirName:    "type:",
					Name:       "eq.example.com/probe/alg.Pair",
				},
			},
			{
				"type:.eq.[...]example.com/probe/alg.Pair",
				Func{
					Complete:   "type:.eq.[...]example.com/probe/alg.Pair",
					ImportPath: "type:",
					DirName:    "type:",
					Name:       "eq.[...]example.com/probe/alg.Pair",
				},
			},
			{
				"type:.hash.example.com/probe/alg.Pair",
				Func{
					Complete:   "type:.hash.example.com/probe/alg.Pair",
					ImportPath: "type:",
					DirName:    "type:",
					Name:       "hash.example.com/probe/alg.Pair",
				},
			},
			// Methods of unnamed structs, from the race detector then from a
			// traceback, which cuts from the first '[' to the last ']'.
			{
				"go:(*struct { example.com/probe/lib.T }).M",
				Func{
					Complete:   "go:(*struct { example.com/probe/lib.T }).M",
					ImportPath: "go:",
					DirName:    "go:",
					Name:       "(*struct { example.com/probe/lib.T }).M",
					IsExported: true,
				},
			},
			{
				"go:(*struct { example.com/probe/a%2eb.T }).example.com/probe/a%2eb.m",
				Func{
					Complete:   "go:(*struct { example.com/probe/a.b.T }).example.com/probe/a.b.m",
					ImportPath: "go:",
					DirName:    "go:",
					Name:       "(*struct { example.com/probe/a.b.T }).example.com/probe/a.b.m",
				},
			},
			{
				`go:(*struct { example.com/probe/lib.T "json:\"%d[x]\""; main.x int }).M`,
				Func{
					Complete:   `go:(*struct { example.com/probe/lib.T "json:\"%d[x]\""; main.x int }).M`,
					ImportPath: "go:",
					DirName:    "go:",
					Name:       `(*struct { example.com/probe/lib.T "json:\"%d[x]\""; main.x int }).M`,
					IsExported: true,
				},
			},
			{
				`go:(*struct { example.com/probe/a%2eb.T "x:\"[\"" }).example.com/probe/a%2eb.m`,
				Func{
					Complete:   `go:(*struct { example.com/probe/a.b.T "x:\"[\"" }).example.com/probe/a.b.m`,
					ImportPath: "go:",
					DirName:    "go:",
					Name:       `(*struct { example.com/probe/a.b.T "x:\"[\"" }).example.com/probe/a.b.m`,
				},
			},
			{
				"go:(*struct { G = example.com/probe/lib.G[...] }).M",
				Func{
					Complete:   "go:(*struct { G = example.com/probe/lib.G[...] }).M",
					ImportPath: "go:",
					DirName:    "go:",
					Name:       "(*struct { G = example.com/probe/lib.G[...] }).M",
					IsExported: true,
				},
			},
			// Escapes of import paths: '+' is not escaped; ' ', '%', '"' and
			// non-ASCII bytes are.
			{
				"example.com/probe/c++.F",
				Func{
					Complete:   "example.com/probe/c++.F",
					ImportPath: "example.com/probe/c++",
					DirName:    "c++",
					Name:       "F",
					IsExported: true,
				},
			},
			{
				"ex/a%20b.Gen[go.shape.struct { ex/a%20b.n int }]",
				Func{
					Complete:   "ex/a b.Gen[go.shape.struct { ex/a b.n int }]",
					ImportPath: "ex/a b",
					DirName:    "a b",
					Name:       "Gen[go.shape.struct { ex/a b.n int }]",
					IsExported: true,
				},
			},
			{
				"ex/a%25b.(*T).M",
				Func{
					Complete:   "ex/a%b.(*T).M",
					ImportPath: "ex/a%b",
					DirName:    "a%b",
					Name:       "(*T).M",
					IsExported: true,
				},
			},
			{
				"ex/a%22b.F",
				Func{
					Complete:   `ex/a"b.F`,
					ImportPath: `ex/a"b`,
					DirName:    `a"b`,
					Name:       "F",
					IsExported: true,
				},
			},
			{
				"ex/%c3%b9tf.F",
				Func{
					Complete:   "ex/ùtf.F",
					ImportPath: "ex/ùtf",
					DirName:    "ùtf",
					Name:       "F",
					IsExported: true,
				},
			},
			// A '%' in a struct tag is not an escape.
			{
				`example.com/probe/lib.Gen[go.shape.struct { X int "x:\"%2e\" y:\"%zz\" z:\"100%\"" }]`,
				Func{
					Complete:   `example.com/probe/lib.Gen[go.shape.struct { X int "x:\"%2e\" y:\"%zz\" z:\"100%\"" }]`,
					ImportPath: "example.com/probe/lib",
					DirName:    "lib",
					Name:       `Gen[go.shape.struct { X int "x:\"%2e\" y:\"%zz\" z:\"100%\"" }]`,
					IsExported: true,
				},
			},
			// Only lower case hexadecimal digits are an escape.
			{
				"ex/a%2Eb%2.F",
				Func{
					Complete:   "ex/a%2Eb%2.F",
					ImportPath: "ex/a%2Eb%2",
					DirName:    "a%2Eb%2",
					Name:       "F",
					IsExported: true,
				},
			},
			// A struct tag holding brackets, a dash and escaped quotes.
			{
				`example.com/probe/alg.gen[go.shape.struct { X int "re:\"a].B\" x:\"[-\\\"]\"" }]`,
				Func{
					Complete:   `example.com/probe/alg.gen[go.shape.struct { X int "re:\"a].B\" x:\"[-\\\"]\"" }]`,
					ImportPath: "example.com/probe/alg",
					DirName:    "alg",
					Name:       `gen[go.shape.struct { X int "re:\"a].B\" x:\"[-\\\"]\"" }]`,
				},
			},
			{
				"example.com/probe/lib.T.Boom2-fm",
				Func{
					Complete:   "example.com/probe/lib.T.Boom2-fm",
					ImportPath: "example.com/probe/lib",
					DirName:    "lib",
					Name:       "T.Boom2-fm",
					IsExported: true,
				},
			},
			{
				"example.com/probe/lib.Ünïcode",
				Func{
					Complete:   "example.com/probe/lib.Ünïcode",
					ImportPath: "example.com/probe/lib",
					DirName:    "lib",
					Name:       "Ünïcode",
					IsExported: true,
				},
			},
			{
				"example.com/probe/lib.שלום",
				Func{
					Complete:   "example.com/probe/lib.שלום",
					ImportPath: "example.com/probe/lib",
					DirName:    "lib",
					Name:       "שלום",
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
	t.Run("symbol", func(t *testing.T) {
		t.Parallel()
		data := []struct {
			in   Func
			want template.URL
		}{
			{
				newFunc("github.com/mattn/go-colorable.(*NonColorable).Write"),
				"NonColorable.Write",
			},
			{
				newFunc("golang.org/x/sys/unix.Nanosleep"),
				"Nanosleep",
			},
			{
				Func{},
				"",
			},
			{
				// A command documents no function.
				newFunc("main.main"),
				"",
			},
			{
				newFunc("main.baz"),
				"",
			},
			{
				// An unexported type is not documented.
				newFunc("example.com/probe/lib.(*server).Serve"),
				"",
			},
			{
				newFunc("example.com/probe/lib.T.M-fm"),
				"",
			},
			{
				newFunc("example.com/probe/lib.Closures.func1"),
				"",
			},
			{
				newFunc("example.com/probe/lib.T.Gm[...]"),
				"T.Gm",
			},
			{
				newFunc("example.com/probe/lib.(*G[...]).Pm[...]"),
				"G.Pm",
			},
			{
				newFunc("example.com/probe/lib.Ä"),
				"%C3%84",
			},
			{
				newFunc("example.com/probe/lib.Gen[...]"),
				"Gen",
			},
			{
				newFunc("example.com/probe/lib.(*G[...]).M"),
				"G.M",
			},
			{
				newFunc("example.com/probe/lib.GenP[go.shape.struct { example.com/probe/lib.x int }]"),
				"GenP",
			},
			{
				newFunc(`example.com/probe/alg.Gen[go.shape.struct { X int "re:\"a].B\" x:\"[-\\\"]\"" }]`),
				"Gen",
			},
		}
		for i, line := range data {
			t.Run(strconv.Itoa(i), func(t *testing.T) {
				t.Parallel()
				if s := line.in.symbol(); s != line.want {
					t.Fatalf("%q != %q", s, line.want)
				}
			})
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
	t.Run("updateLocations", func(t *testing.T) {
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
				sn := &Snapshot{
					LocalGOROOT:   "/grlocal",
					RemoteGOROOT:  "/grremote",
					RemoteGOPATHs: map[string]string{"/gpremote": "/gplocal"},
					LocalGomods:   map[string]string{"/gomod": "example.com/foo"},
				}
				if !c.updateLocations(sn) {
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
	})
	ver := url.QueryEscape(runtime.Version())
	// The file URL of an absolute path is "file:///" followed by the path
	// without its leading '/', on Windows "c:/...".
	localURL := func(p string) template.URL {
		return template.URL("file:///" + strings.TrimPrefix(p, "/")) //nolint:gosec // Built from the test's paths.
	}
	modRoot := ""
	for r := range gomods {
		modRoot = r
	}
	links := []struct {
		name   string
		c      Call
		url    template.URL
		pkgURL template.URL
		loc    Location
	}{
		{
			"stdlib",
			newCallLocal(
				"net/http.(*Server).Serve",
				Args{},
				goroot+"/src/net/http/server.go",
				2933),
			template.URL("https://github.com/golang/go/blob/" + ver + "/src/net/http/server.go#L2933"), //nolint:gosec // Built from the local toolchain version.
			"https://pkg.go.dev/net/http#Server.Serve",
			Stdlib,
		},
		{
			// A test file is not documented.
			"stdlib_test",
			newCallLocal(
				"net/http_test.TestServe",
				Args{},
				goroot+"/src/net/http/serve_test.go",
				10),
			template.URL("https://github.com/golang/go/blob/" + ver + "/src/net/http/serve_test.go#L10"), //nolint:gosec // Built from the local toolchain version.
			"https://pkg.go.dev/net/http",
			Stdlib,
		},
		{
			// The runtime prints gopanic as "panic", without its package.
			"stdlib_panic",
			newCallLocal(
				"panic",
				Args{},
				goroot+"/src/runtime/panic.go",
				800),
			template.URL("https://github.com/golang/go/blob/" + ver + "/src/runtime/panic.go#L800"), //nolint:gosec // Built from the local toolchain version.
			"https://pkg.go.dev/runtime",
			Stdlib,
		},
		{
			// The standard library vendors golang.org/x/net.
			"stdlib_vendor",
			newCallLocal(
				"vendor/golang.org/x/net/idna.ToASCII",
				Args{},
				goroot+"/src/vendor/golang.org/x/net/idna/idna.go",
				48),
			template.URL("https://github.com/golang/go/blob/" + ver + "/src/vendor/golang.org/x/net/idna/idna.go#L48"), //nolint:gosec // Built from the local toolchain version.
			"https://pkg.go.dev/golang.org/x/net/idna#ToASCII",
			Stdlib,
		},
		{
			// A //go:linkname directive places time.Sleep in runtime.
			"stdlib_linkname",
			newCallLocal(
				"time.Sleep",
				Args{},
				goroot+"/src/runtime/time.go",
				300),
			template.URL("https://github.com/golang/go/blob/" + ver + "/src/runtime/time.go#L300"), //nolint:gosec // Built from the local toolchain version.
			"https://pkg.go.dev/time#Sleep",
			Stdlib,
		},
		{
			"gomodref",
			newCallLocal(
				"github.com/mattn/go-colorable.(*NonColorable).Write",
				Args{},
				gopath+"/pkg/mod/github.com/mattn/go-colorable@v0.1.6/noncolorable.go",
				30),
			"https://github.com/mattn/go-colorable/blob/v0.1.6/noncolorable.go#L30",
			"https://pkg.go.dev/github.com/mattn/go-colorable@v0.1.6#NonColorable.Write",
			GoPkg,
		},
		{
			// The module cache escapes upper case letters.
			"gomodref_upper",
			newCallLocal(
				"github.com/BurntSushi/toml.Unmarshal",
				Args{},
				gopath+"/pkg/mod/github.com/!burnt!sushi/toml@v1.3.2/decode.go",
				10),
			"https://github.com/BurntSushi/toml/blob/v1.3.2/decode.go#L10",
			"https://pkg.go.dev/github.com/BurntSushi/toml@v1.3.2#Unmarshal",
			GoPkg,
		},
		{
			"gomodref_with_dot",
			newCallLocal(
				"gopkg.in/fsnotify%2ev1.NewWatcher",
				Args{},
				gopath+"/pkg/mod/gopkg.in/fsnotify.v1@v1.4.7/inotify.go",
				59),
			localURL(gopath + "/pkg/mod/gopkg.in/fsnotify.v1@v1.4.7/inotify.go"),
			"https://pkg.go.dev/gopkg.in/fsnotify.v1@v1.4.7#NewWatcher",
			GoPkg,
		},
		{
			"gomod_commit_ref",
			newCallLocal(
				"golang.org/x/sys/unix.Nanosleep",
				Args{},
				gopath+"/pkg/mod/golang.org/x/sys@v0.0.0-20200223170610-d5e6a3e2c0ae/unix/zsyscall_linux_amd64.go",
				1160),
			"https://github.com/golang/sys/blob/d5e6a3e2c0ae/unix/zsyscall_linux_amd64.go#L1160",
			"https://pkg.go.dev/golang.org/x/sys@v0.0.0-20200223170610-d5e6a3e2c0ae/unix#Nanosleep",
			GoPkg,
		},
		{
			"gomod_tag",
			newCallLocal(
				"golang.org/x/sys/unix.Nanosleep",
				Args{},
				gopath+"/pkg/mod/golang.org/x/sys@v0.51.0/unix/zsyscall_linux.go",
				1344),
			"https://github.com/golang/sys/blob/v0.51.0/unix/zsyscall_linux.go#L1344",
			"https://pkg.go.dev/golang.org/x/sys@v0.51.0/unix#Nanosleep",
			GoPkg,
		},
		{
			// A pseudo-version after a tag.
			"gomod_pseudo_patch",
			newCallLocal(
				"github.com/davecgh/go-spew/spew.Fdump",
				Args{},
				gopath+"/pkg/mod/github.com/davecgh/go-spew@v1.1.2-0.20180830191138-d8f796af33cc/spew/dump.go",
				473),
			"https://github.com/davecgh/go-spew/blob/d8f796af33cc/spew/dump.go#L473",
			"https://pkg.go.dev/github.com/davecgh/go-spew@v1.1.2-0.20180830191138-d8f796af33cc/spew#Fdump",
			GoPkg,
		},
		{
			// A pseudo-version after a pre-release tag.
			"gomod_pseudo_pre",
			newCallLocal(
				"github.com/go-logr/logr.Logger.Info",
				Args{},
				gopath+"/pkg/mod/github.com/go-logr/logr@v1.0.0-rc1.0.20210529001739-aca71de1e194/logr.go",
				207),
			"https://github.com/go-logr/logr/blob/aca71de1e194/logr.go#L207",
			"https://pkg.go.dev/github.com/go-logr/logr@v1.0.0-rc1.0.20210529001739-aca71de1e194#Logger.Info",
			GoPkg,
		},
		{
			// A module without go.mod at a major version above 1.
			"gomod_incompatible",
			newCallLocal(
				"github.com/dgrijalva/jwt-go.Parse",
				Args{},
				gopath+"/pkg/mod/github.com/dgrijalva/jwt-go@v3.2.0+incompatible/token.go",
				89),
			"https://github.com/dgrijalva/jwt-go/blob/v3.2.0/token.go#L89",
			"https://pkg.go.dev/github.com/dgrijalva/jwt-go@v3.2.0+incompatible#Parse",
			GoPkg,
		},
		{
			// The tag of a nested module is prefixed with its directory.
			"gomod_nested",
			newCallLocal(
				"github.com/charmbracelet/x/ansi.Execute",
				Args{},
				gopath+"/pkg/mod/github.com/charmbracelet/x/ansi@v0.12.0/ansi.go",
				10),
			"https://github.com/charmbracelet/x/blob/ansi/v0.12.0/ansi/ansi.go#L10",
			"https://pkg.go.dev/github.com/charmbracelet/x/ansi@v0.12.0#Execute",
			GoPkg,
		},
		{
			"gomod_nested_pseudo",
			newCallLocal(
				"golang.org/x/exp/typeparams.NormalTerms",
				Args{},
				gopath+"/pkg/mod/golang.org/x/exp/typeparams@v0.0.0-20260811152304-ee035b5b010f/normalize.go",
				78),
			"https://github.com/golang/exp/blob/ee035b5b010f/typeparams/normalize.go#L78",
			"https://pkg.go.dev/golang.org/x/exp/typeparams@v0.0.0-20260811152304-ee035b5b010f#NormalTerms",
			GoPkg,
		},
		{
			// A module with a major version suffix is in that directory or at the
			// root of another branch.
			"gomod_major",
			newCallLocal(
				"github.com/go-chi/chi/v5.(*Mux).ServeHTTP",
				Args{},
				gopath+"/pkg/mod/github.com/go-chi/chi/v5@v5.1.0/mux.go",
				90),
			localURL(gopath + "/pkg/mod/github.com/go-chi/chi/v5@v5.1.0/mux.go"),
			"https://pkg.go.dev/github.com/go-chi/chi/v5@v5.1.0#Mux.ServeHTTP",
			GoPkg,
		},
		{
			// A package main in a module is a command; its functions are not
			// documented.
			"gomod_main",
			newCallLocal(
				"main.main",
				Args{},
				modRoot+"/cmd/panic/main.go",
				10),
			localURL(modRoot + "/cmd/panic/main.go"),
			"https://pkg.go.dev/github.com/maruel/panicparse/v2/cmd/panic",
			GoMod,
		},
		{
			// A module's vendor directory records no version.
			"gomod_vendor",
			newCallLocal(
				"golang.org/x/sys/unix.Nanosleep",
				Args{},
				modRoot+"/vendor/golang.org/x/sys/unix/zsyscall_linux.go",
				10),
			localURL(modRoot + "/vendor/golang.org/x/sys/unix/zsyscall_linux.go"),
			"https://pkg.go.dev/golang.org/x/sys/unix#Nanosleep",
			GoMod,
		},
		{
			"vendor",
			newCallLocal(
				"github.com/maruel/panicparse/vendor/golang.org/x/sys/unix.Nanosleep",
				Args{},
				gopath+"/src/github.com/maruel/panicparse/vendor/golang.org/x/sys/unix/zsyscall_linux_amd64.go",
				1100),
			"https://github.com/golang/sys/blob/HEAD/unix/zsyscall_linux_amd64.go#L1100",
			"https://pkg.go.dev/golang.org/x/sys/unix#Nanosleep",
			GOPATH,
		},
		{
			// A module path starts with a domain name.
			"gomod_no_domain",
			func() Call {
				c := newCall("probe/lib.F", Args{}, "/src/probe/lib/lib.go", 3)
				c.updateLocations(&Snapshot{LocalGOROOT: goroot, RemoteGOROOT: goroot, RemoteGOPATHs: gopaths, LocalGomods: map[string]string{"/src/probe": "probe"}})
				return c
			}(),
			"file:///src/probe/lib/lib.go",
			"",
			GoMod,
		},
		{
			"cgo_stdlib",
			func() Call {
				c := newCCall("runtime.asmcgocall", goroot+"/src/runtime/asm_amd64.s", 970, 0x47e043)
				c.updateLocations(localRoots())
				return c
			}(),
			template.URL("https://github.com/golang/go/blob/" + ver + "/src/runtime/asm_amd64.s#L970"), //nolint:gosec // Built from the local toolchain version.
			"",
			Stdlib,
		},
		{
			// The main of a test binary has no source and no documentation.
			"testmain",
			newCall("main.main", Args{}, "_testmain.go", 48),
			"",
			"",
			Stdlib,
		},
		{
			// Without path guessing, the location of the standard library is
			// unknown.
			"unknown_stdlib",
			newCall("net/http.(*Server).Serve", Args{}, "/goroot/src/net/http/server.go", 2933),
			"file:///goroot/src/net/http/server.go",
			"https://pkg.go.dev/net/http#Server.Serve",
			LocationUnknown,
		},
		{
			"unknown_stdlib_vendor",
			newCall("vendor/golang.org/x/net/idna.ToASCII", Args{}, "/goroot/src/vendor/golang.org/x/net/idna/idna.go", 48),
			"file:///goroot/src/vendor/golang.org/x/net/idna/idna.go",
			"https://pkg.go.dev/golang.org/x/net/idna#ToASCII",
			LocationUnknown,
		},
		{
			"unknown_stdlib_linkname",
			newCall("time.Sleep", Args{}, "/goroot/src/runtime/time.go", 363),
			"file:///goroot/src/runtime/time.go",
			"https://pkg.go.dev/time#Sleep",
			LocationUnknown,
		},
		{
			"unknown_stdlib_windows",
			newCall("runtime.main", Args{}, "C:/Program Files/Go/src/runtime/proc.go", 283),
			"file:///C:/Program%20Files/Go/src/runtime/proc.go",
			"https://pkg.go.dev/runtime",
			LocationUnknown,
		},
		{
			// A module without domain name, whose sources are not on this host.
			"unknown_no_domain",
			newCall("probe/lib.F", Args{}, "/work/probe/lib/lib.go", 3),
			"file:///work/probe/lib/lib.go",
			"",
			LocationUnknown,
		},
		{
			"unknown_autogenerated",
			newCall("runtime.cgocallbackg", Args{}, "<autogenerated>", 1),
			"",
			"https://pkg.go.dev/runtime",
			LocationUnknown,
		},
		{
			"trimpath_stdlib",
			newCall("net/http.HandlerFunc.ServeHTTP", Args{}, "net/http/server.go", 2322),
			"",
			"https://pkg.go.dev/net/http#HandlerFunc.ServeHTTP",
			LocationUnknown,
		},
		{
			"trimpath_stdlib_linkname",
			newCall("time.Sleep", Args{}, "runtime/time.go", 363),
			"",
			"https://pkg.go.dev/time#Sleep",
			LocationUnknown,
		},
		{
			"trimpath_no_domain",
			newCall("probe/lib.F", Args{}, "probe/lib/lib.go", 3),
			"",
			"",
			LocationUnknown,
		},
		{
			"trimpath_module",
			newCall("github.com/go-chi/chi/v5.(*Mux).ServeHTTP", Args{}, "github.com/go-chi/chi/v5@v5.1.0/mux.go", 90),
			"",
			"https://pkg.go.dev/github.com/go-chi/chi/v5#Mux.ServeHTTP",
			LocationUnknown,
		},
		{
			"unknown_main",
			newCall("main.main", Args{}, "/src/x/main.go", 10),
			"file:///src/x/main.go",
			"",
			LocationUnknown,
		},
		{
			"unknown_test",
			newCall("example.com/x.TestF", Args{}, "/src/x/x_test.go", 10),
			"file:///src/x/x_test.go",
			"https://pkg.go.dev/example.com/x",
			LocationUnknown,
		},
		{
			"unknown_external_test",
			newCall("example.com/x_test.TestF", Args{}, "/src/x/x_test.go", 10),
			"file:///src/x/x_test.go",
			"https://pkg.go.dev/example.com/x",
			LocationUnknown,
		},
		{
			"command_line_arguments",
			newCall("command-line-arguments.TestF", Args{}, "/src/x/x_test.go", 10),
			"file:///src/x/x_test.go",
			"",
			LocationUnknown,
		},
		{
			"type_eq",
			newCall("type:.eq.example.com/x.T", Args{}, "<autogenerated>", 1),
			"",
			"",
			LocationUnknown,
		},
		{
			"cgoexp",
			newCall("_cgoexp_59b7d193c247_goCb", Args{}, "_cgo_gotypes.go", 70),
			"",
			"",
			LocationUnknown,
		},
		{
			// -trimpath prints a path relative to its module.
			"trimpath",
			newCall("main.crash", Args{}, "main.go", 4),
			"",
			"",
			LocationUnknown,
		},
		{
			"escaped",
			newCall("example.com/x.F", Args{}, "/src/a b/x.go", 4),
			"file:///src/a%20b/x.go",
			"https://pkg.go.dev/example.com/x#F",
			LocationUnknown,
		},
		{
			"windows",
			Call{RemoteSrcPath: "c:/random.go"},
			"file:///c:/random.go",
			"",
			LocationUnknown,
		},
		{
			"windows_local",
			Call{LocalSrcPath: "c:/random.go"},
			"file:///c:/random.go",
			"",
			LocationUnknown,
		},
		{
			// The functions that cgo generates in a package of the standard library.
			"cgo_gotypes_stdlib",
			newCall("os/user._Cfunc_sysconf", Args{}, "_cgo_gotypes.go", 183),
			"",
			"https://pkg.go.dev/os/user",
			LocationUnknown,
		},
		{
			"cgo_gotypes_net",
			newCall("net._C2func_getaddrinfo", Args{}, "_cgo_gotypes.go", 109),
			"",
			"https://pkg.go.dev/net",
			LocationUnknown,
		},
		{
			// GOEXPERIMENT=boringcrypto.
			"cgo_gotypes_boring",
			newCall("crypto/internal/boring._Cfunc__goboringcrypto_RSA_generate_key_fips", Args{}, "_cgo_gotypes.go", 1277),
			"",
			"https://pkg.go.dev/crypto/internal/boring",
			LocationUnknown,
		},
		{
			// The functions that cgo generates in a package without domain name.
			"cgo_gotypes_no_domain",
			newCall("probe/lib._Cfunc_crash", Args{}, "_cgo_gotypes.go", 46),
			"",
			"",
			LocationUnknown,
		},
		{
			"src_no_dir",
			newCall("app.F", Args{}, "/src/lib.go", 3),
			"file:///src/lib.go",
			"",
			LocationUnknown,
		},
		{
			"autogenerated_no_domain",
			newCall("app/lib.T.M-fm", Args{}, "<autogenerated>", 1),
			"",
			"",
			LocationUnknown,
		},
		{
			"autogenerated_stdlib",
			newCall("bytes.(*Buffer).Len-fm", Args{}, "<autogenerated>", 1),
			"",
			"https://pkg.go.dev/bytes",
			LocationUnknown,
		},
		{
			// A value method called through a nil pointer panics in its wrapper,
			// the only frame of the method.
			"autogenerated_nil_stdlib",
			newCall("time.(*Time).String", Args{}, "<autogenerated>", 1),
			"",
			"https://pkg.go.dev/time#Time.String",
			LocationUnknown,
		},
		{
			"autogenerated_nil_no_domain",
			newCall("probe/lib.(*T).M", Args{}, "<autogenerated>", 1),
			"",
			"",
			LocationUnknown,
		},
		{
			// A package named like one of the standard library has a link that
			// does not resolve.
			"no_domain_std_name",
			newCall("log/x.F", Args{}, "/work/log/x/x.go", 3),
			"file:///work/log/x/x.go",
			"https://pkg.go.dev/log/x#F",
			LocationUnknown,
		},
		{
			// The toolchain is built with -trimpath.
			"toolchain",
			newCall("cmd/compile/internal/gc.Main", Args{}, "cmd/compile/internal/gc/main.go", 218),
			"",
			"https://pkg.go.dev/cmd/compile/internal/gc#Main",
			LocationUnknown,
		},
		{
			"empty_path",
			newCall("runtime/debug.Stack", Args{}, "", 0),
			"",
			"https://pkg.go.dev/runtime/debug#Stack",
			LocationUnknown,
		},
		{
			"unavailable",
			Call{RemoteSrcPath: "<unavailable>"},
			"",
			"",
			LocationUnknown,
		},
		{
			"empty",
			Call{},
			"",
			"",
			LocationUnknown,
		},
	}
	t.Run("pkgURL", func(t *testing.T) {
		t.Parallel()
		t.Run("std", func(t *testing.T) {
			t.Parallel()
			out, err := exec.CommandContext(t.Context(), "go", "list", "std", "cmd").Output()
			if err != nil {
				t.Fatal(err)
			}
			for p := range strings.FieldsSeq(string(out)) {
				first, _, _ := strings.Cut(p, "/")
				if _, ok := stdFirst[first]; !ok {
					t.Errorf("add %q of %q to stdFirst", first, p)
				}
			}
		})
		for i, line := range links {
			t.Run(fmt.Sprintf("%d-%s", i, line.name), func(t *testing.T) {
				t.Parallel()
				if link := line.c.pkgURL(); link != line.pkgURL {
					t.Errorf("%q != %q", link, line.pkgURL)
				}
			})
		}
	})
	t.Run("srcURL", func(t *testing.T) {
		t.Parallel()
		for i, line := range links {
			t.Run(fmt.Sprintf("%d-%s", i, line.name), func(t *testing.T) {
				t.Parallel()
				if link := line.c.srcURL(); link != line.url {
					t.Errorf("%q != %q", link, line.url)
				}
				if line.c.Location != line.loc {
					t.Errorf("%s != %s", line.loc, line.c.Location)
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
		// cmp.Diff takes exponential time in the depth of nested aggregates.
		if !reflect.DeepEqual(want.Values, call.Args.Values) {
			t.Fatalf("trace values mutated (-want +got):\n%s", cmp.Diff(want.Values, call.Args.Values))
		}
	})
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
	goroot  string
	gopaths map[string]string
	gopath  string
	gomods  map[string]string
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

// regabiArgs reports whether the toolchain passes arguments in registers on
// runtime.GOARCH. ParseGOEXPERIMENT in $GOROOT/src/internal/buildcfg/exp.go
// forces regabiargs on for these GOARCH values and off for the others.
func regabiArgs() bool {
	switch runtime.GOARCH {
	case "amd64", "arm64", "loong64", "ppc64", "ppc64le", "riscv64", "s390x":
		return true
	}
	return false
}

// newCCall returns a frame of code outside Go that a cgo symbolizer named f.
func newCCall(f, s string, l int, pc uint64) Call {
	c := Call{Func: Func{Complete: f, Name: f}, PC: pc}
	c.init(s, l)
	return c
}

// localRoots returns the roots that path guessing finds for this module.
func localRoots() *Snapshot {
	return &Snapshot{LocalGOROOT: goroot, RemoteGOROOT: goroot, RemoteGOPATHs: gopaths, LocalGomods: gomods}
}

func newCallLocal(f string, a Args, s string, l int) Call {
	c := newCall(f, a, s, l)
	r := c.updateLocations(localRoots())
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

// compareGoroutinesAnyPtr is compareGoroutines, except that an expected
// pointer argument without a value matches any address: addresses differ
// between builds and runs.
//
// Warning: it mutates got.
func compareGoroutinesAnyPtr(t *testing.T, want, got []*Goroutine) {
	if len(want) == len(got) {
		for i, w := range want {
			zapAnyPtr(&w.Stack, &got[i].Stack)
		}
	}
	compareGoroutines(t, want, got)
}

// zapAnyPtr sets to 0 each address in got that want expects as a pointer
// without a value, in the argument values and in the processed text.
func zapAnyPtr(want, got *Stack) {
	if len(want.Calls) != len(got.Calls) {
		return
	}
	for i := range got.Calls {
		a := &got.Calls[i].Args
		for _, v := range zapAnyPtrValues(want.Calls[i].Args.Values, a.Values) {
			re := regexp.MustCompile(`\b0x` + strconv.FormatUint(v, 16) + `\b`)
			for j, p := range a.Processed {
				a.Processed[j] = re.ReplaceAllLiteralString(p, "0x0")
			}
		}
	}
}

// zapAnyPtrValues sets to 0 each address in got that want expects as a
// pointer without a value, and returns the addresses.
func zapAnyPtrValues(want, got []Arg) []uint64 {
	if len(want) != len(got) {
		return nil
	}
	var ptrs []uint64
	for i := range got {
		w, g := &want[i], &got[i]
		if w.IsAggregate && g.IsAggregate {
			ptrs = append(ptrs, zapAnyPtrValues(w.Fields.Values, g.Fields.Values)...)
		}
		if w.IsPtr && w.Value == 0 && g.IsPtr {
			ptrs = append(ptrs, g.Value)
			g.Value = 0
		}
	}
	return ptrs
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
					Func:          newFunc("main.mainImpl.func1"),
					Args:          Args{Values: []Arg{{Value: 0x11000000}, {Value: 2}}},
					RemoteSrcPath: "/gopath/src/github.com/maruel/panicparse/stack/stack.go",
					Line:          72,
				},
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
				{
					Func:          newFunc("foo.DoStuff"),
					Args:          Args{Values: []Arg{{Value: 0x11000000}, {Value: 2}}},
					RemoteSrcPath: "/gopath/src/foo/bar.go",
					Line:          72,
				},
				{
					Func: newFunc("foo.doStuffInternal"),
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
// through type declarations, nested and elided aggregates, stale words, and
// traces that do not match the source. It also seeds FuzzCall.
func augmentCases() []augmentCase {
	wantInt := "1311768467015204864"
	if strconv.IntSize == 32 {
		wantInt = "-2147483648"
	}
	w := func(v uint64) Arg { return Arg{Value: v} }
	stale := func(v uint64) Arg { return Arg{Value: v, IsInaccurate: true} }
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
		// The runtime marks a word stale with "?": it keeps its raw value. Captured
		// from go1.27.5 and go1.24.0 on amd64.
		{
			"func f(s string, n int) {}",
			[]Arg{agg(w(0x4830f5), stale(0)), stale(5)},
			[]string{"string(0x4830f5, len=0x0?)", "0x5?"},
		},
		{
			"func f(a complex128, b complex64) {}",
			[]Arg{agg(w(0x3ff0000000000000), stale(0)), agg(stale(0), w(0xc0800000))},
			[]string{"complex128{0x3ff0000000000000, 0x0?}", "complex64{0x0?, 0xc0800000}"},
		},
		// A struct holding a stale complex number decodes its fields. Captured from
		// go1.27.5 on amd64.
		{
			"type T struct { C complex64; N int; S string }; func f(v T) {}",
			[]Arg{agg(agg(stale(0), stale(0)), stale(0), agg(stale(0x4840f5), stale(0)))},
			[]string{"T{complex64{0x0?, 0x0?}, 0x0?, string(0x4840f5?, len=0x0?)}"},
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
		{"func f(n int) {}", []Arg{w(42), agg(w(0x4830f5), stale(0)), stale(5)}, []string{"42", "{0x4830f5, 0?}", "5?"}},
		{"func f(n int) {}", []Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 42}}}}}, []string{"int{0x2a}"}},
	}
}

// fuzzTree is an argument tree encoded for FuzzCall, one operation per byte so
// that a single byte mutation adds or removes a value. The low 2 bits select the
// operation. A word has the fuzzOffsetTooLarge and fuzzStale flags and, from
// bit 4, the number of little-endian value bytes that follow it, up to 8.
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
		op := fuzzWord | byte(n)<<4 //nolint:gosec // n is at most 8.
		if v.IsOffsetTooLarge {
			op |= fuzzOffsetTooLarge
		}
		if v.IsInaccurate {
			op |= fuzzStale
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
			n := copy(v[:min(int(op>>4), 8)], *t)
			*t = (*t)[n:]
			a.Values = append(a.Values, Arg{
				Value:            binary.LittleEndian.Uint64(v[:]),
				IsOffsetTooLarge: op&fuzzOffsetTooLarge != 0,
				IsInaccurate:     op&fuzzStale != 0,
			})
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

// Flags of a fuzzWord.
const (
	fuzzOffsetTooLarge byte = 4
	fuzzStale          byte = 8
)
