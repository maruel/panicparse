// Copyright 2016 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Format stack buckets, goroutines, paths, and colors for terminal output.

package internal

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/maruel/panicparse/v2/stack"
)

// Palette defines the color used.
//
// An empty object Palette{} can be used to disable coloring.
type Palette struct {
	EOLReset string

	// Routine header.
	RoutineFirst string // The first routine printed.
	Routine      string // Following routines.
	CreatedBy    string
	Race         string

	// Call line.
	Package                     string
	SrcFile                     string
	FuncMain                    string
	FuncLocationUnknown         string
	FuncLocationUnknownExported string
	FuncGoMod                   string
	FuncGoModExported           string
	FuncGOPATH                  string
	FuncGOPATHExported          string
	FuncGoPkg                   string
	FuncGoPkgExported           string
	FuncStdLib                  string
	FuncStdLibExported          string
	Arguments                   string
}

// StackLines prints one complete stack trace, without the header.
func (p *Palette) StackLines(s *stack.Stack, srcLen, pkgLen int, pf pathFormat) string {
	// Populate indexed entries before optionally appending the elision marker.
	out := make([]string, len(s.Calls))
	for i := range s.Calls {
		out[i] = p.callLine(&s.Calls[i], srcLen, pkgLen, pf)
	}
	if s.Elided {
		//nolint:makezero // Existing entries were populated by index.
		out = append(out, "    (...)")
	}
	return strings.Join(out, "\n") + "\n"
}

// GoroutineHeader prints the header of a goroutine.
func (p *Palette) GoroutineHeader(g *stack.Goroutine, pf pathFormat, multipleGoroutines bool) string {
	extra := ""
	if s := g.SleepString(); s != "" {
		extra += " [" + s + "]"
	}
	if g.Locked {
		extra += " [locked]"
	}
	extra += labelsString(g.Labels)
	var creators []int
	if g.CreatorID != 0 {
		creators = []int{g.CreatorID}
	}
	if c := pf.createdByString(&g.CreatedBy, creators); c != "" {
		extra += p.CreatedBy + " [Created by " + c + "]"
	}
	if g.RaceAddr != 0 {
		r := "read"
		if g.RaceWrite {
			r = "write"
		}
		extra += fmt.Sprintf("%s%s Race %s @ 0x%08x", p.EOLReset, p.Race, r, g.RaceAddr)
	}
	state := ""
	if g.State != "" {
		// A race report does not print the state of the main goroutine.
		state = " " + g.State
	}
	return fmt.Sprintf(
		"%s%d:%s%s%s\n",
		p.routineColor(g.First, multipleGoroutines), g.ID,
		state, extra,
		p.EOLReset)
}

// BucketHeader prints the header of a goroutine signature.
func (p *Palette) BucketHeader(b *stack.Bucket, pf pathFormat, multipleBuckets bool) string {
	extra := ""
	if s := b.SleepString(); s != "" {
		extra += " [" + s + "]"
	}
	if b.Locked {
		extra += " [locked]"
	}
	extra += labelsString(b.Labels)
	if c := pf.createdByString(&b.CreatedBy, b.CreatorIDs); c != "" {
		extra += p.CreatedBy + " [Created by " + c + "]"
	}
	return fmt.Sprintf(
		"%s%d: %s%s%s\n",
		p.routineColor(b.First, multipleBuckets), len(b.IDs),
		b.State, extra,
		p.EOLReset)
}

// BucketAncestors prints the ancestors of a bucket, nearest first: a line
// naming the goroutines of the ancestor and its creator, then its stack.
func (p *Palette) BucketAncestors(b *stack.Bucket, srcLen, pkgLen int, pf pathFormat) string {
	var out strings.Builder
	ids := b.CreatorIDs
	for i := range b.Ancestors {
		a := &b.Ancestors[i]
		out.WriteString(p.CreatedBy + "  Originating from " + goroutinesString(ids))
		if c := pf.createdByString(&a.CreatedBy, nil); c != "" {
			out.WriteString(" [Created by " + c + "]")
		}
		out.WriteString(p.EOLReset + "\n" + p.StackLines(&a.Stack, srcLen, pkgLen, pf))
		if i < len(b.AncestorCreatorIDs) {
			ids = b.AncestorCreatorIDs[i]
		}
	}
	return out.String()
}

// functionColor returns the color to be used for the function name based on
// the type of package the function is in.
func (p *Palette) functionColor(c *stack.Call) string {
	return p.funcColor(c.Location, c.Func.IsPkgMain, c.Func.IsExported)
}

