// Copyright 2015 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Tests parsed source files and the scan of declared type names.

package stack

import (
	"go/parser"
	"go/token"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestParsedFile(t *testing.T) {
	t.Parallel()
	t.Run("funcSignature", func(t *testing.T) {
		t.Parallel()
		const src = `package main

type V struct{}
type G[T any] struct{}

func (v V) val(a int) {}
func (v *V) ptr(b int) {}
func (g G[T]) gval(c int) {}
func (g *G[T]) gptr(d int) {}
func gen[T any](e int) {}
func init() { func(f int) {}(1) }
var glob = func(g int) {}
func outer(h int) {
	func(i int) {
		func(j int) {}(1)
	}(1)
	for range seq { func(k int) {}(1) }
}
func a(l int) {}; func b(m int) {}
type A = V
func (x A) aval(n int) {}
func (x *A) aptr(o int) {}
//go:linkname sleep time.Sleep
func sleep(ns int64) {}
func small(c byte) {
	func(b bool, n int) {}(true, 42)
}
func (v V) twin(p int) {}; func (g G[T]) twin(q int) {}
type Reader struct{}
type Writer struct{}
func (w *Writer) Read(r int) {}
type B = A
func (x B) bval(s int) {}
func (u U) uval(t int) {}
func init() { func(v int) {}(1) }; func init() { func(w int) {}(1) }
type PT = *V
func (p PT) pm(a int) {}
type Server struct{}
func Serve(c int) { func(d float64) {}(1) }
func func2(e int) { func(f int) {}(1) }
`
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "main.go", src, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		p := newParsedFile(fset, f)
		data := []struct {
			name string
			line int
			want []string
		}{
			{"main.V.val", 6, []string{"v", "a"}},
			{"main.(*V).ptr", 7, []string{"v", "b"}},
			{"main.G[...].gval", 8, []string{"g", "c"}},
			{"main.(*G[...]).gptr", 9, []string{"g", "d"}},
			{"main.gen[...]", 10, []string{"e"}},
			{"main.init.0", 11, nil},
			{"main.init.0.func1", 11, []string{"f"}},
			{"main.init.func1", 12, []string{"g"}},
			{"main.outer", 14, []string{"h"}},
			{"main.outer.func1", 14, []string{"i"}},
			{"main.outer.func1.1", 15, []string{"j"}},
			// The compiler names a literal in an inlined literal this way.
			{"main.outer.func1.func1", 15, []string{"j"}},
			{"main.outer-range1.1", 17, []string{"k"}},
			{"main.a", 19, []string{"l"}},
			{"main.b", 19, []string{"m"}},
			// Alias receivers print the aliased type.
			{"main.V.aval", 21, []string{"x", "n"}},
			{"main.(*V).aptr", 22, []string{"x", "o"}},
			{"time.Sleep", 24, []string{"ns"}},
			// Go 1.24 names a closure of an inlined function this way.
			{"main.main.func1.small.1", 26, []string{"b", "n"}},
			{"main.main.gowrap5.a1.small.1", 26, []string{"b", "n"}},
			// No match.
			{"main.V.val", 7, nil},
			{"main.V.valx", 6, nil},
			{"main.(*V).val", 6, nil},
			{"main.renamed", 6, nil},
			{"main.V.val-fm", 6, nil},
			{"main.init.func1", 11, nil},
			{"main.outer.func1", 13, nil},
			{"main.outer.func1.1", 14, nil},
			{"main.outer-range1", 17, nil},
			{"main.V.aptr", 22, nil},
			{"main.main.small", 25, nil},
			// Methods twin of two types span the line.
			{"main.V.twin", 28, []string{"v", "p"}},
			{"main.G[...].twin", 28, []string{"g", "q"}},
			{"main.(*Writer).Read", 31, []string{"w", "r"}},
			// Writer is a defined type, not an alias of Reader.
			{"main.(*Reader).Read", 31, nil},
			// B is an alias of an alias of V.
			{"main.V.bval", 33, []string{"x", "s"}},
			{"main.B.bval", 33, nil},
			{"main.G.bval", 33, nil},
			// U is declared in another file.
			{"main.U.uval", 34, []string{"u", "t"}},
			{"main.V.uval", 34, nil},
			// Two init functions span the line.
			{"main.init.1.func1", 35, nil},
			// PT is an alias of a pointer type.
			{"main.(*V).pm", 37, []string{"p", "a"}},
			{"main.V.pm", 37, nil},
			{"main.PT.pm", 37, nil},
			{"main.Serve.func1", 39, []string{"d"}},
			{"main.main.Serve.func1", 39, []string{"d"}},
			// A closure of method Serve, not of function Serve.
			{"main.(*Server).Serve.func1", 39, nil},
			{"main.Server.Serve.func1", 39, nil},
			{"main.func2", 40, []string{"e"}},
			{"main.func2.func1", 40, []string{"f"}},
			// The literal func1 in a literal func2 of outer, not a chain.
			{"main.outer.func2.func1", 40, nil},
		}
		for _, line := range data {
			fn := newFunc(line.name)
			sig, err := p.funcSignature(&fn, line.line)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, f := range sig.fields {
				for _, n := range f.Names {
					got = append(got, n.Name)
				}
			}
			if diff := cmp.Diff(line.want, got); diff != "" {
				t.Errorf("funcSignature(%q, %d) (-want +got):\n%s", line.name, line.line, diff)
			}
		}
	})
}

func TestDeclaredTypes(t *testing.T) {
	t.Parallel()
	src := []byte(`package p
type A int
type (
	B struct{ x int }
	C = B
	D[T any] []T
)
type E interface{ F() }
var G struct{ H int }
func f() { type I int }
func (A) J() {}
// type K int
var s = "type L int"
type ( M int; N int )
var r, q = '"', ` + "`type O int`" + `
/* type P int
*/
type Q /* ( */ int
// A continuation line counts.
type (
	R = chan
	int
)
type ùtf8 int
`)
	want := []string{"A", "B", "C", "D", "E", "M", "N", "Q", "R", "int", "ùtf8"}
	if diff := cmp.Diff(want, declaredTypes(src)); diff != "" {
		t.Fatalf("declared types (-want +got):\n%s", diff)
	}
	data := []struct {
		src  string
		want []string
	}{
		// Go inserts no semicolon after "type".
		{"package p\ntype\nA int\n", []string{"A"}},
		{"package p\ntype // c\n(\n\tB int\n)\n", []string{"B"}},
		{"package p\ntype\n(\n\tC int\n)\n", []string{"C"}},
		{"package p\ntype /* c\n */ D int\n", []string{"D"}},
		{"\ufeff//go:build linux\r\n\r\npackage p\r\ntype (\r\n\tE struct {\r\n\t\tx int\r\n\t}\r\n\tF int\r\n)\r\n", []string{"E", "F"}},
		{"package p\ntype G[P any] struct{ x P }\ntype H int\n", []string{"G", "H"}},
		{"package p\nfunc f() {\n\ttype I int\n}\nvar s = `\ntype J int`\n/*\ntype K int */\n", nil},
	}
	for _, line := range data {
		if diff := cmp.Diff(line.want, declaredTypes([]byte(line.src))); diff != "" {
			t.Errorf("%q (-want +got):\n%s", line.src, diff)
		}
	}
}
