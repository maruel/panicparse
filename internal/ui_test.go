// Copyright 2016 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Tests terminal bucket headers, stack lines, and column widths.

package internal

import (
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/maruel/panicparse/v2/stack"
)

var testPalette = &Palette{
	EOLReset:                    "A",
	RoutineFirst:                "B",
	Routine:                     "C",
	CreatedBy:                   "D",
	Package:                     "E",
	SrcFile:                     "F",
	FuncMain:                    "G",
	FuncLocationUnknown:         "H",
	FuncLocationUnknownExported: "I",
	FuncGoMod:                   "J",
	FuncGoModExported:           "K",
	FuncGOPATH:                  "L",
	FuncGOPATHExported:          "M",
	FuncGoPkg:                   "N",
	FuncGoPkgExported:           "O",
	FuncStdLib:                  "P",
	FuncStdLibExported:          "Q",
	Arguments:                   "R",
}

func TestCalcBucketsLengths(t *testing.T) {
	t.Parallel()
	a := stack.Aggregated{
		Buckets: []*stack.Bucket{
			{
				Stack: stack.Stack{
					Calls: []stack.Call{
						newCallLocal("main.func·001", stack.Args{}, "/home/user/go/src/foo/baz.go", 123),
					},
				},
				IDs:   []int{},
				First: true,
			},
		},
	}
	srcLen, pkgLen := calcBucketsLengths(&a, fullPath)
	// When printing, it prints the remote path, not the transposed local path.
	compareString(t, "/home/user/go/src/foo/baz.go:123", fullPath.formatCall(&a.Buckets[0].Stack.Calls[0]))
	compareInt(t, len("/home/user/go/src/foo/baz.go:123"), srcLen)
	compareString(t, "main", a.Buckets[0].Stack.Calls[0].Func.ImportPath)
	compareInt(t, len("main"), pkgLen)

	srcLen, pkgLen = calcBucketsLengths(&a, basePath)
	compareString(t, "baz.go:123", basePath.formatCall(&a.Buckets[0].Stack.Calls[0]))
	compareInt(t, len("baz.go:123"), srcLen)
	compareString(t, "main", a.Buckets[0].Stack.Calls[0].Func.ImportPath)
	compareInt(t, len("main"), pkgLen)

	// Ancestor frames share the columns.
	a.Buckets[0].Ancestors = []stack.Ancestor{
		{
			Stack: stack.Stack{
				Calls: []stack.Call{
					newCallLocal("foo/barbaz.spawn", stack.Args{Elided: true}, "/home/user/go/src/foo/barbaz/spawn.go", 1234),
				},
			},
		},
	}
	srcLen, pkgLen = calcBucketsLengths(&a, basePath)
	compareInt(t, len("spawn.go:1234"), srcLen)
	compareInt(t, len("barbaz"), pkgLen)
}

func TestBucketHeader(t *testing.T) {
	t.Parallel()
	b := stack.Bucket{
		State: "chan receive",
		CreatedBy: stack.Stack{
			Calls: []stack.Call{
				newCallLocal("main.mainImpl", stack.Args{}, "/home/user/go/src/github.com/foo/bar/baz.go", 74),
			},
		},
		SleepMax: 6,
		SleepMin: 2,
		IDs:      []int{1, 2},
		First:    true,
	}
	// When printing, it prints the remote path, not the transposed local path.
	compareString(t, "B2: chan receive [2~6 minutes]D [Created by main.mainImpl @ /home/user/go/src/github.com/foo/bar/baz.go:74]A\n", testPalette.BucketHeader(&b, fullPath, true))
	compareString(t, "C2: chan receive [2~6 minutes]D [Created by main.mainImpl @ /home/user/go/src/github.com/foo/bar/baz.go:74]A\n", testPalette.BucketHeader(&b, fullPath, false))
	compareString(t, "B2: chan receive [2~6 minutes]D [Created by main.mainImpl @ github.com/foo/bar/baz.go:74]A\n", testPalette.BucketHeader(&b, relPath, true))
	compareString(t, "C2: chan receive [2~6 minutes]D [Created by main.mainImpl @ github.com/foo/bar/baz.go:74]A\n", testPalette.BucketHeader(&b, relPath, false))
	compareString(t, "B2: chan receive [2~6 minutes]D [Created by main.mainImpl @ baz.go:74]A\n", testPalette.BucketHeader(&b, basePath, true))
	compareString(t, "C2: chan receive [2~6 minutes]D [Created by main.mainImpl @ baz.go:74]A\n", testPalette.BucketHeader(&b, basePath, false))
	b.CreatorIDs = []int{1}
	compareString(t, "C2: chan receive [2~6 minutes]D [Created by main.mainImpl in goroutine 1 @ baz.go:74]A\n", testPalette.BucketHeader(&b, basePath, false))
	b.CreatorIDs = []int{1, 3}
	compareString(t, "C2: chan receive [2~6 minutes]D [Created by main.mainImpl in 2 goroutines @ baz.go:74]A\n", testPalette.BucketHeader(&b, basePath, false))
	b.Labels = []stack.Label{{Key: "k", Value: "v"}}
	compareString(t, "C2: chan receive [2~6 minutes] {k: v}D [Created by main.mainImpl in 2 goroutines @ baz.go:74]A\n", testPalette.BucketHeader(&b, basePath, false))

	b = stack.Bucket{
		State:    "b0rked",
		SleepMax: 6,
		SleepMin: 6,
		Locked:   true,
		IDs:      []int{},
		First:    true,
	}
	compareString(t, "C0: b0rked [6 minutes] [locked]A\n", testPalette.BucketHeader(&b, basePath, false))
}