func (p *Palette) funcColor(l stack.Location, main, exported bool) string {
	if main {
		return p.FuncMain
	}
	switch l {
	default:
		fallthrough
	case stack.LocationUnknown:
		if exported {
			return p.FuncLocationUnknownExported
		}
		return p.FuncLocationUnknown
	case stack.GoMod:
		if exported {
			return p.FuncGoModExported
		}
		return p.FuncGoMod
	case stack.GOPATH:
		if exported {
			return p.FuncGOPATHExported
		}
		return p.FuncGOPATH
	case stack.GoPkg:
		if exported {
			return p.FuncGoPkgExported
		}
		return p.FuncGoPkg
	case stack.Stdlib:
		if exported {
			return p.FuncStdLibExported
		}
		return p.FuncStdLib
	}
}

// routineColor returns the color for the header of the goroutines bucket.
func (p *Palette) routineColor(first, multipleBuckets bool) string {
	if first && multipleBuckets {
		return p.RoutineFirst
	}
	return p.Routine
}

// callLine prints one stack line. A frame of code outside Go shows its
// program counter instead of arguments.
func (p *Palette) callLine(line *stack.Call, srcLen, pkgLen int, pf pathFormat) string {
	name := line.Func.Name
	args := "(" + line.Args.String() + ")"
	if line.PC != 0 {
		if name == "" {
			name = "non-Go function"
		}
		args = fmt.Sprintf(" pc=0x%x", line.PC)
	}
	return fmt.Sprintf(
		"    %s%-*s %s%-*s %s%s%s%s%s",
		p.Package, pkgLen, line.Func.DirName,
		p.SrcFile, srcLen, pf.formatCall(line),
		p.functionColor(line), name,
		p.Arguments, args,
		p.EOLReset)
}

// pathFormat determines how much to show.
type pathFormat int

const (
	fullPath pathFormat = iota
	relPath
	basePath
)

// formatCall returns the source of c, or "" when the frame of code outside Go
// has none.
func (pf pathFormat) formatCall(c *stack.Call) string {
	if c.RemoteSrcPath == "" {
		return ""
	}
	switch pf {
	case relPath:
		if c.RelSrcPath != "" {
			return fmt.Sprintf("%s:%d", c.RelSrcPath, c.Line)
		}
		fallthrough
	case fullPath:
		if c.LocalSrcPath != "" {
			return fmt.Sprintf("%s:%d", c.LocalSrcPath, c.Line)
		}
		return fmt.Sprintf("%s:%d", c.RemoteSrcPath, c.Line)
	default: // basePath
		return fmt.Sprintf("%s:%d", c.SrcName, c.Line)
	}
}

// createdByString names the creator call and the creating goroutines, if
// any.
func (pf pathFormat) createdByString(createdBy *stack.Stack, creators []int) string {
	if len(createdBy.Calls) == 0 {
		return ""
	}
	c := &createdBy.Calls[0]
	in := ""
	if len(creators) != 0 {
		in = " in " + goroutinesString(creators)
	}
	return c.Func.DirName + "." + c.Func.Name + in + " @ " + pf.formatCall(c)
}

// goroutinesString names a goroutine, or the count of several.
func goroutinesString(ids []int) string {
	if len(ids) == 1 {
		return "goroutine " + strconv.Itoa(ids[0])
	}
	return strconv.Itoa(len(ids)) + " goroutines"
}

// maxLabelsLen is the maximum number of runes of a header's label set.
const maxLabelsLen = 60

// labelsString formats labels for a header, truncated to maxLabelsLen runes.
func labelsString(labels []stack.Label) string {
	if len(labels) == 0 {
		return ""
	}
	items := make([]string, len(labels))
	for i := range labels {
		items[i] = labels[i].String()
	}
	s := "{" + strings.Join(items, ", ") + "}"
	if r := []rune(s); len(r) > maxLabelsLen {
		s = string(r[:maxLabelsLen-2]) + "…}"
	}
	return " " + s
}

// calcBucketsLengths returns the maximum length of the source lines and
// package names.
func calcBucketsLengths(a *stack.Aggregated, pf pathFormat) (srcLen, pkgLen int) {
	for _, e := range a.Buckets {
		calls := e.Stack.Calls
		for i := range e.Ancestors {
			calls = slices.Concat(calls, e.Ancestors[i].Stack.Calls)
		}
		for i := range calls {
			if l := len(pf.formatCall(&calls[i])); l > srcLen {
				srcLen = l
			}
			if l := len(calls[i].Func.DirName); l > pkgLen {
				pkgLen = l
			}
		}
	}
	return srcLen, pkgLen
}

// calcGoroutinesLengths returns the maximum length of the source lines and
// package names.
func calcGoroutinesLengths(s *stack.Snapshot, pf pathFormat) (srcLen, pkgLen int) {
	for _, e := range s.Goroutines {
		for i := range e.Stack.Calls {
			if l := len(pf.formatCall(&e.Stack.Calls[i])); l > srcLen {
				srcLen = l
			}
			if l := len(e.Stack.Calls[i].Func.DirName); l > pkgLen {
				pkgLen = l
			}
		}
	}
	return srcLen, pkgLen
}
