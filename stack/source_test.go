// Copyright 2015 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Tests source augmentation, argument decoding, and native panic fixtures.

package stack

import (
	"bytes"
	"fmt"
	"go/parser"
	"go/token"
	"math/bits"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// goarchList is a list of GOARCH values.
type goarchList []string

var allPlatforms goarchList

func TestAugment(t *testing.T) {
	t.Parallel()

	gm := map[string]string{"/root": "main"}
	newCallSrc := func(f string, a Args, s string, l int) Call {
		c := newCall(f, a, s, l)
		// Simulate findRoots().
		if !c.updateLocations(goroot, goroot, gm, gopaths) {
			t.Fatalf("c.updateLocations(%v, %v, %v, %v) failed on %s", goroot, goroot, gm, gopaths, s)
		}
		return c
	}

	// For test case "negative int32".
	negInt := uint64(4294967173)
	negPtr := false
	if bits.UintSize == 64 {
		negInt = 828928688005
		negPtr = true
	}

	type testCase struct {
		name  string
		input string
		// Due to inlining, the stack trace may (it depends on tool chain version)
		// not contain much information about the arguments and shows as elided.
		// Non-pointer call may show an elided argument, while there was no
		// argument listed before.
		mayBeInlined bool
		// archBlock lists the CPU architectures to skip this test case on.
		//
		// Many test are hard to parse in 32 bits. Eventually we should fix these
		// but I don't have time for this.
		//
		// The list is based on https://github.com/maruel/panicparse/issues/80.
		// I was able to locally reproduce amd64 and 386 but not the rest.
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
			// The function became inlinable in go 1.17.
			true,
			goarchList{"arm", "arm64", "ppc64le", "riscv64"},
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						Args{
							Values: []Arg{{IsAggregate: true, Fields: Args{
								Values: []Arg{{Value: pointer, IsPtr: true}, {Value: 2}},
							}}},
							Processed: []string{"string(0x2fffffff, len=2)"},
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
			true,
			goarchList{"arm"},
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						Args{
							Values:    []Arg{{Value: pointer, IsPtr: true}},
							Processed: []string{"func(0x2fffffff)"},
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						Args{
							Values: []Arg{{IsAggregate: true, Fields: Args{
								Values: []Arg{{Value: pointer, IsPtr: true}, {Value: 1}, {Value: 1}},
							}}},
							Processed: []string{"[]func(0x2fffffff len=1 cap=1)"},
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						Args{
							Values: []Arg{{IsAggregate: true, Fields: Args{
								Values: []Arg{{Value: pointer, IsPtr: true}, {Value: 5}, {Value: 7}},
							}}},
							Processed: []string{"[]interface{}(0x2fffffff len=5 cap=7)"},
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						Args{
							Values: []Arg{{IsAggregate: true, Fields: Args{
								Values: []Arg{{Value: pointer, IsPtr: true}, {Value: 5}, {Value: 7}},
							}}},
							Processed: []string{"[]int(0x2fffffff len=5 cap=7)"},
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						Args{
							Values: []Arg{{IsAggregate: true, Fields: Args{
								Values: []Arg{{Value: pointer, IsPtr: true}, {Value: 1}, {Value: 1}},
							}}},
							Processed: []string{"[]interface{}(0x2fffffff len=1 cap=1)"},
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						Args{
							Values:    []Arg{{Value: pointer, IsPtr: true}},
							Processed: []string{"map[int]int(0x2fffffff)"},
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						Args{
							Values:    []Arg{{Value: pointer, IsPtr: true}},
							Processed: []string{"map[interface{}]interface{}(0x2fffffff)"},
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						Args{
							Values:    []Arg{{Value: pointer, IsPtr: true}},
							Processed: []string{"chan int(0x2fffffff)"},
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						Args{
							Values:    []Arg{{Value: pointer, IsPtr: true}},
							Processed: []string{"chan interface{}(0x2fffffff)"},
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						Args{
							Values: []Arg{
								{IsAggregate: true, Fields: Args{Values: []Arg{{IsAggregate: true, Fields: Args{Values: []Arg{{Value: 7}}}}}}},
								{Value: pointer, IsPtr: true},
								{Value: pointer, IsPtr: true},
								{Value: pointer, IsPtr: true},
								{Value: pointer, IsPtr: true},
							},
							Processed: []string{
								"[1][1]int{[1]int{7}}", "map[string][]int(0x2fffffff)", "<-chan int(0x2fffffff)", "chan<- int(0x2fffffff)",
								"*[]T(0x2fffffff)",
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
			true,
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.G[...].f",
						Args{
							Values:    []Arg{{Value: pointer, IsPtr: true}, {Value: 42}},
							Processed: []string{"dict=0x2fffffff", "42"},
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.(*G[...]).f",
						Args{
							Values:    []Arg{{Value: pointer, IsPtr: true}, {Value: 42}},
							Processed: []string{"dict=0x2fffffff", "42"},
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
			true,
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
			true,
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
			true,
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.(*S).f",
						Args{
							Values:    []Arg{{Value: pointer, IsPtr: true}},
							Processed: []string{"*S(0x2fffffff)"},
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
			true,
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
			true,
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
							Values:    []Arg{{Value: pointer, IsPtr: true}, {Value: 41}},
							Processed: []string{"*A(0x2fffffff)", "41"},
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.(*T).m",
						Args{
							Values:    []Arg{{Value: pointer, IsPtr: true}, {Value: 42}, {Value: 1}},
							Processed: []string{"P(0x2fffffff)", "42", "true"},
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.g",
						Args{
							Values: []Arg{
								{IsAggregate: true, Fields: Args{Values: []Arg{{Value: pointer, IsPtr: true}, {Value: 3}}}},
								{Value: 42},
							},
							Processed: []string{"string(0x2fffffff, len=3)", "42"},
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f.func1",
						Args{
							Values: []Arg{
								{IsAggregate: true, Fields: Args{Values: []Arg{{Value: pointer, IsPtr: true}, {Value: 3}}}},
								{Value: 42},
							},
							Processed: []string{"string(0x2fffffff, len=3)", "42"},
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f.func1",
						Args{
							Values: []Arg{
								{IsAggregate: true, Fields: Args{Values: []Arg{{Value: pointer, IsPtr: true}, {Value: 3}}}},
								{Value: 42},
							},
							Processed: []string{"string(0x2fffffff, len=3)", "42"},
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f.func2",
						Args{
							Values: []Arg{
								{IsAggregate: true, Fields: Args{Values: []Arg{{Value: pointer, IsPtr: true}, {Value: 3}}}},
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
			true,
			goarchList{"arm", "arm64", "ppc64le", "riscv64"},
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						Args{
							Values: []Arg{{IsAggregate: true, Fields: Args{
								Values: []Arg{{Value: pointer, IsPtr: true}, {Value: 3}},
							}}},
							Processed: []string{"string(0x2fffffff, len=3)"},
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
			true,
			goarchList{"arm", "arm64", "ppc64le", "riscv64"},
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						Args{
							Values: []Arg{
								{IsAggregate: true, Fields: Args{
									Values: []Arg{{Value: pointer, IsPtr: true}, {Value: 3}},
								}},
								{Value: 42},
							},
							Processed: []string{"string(0x2fffffff, len=3)", "42"},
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
			true,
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						Args{
							Values: []Arg{{IsAggregate: true, Fields: Args{
								Values: []Arg{{Value: pointer, IsPtr: true}, {Value: pointer, IsPtr: true}},
							}}},
							Processed: []string{"error{0x2fffffff, 0x2fffffff}"},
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
			true,
			goarchList{"386", "arm", "arm64", "mipsle", "mips64le", "ppc64le", "riscv64", "s390x"},
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						Args{
							Values: []Arg{{IsAggregate: true, Fields: Args{
								Values: []Arg{
									{Value: pointer, IsPtr: true},
									{Value: pointer, IsPtr: true},
								},
							}}},
							Processed: []string{"error{0x2fffffff, 0x2fffffff}"},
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						// The value is NOT a pointer but floating point encoding is not
						// deterministic.
						Args{
							Values:    []Arg{{Value: pointer, IsPtr: true}},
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
			true,
			goarchList{"386", "arm", "mipsle"},
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						// The value is NOT a pointer but floating point encoding is not
						// deterministic.
						Args{
							Values:    []Arg{{Value: pointer, IsPtr: true}},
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
			true,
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						Args{
							Values:    []Arg{{Value: negInt, IsPtr: negPtr}},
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
			true,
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
			true,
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
			true,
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
			true,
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						Args{
							Values: []Arg{{IsAggregate: true, Fields: Args{Values: []Arg{
								{Value: 42},
								{Value: 1},
								{IsAggregate: true, Fields: Args{Values: []Arg{{Value: pointer, IsPtr: true}, {Value: 3}}}},
								ptr64(0x3ff8000000000000, ""),
							}}}},
							Processed: []string{"M{42, true, string(0x2fffffff, len=3), 1.5}"},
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
			true,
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
			true,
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
			true,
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
			true,
			allPlatforms,
			Stack{
				Calls: []Call{
					newCallSrc(
						"main.f",
						Args{
							Values: []Arg{
								{IsAggregate: true, Fields: Args{Values: []Arg{{Value: pointer, IsPtr: true}, {Value: 3}}}},
								{IsAggregate: true, Fields: Args{Values: []Arg{{Value: pointer, IsPtr: true}, {Value: 2}, {Value: 2}}}},
							},
							Processed: []string{"S(0x2fffffff, len=3)", "L(0x2fffffff len=2 cap=2)"},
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
			true,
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
			type e struct{ i [27]int }`,
			true,
			goarchList{"386", "arm", "mipsle"},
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
										{Value: pointer, IsPtr: true},
										{Value: 2},
										{IsOffsetTooLarge: true},
									},
								}},
							},
							Processed: []string{"a{...}", "13", "[]int(0x2fffffff len=2 cap=_)"},
						},
						"/root/main.go",
						6),
					newCallSrc("main.main", Args{}, "/root/main.go", 3),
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
			type e struct{ i [30]int }`,
			true,
			goarchList{"386", "arm", "mipsle"},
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
			true,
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
			true,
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
			true,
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
			true,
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
			true,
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
			true,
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
			true,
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
			true,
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
			true,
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
			true,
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
			true,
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
			true,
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
			true,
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
			true,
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
			true,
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
				// Strip the 3 first tab characters. It's very adhoc but good enough here
				// and makes test failure much more readable.
				if lines[j][:3] != "\t\t\t" {
					t.Fatal("expected line to start with 3 tab characters")
				}
				lines[j] = lines[j][3:]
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

			// Run the command up to twice.

			// Only disable inlining if necessary.
			disableInline := line.mayBeInlined
			content := getCrash(t, main, disableInline)
			t.Log("First")
			// Warning: this function modifies want.
			testAugmentCommon(t, content, false, line.want)

			// If inlining was disabled, try a second time but zap things out.
			if disableInline {
				for j := range line.want.Calls {
					line.want.Calls[j].Args.Processed = nil
				}
				content := getCrash(t, main, false)
				t.Log("Second")
				testAugmentCommon(t, content, line.mayBeInlined, line.want)
			}
		})
	}
	// A type declared in another file of the package and in another package
	// of the module.
	t.Run("packages", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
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
		content := getCrash(t, root+string(filepath.Separator)+".", true)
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
}

func TestAugmentErr(t *testing.T) {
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
}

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

//

const pointer uint64 = 0x2fffffff
const pointerStr = "0x2fffffff"

func TestAugmentLinkname(t *testing.T) {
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
	content := getCrash(t, main, true)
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
}

func TestAugmentGenericMethod(t *testing.T) {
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
	content := getCrash(t, main, true)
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
}

func testAugmentCommon(t *testing.T, content []byte, mayBeInlined bool, want Stack) {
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
	zapPointers(&want, &got)

	// With a non-pointer method, elided argument can be shown. It's only for
	// test case "non-pointer method".
	if mayBeInlined {
		for j := range got.Calls {
			if !want.Calls[j].Args.Elided {
				got.Calls[j].Args.Elided = false
			}
			if got.Calls[j].Args.Values == nil {
				want.Calls[j].Args.Values = nil
			}
		}
	}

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
// run in the directory of main.
func getCrash(t *testing.T, main string, disableInline bool) []byte {
	args := []string{"run"}
	if disableInline {
		// Disable both optimization (-N) and inlining (-l).
		args = append(args, "-gcflags", "-N -l")
	}
	cmd := exec.CommandContext(t.Context(), "go", append(args, main)...)
	cmd.Dir = filepath.Dir(main)
	cmd.Env = overrideEnv(os.Environ(), "GOTRACEBACK", "all")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("expected error since this is supposed to crash")
	}
	return out
}

// zapPointers zaps out pointers in got.
func zapPointers(want, got *Stack) {
	for i := range got.Calls {
		if i >= len(want.Calls) {
			// When using GOTRACEBACK=2, it'll include runtime.main() and
			// runtime.goexit(). Ignore these since they could be changed in a future
			// version.
			got.Calls = got.Calls[:len(want.Calls)]
			break
		}
		gotArgs := got.Calls[i].Args
		ptrsToReplace := zapPointersInArgs(want.Calls[i].Args, gotArgs)
		for _, ptr := range ptrsToReplace {
			for k := range gotArgs.Processed {
				gotArgs.Processed[k] = strings.ReplaceAll(gotArgs.Processed[k], ptr, pointerStr)
			}
		}
	}
}

func zapPointersInArgs(want, got Args) (ptrs []string) {
	for j := range got.Values {
		if j >= len(want.Values) {
			break
		}
		if want.Values[j].IsAggregate && got.Values[j].IsAggregate {
			ptrs = append(ptrs, zapPointersInArgs(want.Values[j].Fields, got.Values[j].Fields)...)
		} else if want.Values[j].IsPtr && got.Values[j].IsPtr {
			// Record the existing pointer value and then replace.
			ptrs = append(ptrs, fmt.Sprintf("0x%x", got.Values[j].Value))
			got.Values[j].Value = want.Values[j].Value
		}
	}
	return ptrs
}