func TestPalette(t *testing.T) {
	t.Parallel()
	t.Run("BucketAncestors", func(t *testing.T) {
		t.Parallel()
		const p = "/home/user/go/src/github.com/foo/bar/baz.go"
		b := stack.Bucket{
			Ancestors: []stack.Ancestor{
				{
					Stack: stack.Stack{
						Calls: []stack.Call{
							newCallLocal("main.spawn", stack.Args{Elided: true}, p, 31),
							newCallLocal("main.run", stack.Args{Elided: true}, p, 206),
						},
						Elided: true,
					},
					CreatedBy: stack.Stack{
						Calls: []stack.Call{newCallLocal("main.mainImpl", stack.Args{}, p, 74)},
					},
				},
				{
					Stack: stack.Stack{
						Calls: []stack.Call{newCallLocal("main.mainImpl", stack.Args{Elided: true}, p, 75)},
					},
				},
			},
			CreatorIDs:         []int{7, 8},
			AncestorCreatorIDs: [][]int{{1}},
		}
		want := "" +
			"D  Originating from 2 goroutines [Created by main.mainImpl @ baz.go:74]A\n" +
			"    Emain Fbaz.go:31  GspawnR(...)A\n" +
			"    Emain Fbaz.go:206 GrunR(...)A\n" +
			"    (...)\n" +
			"D  Originating from goroutine 1A\n" +
			"    Emain Fbaz.go:75  GmainImplR(...)A\n"
		compareString(t, want, testPalette.BucketAncestors(&b, len("baz.go:206"), len("main"), basePath))
		compareString(t, "", testPalette.BucketAncestors(&stack.Bucket{}, 0, 0, basePath))
	})
}

func TestGoroutineHeader(t *testing.T) {
	t.Parallel()
	g := stack.Goroutine{
		State: "chan receive",
		CreatedBy: stack.Stack{
			Calls: []stack.Call{
				newCallLocal("main.mainImpl", stack.Args{}, "/home/user/go/src/github.com/foo/bar/baz.go", 74),
			},
		},
		ID:        8,
		CreatorID: 3,
	}
	compareString(t, "C8: chan receiveD [Created by main.mainImpl in goroutine 3 @ baz.go:74]A\n", testPalette.GoroutineHeader(&g, basePath, false))
	g.CreatorID = 0
	compareString(t, "C8: chan receiveD [Created by main.mainImpl @ baz.go:74]A\n", testPalette.GoroutineHeader(&g, basePath, false))
	g.Labels = []stack.Label{{Key: "a b", Value: "x\ny"}, {Key: "empty"}}
	compareString(t, "C8: chan receive {\"a b\": \"x\\ny\", empty: \"\"}D [Created by main.mainImpl @ baz.go:74]A\n", testPalette.GoroutineHeader(&g, basePath, false))
	// The label set is cut to 60 runes.
	g.Labels = []stack.Label{{Key: "k", Value: strings.Repeat("é", 70)}}
	compareString(t, "C8: chan receive {k: \""+strings.Repeat("é", 53)+"…}D [Created by main.mainImpl @ baz.go:74]A\n", testPalette.GoroutineHeader(&g, basePath, false))
}

func TestStackLines(t *testing.T) {
	t.Parallel()
	asm := newCallLocal("runtime.asmcgocall", stack.Args{}, "/goroot/src/runtime/asm_amd64.s", 970)
	asm.Func = stack.Func{Complete: "runtime.asmcgocall", Name: "runtime.asmcgocall"}
	asm.PC = 0x47e043
	s := &stack.Stack{
		Calls: []stack.Call{
			{PC: 0x485981},
			{Func: stack.Func{Complete: "clock_nanosleep", Name: "clock_nanosleep"}, PC: 0x703ac533bb79},
			asm,
			newCallLocal(
				"runtime.Epollwait",
				stack.Args{
					Values: []stack.Arg{
						{Value: 4},
						{Value: 0x7fff671c7118},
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
			newCallLocal(
				"runtime.netpoll",
				stack.Args{Values: []stack.Arg{{Value: 0x901b01}, {}}},
				"/goroot/src/runtime/netpoll_epoll.go",
				68),
			newCallLocal(
				"main.Main",
				stack.Args{Values: []stack.Arg{{Value: 0xc208012000}}},
				"/home/user/go/src/main.go",
				1472),
			newCallLocal(
				"foo.OtherExported",
				stack.Args{},
				"/home/user/go/src/foo/bar.go",
				1575),
			newCallLocal(
				"foo.otherPrivate",
				stack.Args{},
				"/home/user/go/src/foo/bar.go",
				10),
		},
		Elided: true,
	}
	// When printing, it prints the remote path, not the transposed local path.
	want := "" +
		"    E           F           Hnon-Go functionR pc=0x485981A\n" +
		"    E           F           Hclock_nanosleepR pc=0x703ac533bb79A\n" +
		"    E           F/goroot/src/runtime/asm_amd64.s:970 Pruntime.asmcgocallR pc=0x47e043A\n" +
		"    Eruntime    F/goroot/src/runtime/sys_linux_amd64.s:400 QEpollwaitR(4, 0x7fff671c7118, 0xffffffff00000080, 0, 0xffffffff0028c1be, 0, 0, 0, 0, 0, ...)A\n" +
		"    Eruntime    F/goroot/src/runtime/netpoll_epoll.go:68 PnetpollR(0x901b01, 0)A\n" +
		"    Emain       F/home/user/go/src/main.go:1472 GMainR(0xc208012000)A\n" +
		"    Efoo        F/home/user/go/src/foo/bar.go:1575 MOtherExportedR()A\n" +
		"    Efoo        F/home/user/go/src/foo/bar.go:10 LotherPrivateR()A\n" +
		"    (...)\n"
	compareString(t, want, testPalette.StackLines(s, 10, 10, fullPath))
	want = "" +
		"    E           F           Hnon-Go functionR pc=0x485981A\n" +
		"    E           F           Hclock_nanosleepR pc=0x703ac533bb79A\n" +
		"    E           Fasm_amd64.s:970 Pruntime.asmcgocallR pc=0x47e043A\n" +
		"    Eruntime    Fsys_linux_amd64.s:400 QEpollwaitR(4, 0x7fff671c7118, 0xffffffff00000080, 0, 0xffffffff0028c1be, 0, 0, 0, 0, 0, ...)A\n" +
		"    Eruntime    Fnetpoll_epoll.go:68 PnetpollR(0x901b01, 0)A\n" +
		"    Emain       Fmain.go:1472 GMainR(0xc208012000)A\n" +
		"    Efoo        Fbar.go:1575 MOtherExportedR()A\n" +
		"    Efoo        Fbar.go:10  LotherPrivateR()A\n" +
		"    (...)\n"
	compareString(t, want, testPalette.StackLines(s, 10, 10, basePath))
}

//

func newFunc(s string) stack.Func {
	f := stack.Func{}
	if err := f.Init(s); err != nil {
		panic(err)
	}
	return f
}

func newCallLocal(f string, a stack.Args, s string, l int) stack.Call {
	c := stack.Call{Func: newFunc(f), Args: a, RemoteSrcPath: s, Line: l}
	// Do the equivalent of Call.init().
	c.SrcName = filepath.Base(c.RemoteSrcPath)
	c.DirSrc = path.Join(filepath.Base(c.RemoteSrcPath[:len(c.RemoteSrcPath)-len(c.SrcName)-1]), c.SrcName)
	const goroot = "/goroot/src/"
	const gopath = "/home/user/go/src/"
	const gopathmod = "/home/user/go/pkg/mod/"
	// Do the equivalent of Call.updateLocations().
	switch {
	case strings.HasPrefix(s, goroot):
		c.LocalSrcPath = s
		c.RelSrcPath = s[len(goroot):]
		c.Location = stack.Stdlib
	case strings.HasPrefix(s, gopath):
		c.LocalSrcPath = s
		c.RelSrcPath = s[len(gopath):]
		c.Location = stack.GOPATH
	case strings.HasPrefix(s, gopathmod):
		c.LocalSrcPath = s
		c.RelSrcPath = s[len(gopathmod):]
		c.Location = stack.GoPkg
	}
	return c
}

func compareInt(t *testing.T, want, got int) {
	if want != got {
		t.Fatalf("%d != %d", want, got)
	}
}
