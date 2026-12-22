// Copyright 2018 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Read goroutine snapshots, infer source roots, and augment stack information.

//go:generate go tool stringer -type state
//go:generate go tool stringer -type Location

package stack

import (
	"bytes"
	"errors"
	"fmt"
	"go/build"
	"html/template"
	"io"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unsafe"
)

// Opts represents options to process the snapshot.
type Opts struct {
	// LocalGOROOT is GOROOT with "/" as path separator. No trailing "/". Can be
	// unset.
	LocalGOROOT string
	// LocalGOPATHs is GOPATH with "/" as path separator. No trailing "/". Can be
	// unset.
	LocalGOPATHs []string

	// NameArguments tells panicparse to find the recurring pointer values and
	// give them pseudo 'names'.
	//
	// Since the algorithm is O(n²), this can be worth disabling on live servers.
	NameArguments bool

	// GuessPaths tells panicparse to guess local RemoteGOROOT and GOPATH for
	// what was found in the snapshot.
	//
	// Initializes in Snapshot the following members: RemoteGOROOT,
	// RemoteGOPATHs and LocalGomods.
	//
	// This is done by scanning the local disk, so be warned of performance
	// impact.
	GuessPaths bool

	// AnalyzeSources tells panicparse to processes source files to improve calls
	// to be more descriptive.
	//
	// Requires GuessPaths to be true.
	AnalyzeSources bool

	// Disallow initialization with unnamed parameters.
	_ struct{}
}

// DefaultOpts returns default options to process the snapshot.
//
// Source lookup starts with the build toolchain root from go/build.Default.
// Set LocalGOROOT when the sources live elsewhere.
func DefaultOpts() *Opts {
	p := build.Default.GOROOT
	if runtime.GOOS == "windows" {
		p = strings.ReplaceAll(p, pathSeparator, "/")
	}
	return &Opts{
		LocalGOROOT:    p,
		LocalGOPATHs:   getGOPATHs(),
		NameArguments:  true,
		GuessPaths:     true,
		AnalyzeSources: true,
	}
}

func (o *Opts) isValid() bool {
	if !o.GuessPaths && o.AnalyzeSources {
		return false
	}
	if strings.Contains(o.LocalGOROOT, "\\") {
		return false
	}
	for _, p := range o.LocalGOPATHs {
		if strings.Contains(p, "\\") {
			return false
		}
	}
	return true
}

// Snapshot is a parsed [runtime.Stack]() or race detector dump.
type Snapshot struct {
	// Goroutines is the Goroutines found.
	//
	// They are in the order that they were printed. With GOTRACEBACK=crash,
	// the thread that gets the signal prints every goroutine, then each other
	// thread prints again the goroutine that it runs; only that later print is
	// kept. Goroutine 0, the system stack of a thread, can be there once per
	// thread.
	Goroutines []*Goroutine

	// LocalGOROOT is copied from Opts.
	LocalGOROOT string
	// LocalGOPATHs is copied from Opts.
	LocalGOPATHs []string

	// The following members are initialized when Opts.GuessPaths is true.

	// RemoteGOROOT is the GOROOT as detected in the traceback, not the on the
	// host.
	//
	// It can be empty if no root was determined, for example the traceback
	// contains only non-stdlib source references.
	RemoteGOROOT string
	// RemoteGOPATHs is the GOPATH as detected in the traceback, with the value
	// being the corresponding path mapped to the host if found.
	//
	// It can be empty if only stdlib code is in the traceback or if no local
	// sources were matched up. In the general case there is only one entry in
	// the map.
	RemoteGOPATHs map[string]string

	// LocalGomods are the root directories containing go.mod or that directly
	// contained source code as detected in the traceback, with the value being
	// the corresponding import path found in the go.mod file.
	//
	// Uses "/" as path separator. No trailing "/".
	//
	// Because of the "replace" statement in go.mod, there can be multiple root
	// directories. A file run by "go run" is also considered a go module to (a
	// certain extent).
	//
	// It is initialized by findRoots().
	//
	// Unlike GOROOT and GOPATH, it only works with stack traces created in the
	// local file system, hence "Local" prefix.
	LocalGomods map[string]string

	// Disallow initialization with unnamed parameters.
	_ struct{}

	// trimmed maps each source path that a -trimpath build prints without
	// root, of the standard library or of the module cache, to the local file
	// that findRoots() found for it.
	trimmed map[string]string
}

// ScanSnapshot scans in for the first snapshot: goroutines as [runtime.Stack]
// or a crash prints them, or a race detector report.
//
// It writes the lines before the snapshot to prefix. It returns a nil
// *Snapshot when it finds none.
//
// The snapshot ends before the first line that does not continue it, or after
// the footer of a race report. The returned suffix holds the bytes that it
// read from in past the snapshot: the input continues with suffix, then with
// the rest of in. Scan [io.MultiReader]([bytes.NewReader](suffix), in) to find
// the next snapshot, e.g. a second race report, or write suffix then the rest
// of in to keep the text that follows.
//
// A dump of only the calling goroutine, as [runtime/debug.Stack] or a net/http
// server that recovers a panic prints, ends with its last frame, without
// waiting for the next line. The ancestors that GODEBUG=tracebackancestors=N
// adds are part of it only when in returns them without a short read just
// before; they are otherwise left in the input.
//
// It returns [io.EOF] when it reached the end of in. On a parse error, it returns the
// snapshot parsed so far and suffix starts with the line that failed.
func ScanSnapshot(in io.Reader, prefix io.Writer, opts *Opts) (*Snapshot, []byte, error) {
	if opts == nil || !opts.isValid() {
		return nil, nil, errors.New("invalid Opts")
	}
	s := scanningState{
		Snapshot: &Snapshot{
			LocalGOROOT:  opts.LocalGOROOT,
			LocalGOPATHs: opts.LocalGOPATHs,
		},
		state: looking,
	}
	r := reader{rd: in}
	var err error
	var suffix []byte
	for err == nil && s.state != done {
		var d []byte
		if d, err = r.readLine(); len(d) != 0 {
			l, err1 := s.scan(d)
			if err1 != nil && (err == nil || errors.Is(err, io.EOF)) {
				err = err1
			}
			if !l {
				if s.state != looking {
					suffix = append(append(s.pending, d...), r.buffered()...)
					break
				}
				if _, err1 = prefix.Write(d); err1 != nil && (err == nil || errors.Is(err, io.EOF)) {
					err = err1
					break
				}
			} else if s.state == done {
				// The footer of a race report.
				suffix = r.buffered()
			}
			if r.drained() && s.isSingleComplete() {
				s.state = done
			}
		}
	}
	switch s.state {
	case gotFunc:
		// The input ended after a held line. A Go function is a call without
		// source; any other line ends the snapshot before it and, as for any
		// such line, the caller scans it again and then gets io.EOF.
		s.state = done
		if ok, err1 := s.takeGoFunc(s.Goroutines[len(s.Goroutines)-1]); !ok {
			suffix = s.pending
			if errors.Is(err, io.EOF) {
				err = err1
			}
		}
	case gotRegisters:
		// The input ended after the register dump of the last thread.
		suffix = s.pending
	default:
		// No line is held.
	}
	if s.Goroutines != nil {
		if opts.NameArguments {
			nameArguments(s.Goroutines)
		}
		if opts.GuessPaths {
			_ = s.guessPaths()
		}
		if opts.AnalyzeSources {
			_ = s.augment()
		}
		return s.Snapshot, suffix, err
	}
	return nil, suffix, err
}

// IsRace returns true if a race detector stack trace was found.
//
// Otherwise, it is a normal goroutines snapshot.
//
// When a race condition was detected, it is preferable to not call Aggregate().
func (s *Snapshot) IsRace() bool {
	return s.Goroutines[0].RaceAddr != 0
}

// Aggregate merges similar goroutines into buckets.
//
// The buckets are ordered in library provided order of relevancy. You can
// reorder at your choosing.
func (s *Snapshot) Aggregate(similar Similarity) *Aggregated {
	type count struct {
		signature        *Signature
		ids              []int
		creators         []int
		ancestorCreators [][]int
		labels           []Label
		first            bool
	}
	var b []*count // In the order of their first goroutine.
	// TODO: Let the caller bucket by label, so that goroutines with the same
	// stack but different values of a chosen key, e.g. a tenant, land in
	// separate buckets. The match below compares Signatures, and labels are on
	// the Goroutine; Similarity is one level of strictness with no room for keys, so
	// the keys need their own parameter, and pp a flag to set it.
	// O(n²). Fix eventually.
	for _, routine := range s.Goroutines {
		var c *count
		for _, v := range b {
			// When a match is found, this effectively drops the other goroutine ID.
			if !v.signature.similar(&routine.Signature, similar) {
				continue
			}
			c = v
			if !v.signature.equal(&routine.Signature) {
				// Almost but not quite equal. There's different pointers passed
				// around but the same values. Zap out the different values.
				v.signature = v.signature.merge(&routine.Signature)
			}
			break
		}
		if c == nil {
			// Create a copy of the Signature, since it will be mutated.
			signature := routine.Signature
			c = &count{signature: &signature}
			b = append(b, c)
		}
		if len(c.ids) == 0 {
			c.labels = slices.Clone(routine.Labels)
		} else {
			c.labels = slices.DeleteFunc(c.labels, func(l Label) bool {
				return !slices.Contains(routine.Labels, l)
			})
			if len(c.labels) == 0 {
				c.labels = nil
			}
		}
		c.ids = append(c.ids, routine.ID)
		if routine.CreatorID != 0 {
			c.creators = append(c.creators, routine.CreatorID)
		}
		// Similar signatures have as many ancestors.
		if c.ancestorCreators == nil && routine.AncestorCreatorIDs != nil {
			c.ancestorCreators = make([][]int, len(routine.AncestorCreatorIDs))
		}
		for i, id := range routine.AncestorCreatorIDs {
			c.ancestorCreators[i] = append(c.ancestorCreators[i], id)
		}
		c.first = c.first || routine.First
	}
	bs := make([]*Bucket, 0, len(b))
	for _, c := range b {
		slices.Sort(c.ids)
		slices.Sort(c.creators)
		for i, ids := range c.ancestorCreators {
			slices.Sort(ids)
			c.ancestorCreators[i] = slices.Compact(ids)
		}
		bs = append(bs, &Bucket{Signature: *c.signature, IDs: c.ids, CreatorIDs: slices.Compact(c.creators), AncestorCreatorIDs: c.ancestorCreators, Labels: c.labels, First: c.first})
	}
	// Do reverse sort.
	sort.SliceStable(bs, func(i, j int) bool {
		l := bs[i]
		r := bs[j]
		if l.First || r.First {
			return l.First
		}
		if l.less(&r.Signature) {
			return true
		}
		if r.less(&l.Signature) {
			return false
		}
		if len(r.IDs) != len(l.IDs) {
			return len(r.IDs) > len(l.IDs)
		}
		// Buckets that differ otherwise, e.g. by their creator or ancestors,
		// follow their lowest goroutine ID.
		return l.IDs[0] < r.IDs[0]
	})
	return &Aggregated{
		Snapshot: s,
		Buckets:  bs,
	}
}

// ToHTML formats the snapshot as HTML to the writer.
//
// Use footer to add custom HTML at the bottom of the page.
func (s *Snapshot) ToHTML(w io.Writer, footer template.HTML) error {
	data := map[string]any{
		"Footer":   footer,
		"Snapshot": s,
	}
	return toHTML(w, data)
}

func (s *Snapshot) guessPaths() bool {
	b := s.findRoots() == 0
	for _, r := range s.Goroutines {
		// Note that this is important to call it even if
		// s.RemoteGOROOT == s.LocalGOROOT.
		b = r.updateLocations(s) && b
	}
	return b
}

// augment processes source files to improve calls to be more descriptive.
//
// It modifies goroutines in place. It requires calling guessPaths() to work
// properly.
//
// Returns the last error that occurred while processing files.
func (s *Snapshot) augment() error {
	c := newCacheAST(s.LocalGOROOT, s.LocalGomods, s.importDirs())
	var err error
	for _, g := range s.Goroutines {
		if err1 := c.augmentGoroutine(g); err1 != nil {
			err = err1
		}
	}
	return err
}

// importDirs maps the import path of each package that a call of a goroutine
// or of its ancestors executes to the local directory of its sources, or ""
// when several directories have that import path. The version of a module in
// the module cache is dropped: "example.com/m@v1.2.0/sub" is
// "example.com/m/sub".
func (s *Snapshot) importDirs() map[string]string {
	dirs := map[string]string{}
	for _, g := range s.Goroutines {
		for c := range g.frames() {
			if c.LocalSrcPath == "" || c.ImportPath == "main" {
				continue
			}
			p := c.ImportPath
			if before, after, ok := strings.Cut(p, "@"); ok {
				_, rest, _ := strings.Cut(after, "/")
				p = strings.TrimSuffix(before+"/"+rest, "/")
			}
			d := path.Dir(c.LocalSrcPath)
			if old, ok := dirs[p]; ok && old != d {
				d = ""
			}
			dirs[p] = d
		}
	}
	return dirs
}

// findRoots sets member RemoteGOROOT, RemoteGOPATHs and LocalGomods.
//
// This causes disk I/O as it checks for file presence.
//
// Returns the number of missing files.
func (s *Snapshot) findRoots() int {
	// TODO(maruel): Reduce memory allocations in this function.
	s.RemoteGOPATHs = map[string]string{}
	s.LocalGomods = map[string]string{}
	s.trimmed = map[string]string{}
	missing := 0
	gmc := gomodCache{}
	const src = "/src"
	// Standard-library frames identify GOROOT before module-cache paths can claim it.
	// Downloaded toolchains can live inside GOPATH/pkg/mod. A function of the
	// standard library can be in another of its packages, e.g. time.Sleep in
	// runtime/time.go, and GOROOT can hold "/src/", so each "/src/" is tried.
	if s.RemoteGOROOT == "" {
	findStdlib:
		for _, g := range s.Goroutines {
			all := [][]Call{g.Stack.Calls, g.CreatedBy.Calls}
			for i := range g.Ancestors {
				all = append(all, g.Ancestors[i].Stack.Calls, g.Ancestors[i].CreatedBy.Calls)
			}
			for _, calls := range all {
				for i := range calls {
					p := calls[i].RemoteSrcPath
					first, _, _ := strings.Cut(calls[i].Func.ImportPath, "/")
					if _, ok := stdFirst[first]; !ok {
						continue
					}
					for j := 0; ; j++ {
						k := strings.Index(p[j:], src+"/")
						if k == -1 {
							break
						}
						j += k
						if s.isStdFile(p[j+len(src)+1:]) {
							s.RemoteGOROOT = p[:j]
							break findStdlib
						}
					}
				}
			}
		}
	}
	for _, f := range getFiles(s.Goroutines) {
		// TODO(maruel): Could a stack dump have mixed cases? I think it's
		// possible, need to confirm and handle.

		// First checks skip file I/O.
		if s.RemoteGOROOT != "" && strings.HasPrefix(f, s.RemoteGOROOT+"/src/") {
			// stdlib.
			continue
		}
		if hasSrcPrefix(f, s.RemoteGOPATHs) {
			// $GOPATH/src or go.mod dependency in $GOPATH/pkg/mod.
			continue
		}
		if hasPrefix(f, s.LocalGomods) {
			continue
		}

		// At this point, disk will be looked up.
		// A -trimpath build prints paths without root; see Call.updateLocations.
		if rel := modCachePath(f); rel != "" {
			// The go command places the module cache in the first GOPATH
			// (modload.Init in cmd/go/internal/modload).
			//
			// TODO: Use GOMODCACHE when it is set; it moves the module cache out
			// of GOPATH/pkg/mod, here and for the absolute paths below.
			if l := s.LocalGOPATHs; len(l) != 0 && isFile(pathJoin(l[0], "pkg/mod", rel)) {
				s.trimmed[f] = pathJoin(l[0], "pkg/mod", rel)
			} else {
				missing++
			}
			continue
		}
		if s.isStdFile(f) {
			s.trimmed[f] = pathJoin(s.LocalGOROOT, "src", f)
			continue
		}
		parts := splitPath(f)
		// Initializes RemoteGOPATHs.
		found := false
		for _, l := range s.LocalGOPATHs {
			if r := isRootedIn(l+src, parts); r != "" {
				s.RemoteGOPATHs[r[:len(r)-len(src)]] = l
				found = true
				break
			}
			const pkgmod = "/pkg/mod"
			if r := isRootedIn(l+pkgmod, parts); r != "" {
				s.RemoteGOPATHs[r[:len(r)-len(pkgmod)]] = l
				found = true
				break
			}
		}
		if found {
			continue
		}
		// Initializes localGomods.
		if len(parts) > 1 {
			// Search upward looking for a go.mod.
			if root, importPath := gmc.isGoModule(parts[:len(parts)-1]); root != "" {
				s.LocalGomods[root] = importPath
				continue
			}
		}
		if isFile(f) {
			// Assumes "go run" was used, thus is package main. Still consider it a
			// "go module" but in the weakest sense.
			s.LocalGomods[path.Dir(f)] = "main"
			continue
		}
		// If the source is not found, just too bad.
		//
		// TODO: Do not count "<autogenerated>" and "<unavailable>", which name
		// no file: one such frame makes guessPaths report a failure for a dump
		// whose files were all found.
		missing++
	}
	return missing
}

// isStdFile reports whether rel, a path relative to GOROOT/src, names a file
// of the standard library or of the Go toolchain in LocalGOROOT.
func (s *Snapshot) isStdFile(rel string) bool {
	first, _, _ := strings.Cut(rel, "/")
	_, ok := stdFirst[first]
	return ok && s.LocalGOROOT != "" && isFile(s.LocalGOROOT+"/src/"+rel)
}

// Private stuff.

const pathSeparator = string(filepath.Separator)

// raceUnknownFunc is the function name of a frame of code that the race
// detector cannot symbolize; see raceSymbolizeCode() in src/runtime/race.go.
const raceUnknownFunc = "??"

// raceMainGoroutineID is the ID of the goroutine that a race report names
// "main goroutine"; see kMainGoroutineId in tsan_report.cpp.
const raceMainGoroutineID = 1

var (
	lockedToThread = []byte("locked to thread")
	// gotFileFunc. See printAncestorTraceback() in src/runtime/traceback.go.
	additionalFramesElided = []byte("...additional frames elided...")
	// gotFunc.
	nonGoFunction = []byte("non-Go function")
	// gotRaceHeader1, done.
	raceHeaderFooter = []byte("==================")
	// gotRaceHeader2.
	raceHeader = []byte("WARNING: DATA RACE")
	// gotRaceHeader2, betweenRaceOperations.
	racePrevious = []byte("Previous ")
	raceWrite    = []byte("write")
	// gotRaceOperationHeader, gotRaceGoroutineHeader: the stack of a race
	// report that the race runtime could not restore; see PrintStack() in
	// tsan_report.cpp.
	raceNoStack            = []byte("[failed to restore the stack]")
	crlf                   = []byte("\r\n")
	lf                     = []byte("\n")
	commaSpace             = []byte(", ")
	threeDots              = []byte("...")
	underscore             = []byte("_")
	inaccurateQuestionMark = []byte("?")
)

// Goroutine label sets; see goroutineheader() in src/runtime/traceback.go and
// printquoted() in src/runtime/print.go.
const (
	// quotedLabel is a quoted label key or value.
	quotedLabel = `"(?:[^"\\]|\\.)*"`
	// labelToken is a Go 1.27 label key or value: quoted unless it only holds
	// [0-9A-Za-z./_], so an empty string prints as nothing.
	labelToken = `(?:[0-9A-Za-z./_]*|` + quotedLabel + `)`
	// labelSet126 is a Go 1.26 label set, which always quotes.
	labelSet126 = quotedLabel + `: ` + quotedLabel + `(?:, ` + quotedLabel + `: ` + quotedLabel + `)*`
	// labelSet127 is a Go 1.27 label set.
	labelSet127 = labelToken + `: ` + labelToken + `(?:, ` + labelToken + `: ` + labelToken + `)*`
)

// Lines of a crash dump around the registers of a thread; see sighandler()
// and fatalsignal() in src/runtime/signal_unix.go.
const (
	// registerLine is a line that dumpregs() prints: one register,
	// "rax    0x0", or two separated by a tab, "r0   0x0\tr1   0x1". See
	// src/runtime/signal_*.go and src/runtime/defs_plan9_*.go; every register
	// name is lower case letters and digits.
	registerLine = `[a-z][a-z0-9]* +0x[0-9a-f]+(?:\t[a-z][a-z0-9]* +0x[0-9a-f]+)?`
	// The lines between the registers of a thread and the goroutines of the
	// next thread, which receives the SIGQUIT that the previous one relays:
	// a blank line, relaySeparator, a blank line, relaySignal, relayPC,
	// relayCgo when the thread runs C code, and a blank line.
	relaySeparator = `-----`
	relaySignal    = `SIGQUIT: quit`
	relayPC        = `PC=0x[0-9a-f]+ m=\d+ sigcode=\d+`
	relayCgo       = `signal arrived during cgo execution`
)

// These are effectively constants.
var (
	// gotRoutineHeader.
	// Go 1.26 prints the labels before "]" as ` labels:{"k": "v"}` (group 4),
	// Go 1.27 after it as ` {k: v}` (group 5).
	reRoutineHeader = regexp.MustCompile(`^([ \t]*)goroutine (\d+)(?: gp=[^ ]+ m=[^ ]+(?: mp=[^ ]+)?)? \[([^\]{]+)(?: labels:\{(` + labelSet126 + `)\}\]|\](?: \{(` + labelSet127 + `)\})?):$`)
	// reLabel is one pair of a label set matched by reRoutineHeader.
	reLabel   = regexp.MustCompile(`(` + labelToken + `): (` + labelToken + `)(?:, |$)`)
	reMinutes = regexp.MustCompile(`^(\d+) minutes$`)

	// gotUnavail.
	reUnavail = regexp.MustCompile("^(?:\t| +)goroutine running on other thread; stack unavailable")

	// gotFileFunc, gotRaceOperationFile, gotRaceGoroutineFile
	// See traceback2() and printFuncName() in src/runtime/traceback.go for more
	// information.
	// - Sometimes the source file comes up as "<autogenerated>". It is the
	//   compiler than generated these, not the runtime.
	// - The tab may be replaced with spaces when a user copy-paste it, handle
	//   this transparently.
	// - "runtime.gopanic" is explicitly replaced with "panic" by
	//   printFuncName().
	// - The +0x123 byte offset is printed when frame.pc > _func.entry. _func is
	//   generated by the linker.
	// - fp=0x123 sp=0x123 pc=0x123 is appended when the runtime is throwing or
	//   with GOTRACEBACK=system. These are discarded.
	// - The compiler records "??" when a -trimpath rewrite leaves an empty
	//   source path, see AbsFile() in src/cmd/internal/objabi/line.go.
	//
	// TODO: Accept "?:0 +0x1", which a 386 program prints below
	// "runtime.systemstack_switch(...)" in an ancestor stack
	// (GODEBUG=tracebackancestors=N); the scan stops there with "expected a
	// file after a function".
	reFile = regexp.MustCompile("^(?:\t| +)(\\?\\?|\\<autogenerated\\>|.+\\.(?:go|s))\\:(\\d+)(?:| \\+0x[0-9a-f]+)(?:| fp=0x[0-9a-f]+ sp=0x[0-9a-f]+ pc=0x[0-9a-f]+)$")

	// betweenRoutine, gotRegisters, gotFileFunc, gotFileCreated,
	// gotAncestorElided
	// A line of the register dump that follows the goroutines of a thread.
	reRegisters = regexp.MustCompile(`^` + registerLine + `$`)

	// gotRegisters
	// A line between the registers of a thread and the goroutines of the next
	// one, in any order.
	reRelayLine = regexp.MustCompile(`^(?:|` + relaySeparator + `|` + relaySignal + `|` + relayPC + `|` + relayCgo + `)$`)

	// gotRegisters
	// The held lines, each ending with "\n", before the goroutines of the next
	// thread: the register dump, then the relay lines in the order that the
	// runtime prints them.
	reRelay = regexp.MustCompile(`^(?:` + registerLine + `\n)+\n` + relaySeparator + `\n\n` + relaySignal + `\n` + relayPC + `\n(?:` + relayCgo + `\n)?\n$`)

	// gotRoutineHeader, gotFileFunc
	// A frame of code outside Go that a cgo traceback registered with
	// runtime.SetCgoTraceback returned and no symbolizer named. See
	// traceback2() and printCgoTraceback() in src/runtime/traceback.go.
	reNonGo = regexp.MustCompile(`^non-Go function at pc=(0x[0-9a-f]+)$`)

	// gotFunc
	// The line after the function name that a cgo symbolizer printed: the file
	// and line when the symbolizer returned a file, then the program counter.
	// See printOneCgoTraceback() in src/runtime/traceback.go.
	reCFile = regexp.MustCompile("^(?:\t| +)(?:(.+):(\\d+) )?pc=(0x[0-9a-f]+)$")

	// gotCreated
	// See printcreatedby1() in src/runtime/traceback.go. The runtime omits
	// " in goroutine N" when the creating goroutine ID is 0.
	reCreated = regexp.MustCompile(`^created by (.+?)(?: in goroutine (\d+))?$`)

	// gotFileFunc, gotFileCreated, gotAncestorElided
	// See printAncestorTraceback() in src/runtime/traceback.go.
	reAncestor = regexp.MustCompile(`^\[originating from goroutine (\d+)\]:$`)

	// gotFunc, gotRaceOperationFunc, gotRaceGoroutineFunc.
	reFunc = regexp.MustCompile(`^(.+)\((.*)\)$`)

	// Race reports: see PrintReport() in the SANITIZER_GO branch of
	// https://github.com/llvm/llvm-project/blob/HEAD/compiler-rt/lib/tsan/rtl/tsan_report.cpp,
	// built into src/runtime/race/*.syso. Go only prints "WARNING: DATA RACE"
	// reports: it calls none of the mutex functions of the race runtime, which
	// a "WARNING: DEADLOCK" report needs. A report has no location line:
	// racemalloc() in src/runtime/race.go records no allocation stack, so no
	// "Heap block", and raceSymbolizeData() only finds heap objects, so no
	// "Global var".

	// gotRaceOperationFile, gotRaceGoroutineFile
	// The file line that follows function raceUnknownFunc: the runtime returns
	// file "-", line 0 and the program counter as the offset.
	reRaceUnknownFile = regexp.MustCompile(`^(?:\t| +)-:0 \+(0x[0-9a-f]+)$`)

	// gotRaceHeader2, betweenRaceOperations
	// The current memory access, then the previous one; see PrintMop().
	reRaceOperation = regexp.MustCompile(`^(Read|Write|Previous read|Previous write) at (0x[0-9a-f]+) by (?:goroutine (\d+)|main goroutine):$`)

	// betweenRaceOperations, betweenRaceGoroutines
	// See PrintThread().
	reRaceGoroutine = regexp.MustCompile(`^Goroutine (\d+) \((running|finished)\) created at:$`)
)

// state is the state of the scan to detect and process a stack trace.
//
// The scan starts in looking. Each state names the states that it comes from
// and goes to, in declaration order. A line that does not fit moves the scan
// to done when it may follow a snapshot, back to looking after a lone race
// header line, and otherwise keeps the state and ends the snapshot with an
// error. In a goroutine dump, a non-empty line without the indentation of the
// first goroutine header moves the scan to done, with an error when the last
// goroutine misses a line.
type state int

const (
	// Haven't found a stack trace yet.
	// from: gotRaceHeader1
	// to: gotRoutineHeader, gotRaceHeader1
	looking state = iota

	// Done processing a stack trace.
	// from: betweenRoutine, gotRegisters, gotRoutineHeader, gotFunc, gotCreated,
	// gotFileFunc, gotFileCreated, gotAncestorElided, gotUnavail,
	// gotRaceGoroutineFile.
	done

	// Panic stack trace:.

	// Signature: ""
	// An empty line between goroutines.
	// from: gotFileFunc, gotFileCreated, gotAncestorElided, gotUnavail
	// to: done, gotRegisters, gotRoutineHeader
	betweenRoutine
	// Regexp: reRegisters, reRelayLine, reRelay
	// Signature: "rax    0x0", "-----", "SIGQUIT: quit"
	// The register dump of a thread, then the relay lines. The lines are held
	// until a goroutine header follows them in the order of reRelay; the
	// snapshot otherwise ends before them.
	// from: betweenRoutine, gotFileFunc, gotFileCreated, gotAncestorElided
	// to: done, gotRoutineHeader
	gotRegisters
	// Regexp: reRoutineHeader
	// Signature: "goroutine 1 [running]:"
	// Goroutine header was found. From gotFileFunc, it is the goroutine that a
	// thread runs after the frames of its system stack, goroutine 0. From
	// gotRegisters or gotFileFunc, a goroutine other than 0 replaces the one
	// with its ID that the first thread of a crash dump printed.
	// from: looking, betweenRoutine, gotRegisters, gotFileFunc
	// to: done, gotFunc, gotFileFunc, gotUnavail
	gotRoutineHeader
	// Signature: "main.main()", "crashC", "main.main(...)"
	// A function line is held: a Go function when a reFile line follows, the
	// name that a cgo symbolizer printed, or "non-Go function", when a reCFile
	// line follows. In an ancestor, only a Go function with "(...)".
	// from: gotRoutineHeader, gotFileFunc
	// to: done, gotFileFunc
	gotFunc
	// Regexp: reCreated
	// Signature: "created by main.init.func4"
	// Goroutine creation line was found.
	// from: gotFileFunc, gotAncestorElided, gotUnavail
	// to: done, gotFileCreated
	gotCreated
	// Regexp: reFile, reCFile, reNonGo, reAncestor
	// Signature: "\t/foo/bar/baz.go:116 +0x35", "[originating from goroutine 1]:"
	// A frame is complete, or an ancestor starts.
	// from: gotRoutineHeader, gotFunc, gotFileCreated, gotAncestorElided
	// to: done, betweenRoutine, gotRegisters, gotRoutineHeader, gotFunc,
	// gotCreated, gotAncestorElided.
	gotFileFunc
	// Regexp: reFile
	// Signature: "\t/foo/bar/baz.go:116 +0x35"
	// File header was found.
	// from: gotCreated
	// to: done, betweenRoutine, gotRegisters, gotFileFunc
	gotFileCreated
	// Constant: additionalFramesElided
	// Signature: "...additional frames elided..."
	// The runtime filled the frames of an ancestor.
	// from: gotFileFunc
	// to: done, betweenRoutine, gotRegisters, gotCreated, gotFileFunc
	gotAncestorElided
	// Regexp: reUnavail
	// Signature: "goroutine running on other thread; stack unavailable"
	// The goroutine runs on another thread; its stack is not printed.
	// from: gotRoutineHeader
	// to: done, betweenRoutine, gotCreated
	gotUnavail

	// Race detector:.

	// Constant: raceHeaderFooter
	// Signature: "=================="
	// from: looking
	// to: looking, gotRaceHeader2
	gotRaceHeader1
	// Constant: raceHeader
	// Signature: "WARNING: DATA RACE"
	// from: gotRaceHeader1
	// to: gotRaceOperationHeader
	gotRaceHeader2
	// Regexp: reRaceOperation
	// Signature: "Read at 0x00c0000e4030 by goroutine 7:",
	// "Previous write at 0x00c0000e4030 by main goroutine:"
	// A race operation was found.
	// from: gotRaceHeader2, betweenRaceOperations
	// to: gotRaceOperationFunc, gotRaceOperationFile
	gotRaceOperationHeader
	// Regexp: reFunc
	// Signature: "  main.panicRace.func1()", "  ??()"
	// Function that caused the race.
	// from: gotRaceOperationHeader, gotRaceOperationFile
	// to: gotRaceOperationFile
	gotRaceOperationFunc
	// Regexp: reFile, reRaceUnknownFile
	// Constant: raceNoStack
	// Signature: "\t/foo/bar/baz.go:116 +0x35", "      -:0 +0x7f41eb82200b",
	// "  [failed to restore the stack]"
	// File header that caused the race, or the line in place of the stack.
	// from: gotRaceOperationHeader, gotRaceOperationFunc
	// to: gotRaceOperationFunc, betweenRaceOperations
	gotRaceOperationFile
	// Signature: ""
	// Empty line between race operations or just after.
	// from: gotRaceOperationFile
	// to: gotRaceOperationHeader, gotRaceGoroutineHeader
	betweenRaceOperations

	// Regexp: reRaceGoroutine
	// Signature: "Goroutine 7 (running) created at:"
	// Goroutine header.
	// from: betweenRaceOperations, betweenRaceGoroutines
	// to: gotRaceGoroutineFunc, gotRaceGoroutineFile
	gotRaceGoroutineHeader
	// Regexp: reFunc
	// Signature: "  main.panicRace.func1()", "  ??()"
	// Function that created the goroutine.
	// from: gotRaceGoroutineHeader, gotRaceGoroutineFile
	// to: gotRaceGoroutineFile
	gotRaceGoroutineFunc
	// Regexp: reFile, reRaceUnknownFile
	// Constant: raceNoStack
	// Signature: "\t/foo/bar/baz.go:116 +0x35", "      -:0 +0x7f41eb82200b",
	// "  [failed to restore the stack]"
	// File header that created the goroutine, or the line in place of the
	// stack.
	// from: gotRaceGoroutineHeader, gotRaceGoroutineFunc
	// to: done, gotRaceGoroutineFunc, betweenRaceGoroutines
	gotRaceGoroutineFile
	// Signature: ""
	// Empty line between race stack traces.
	// from: gotRaceGoroutineFile
	// to: gotRaceGoroutineHeader
	betweenRaceGoroutines
)

// scanningState is the state of the scan to detect and process a stack trace
// and stores the traces found.
type scanningState struct {
	*Snapshot

	state          state
	prefix         []byte
	goroutineIndex int
	// pending is the raw line held in state gotFunc, or the raw lines held in
	// state gotRegisters.
	pending []byte
}

// scan scans one line, updates goroutines and move to the next state.
//
// Returns true if the line was processed and thus should not be printed out.
//
// TODO(maruel): Handle corrupted stack cases:
// - missed stack barrier
// - found next stack barrier at 0x123; expected
// - runtime: unexpected return pc for FUNC_NAME called from 0x123.
func (s *scanningState) scan(line []byte) (bool, error) {
	var cur *Goroutine
	if len(s.Goroutines) != 0 {
		cur = s.Goroutines[len(s.Goroutines)-1]
	}
	trimmed, eol := trimEOL(line)
	if !eol && s.state == looking {
		// A final unterminated line is ignored when no snapshot is active.
		return false, nil
	}

	if len(trimmed) != 0 && len(s.prefix) != 0 {
		// A snapshot is active: only its first goroutine header sets the prefix.
		if !bytes.HasPrefix(trimmed, s.prefix) {
			// The line is not part of the snapshot: it ends there when its last
			// goroutine is complete, as after a line that fits no state.
			st := s.state
			s.state = done
			switch st {
			case betweenRoutine, gotRegisters, gotFileFunc, gotFileCreated, gotAncestorElided:
				return false, nil
			case gotFunc:
				// The error supersedes any about the held line.
				if ok, err := s.takeGoFunc(cur); !ok && err == nil {
					return false, nil
				}
			default:
				// The last goroutine misses a line.
			}
			return false, fmt.Errorf("inconsistent indentation: %q, expected %q", trimmed, s.prefix)
		}
		trimmed = trimmed[len(s.prefix):]
	}

	if len(trimmed) == 0 && s.isSingleComplete() {
		// A goroutine that follows is another dump.
		s.state = done
		return false, nil
	}

	switch s.state {
	case looking, betweenRoutine, gotRegisters:
		// When looking, we could look for '^panic:' but this is more risky, there
		// can be a lot of junk between this and the stack dump.
		if s.state != looking && s.holdRegisters(line, trimmed) {
			return true, nil
		}
		// The goroutines of the next thread follow the held registers only after
		// the relay lines; without them, another dump starts.
		if (s.state != gotRegisters || reRelay.Match(s.heldLines())) && s.scanRoutineHeader(trimmed) {
			return true, nil
		}
		// Switch to race detection mode.
		if s.state == looking && bytes.Equal(trimmed, raceHeaderFooter) {
			// TODO(maruel): We should buffer it in case the next line is not a
			// WARNING so we can output it back.
			s.state = gotRaceHeader1
			return true, nil
		}
		if s.state != looking {
			s.state = done
		}
		return false, nil

	case gotRoutineHeader:
		if reUnavail.Match(trimmed) {
			// Generate a fake stack entry.
			cur.Stack.Calls = []Call{{}}
			cur.Stack.Calls[0].init("<unavailable>", 0)
			// Next line is expected to be an empty line.
			s.state = gotUnavail
			return true, nil
		}
		if found, err := s.scanFuncLine(cur, line, trimmed); found {
			return err == nil, err
		}
		return false, fmt.Errorf("expected a function after a goroutine header, got: %q", bytes.TrimSpace(trimmed))

	case gotFunc:
		// The two file line grammars are disjoint: a Go one ends with the line,
		// " +0x..." or " fp=0x... sp=0x... pc=0x...", a C one with ":line pc=0x..."
		// or is "pc=0x...".
		// Past this point, an error ends the snapshot.
		s.state = done
		if m := reFile.FindSubmatch(trimmed); m != nil {
			if ok, err := s.takeGoFunc(cur); !ok {
				return false, err
			}
			st, _ := cur.section()
			if err := st.Calls[len(st.Calls)-1].initFile(m, trimmed); err != nil {
				return false, err
			}
			s.state = gotFileFunc
			return true, nil
		}
		// The runtime prints no frame of code outside Go in an ancestor.
		if m := reCFile.FindSubmatch(trimmed); m != nil && len(cur.Ancestors) == 0 {
			c := Call{}
			if name := s.heldName(); !bytes.Equal(name, nonGoFunction) {
				n := string(name)
				c.Func = Func{Complete: n, Name: n}
			}
			if m[1] != nil {
				if err := c.initFile(m, trimmed); err != nil {
					return false, err
				}
			}
			var err error
			if c.PC, err = parsePC(m[3], trimmed); err != nil {
				return false, err
			}
			cur.Stack.Calls = append(cur.Stack.Calls, c)
			s.pending = s.pending[:0]
			s.state = gotFileFunc
			return true, nil
		}
		if ok, err := s.takeGoFunc(cur); !ok {
			return false, err
		}
		return false, fmt.Errorf("expected a file after a function, got: %q", bytes.TrimSpace(trimmed))

	case gotCreated:
		_, createdBy := cur.section()
		if found, err := parseFile(&createdBy.Calls[0], trimmed); err != nil {
			return false, err
		} else if !found {
			return false, fmt.Errorf("expected a file after a created line, got: %q", trimmed)
		}
		s.state = gotFileCreated
		return true, nil

	case gotFileFunc:
		if found, err := cur.parseCreated(trimmed); found {
			s.state = gotCreated
			return err == nil, err
		}
		if found, err := cur.parseAncestor(trimmed); found {
			return err == nil, err
		}
		if len(cur.Ancestors) != 0 {
			if bytes.Equal(trimmed, additionalFramesElided) {
				cur.Ancestors[len(cur.Ancestors)-1].Stack.Elided = true
				s.state = gotAncestorElided
				return true, nil
			}
		} else if isFramesElidedLine(trimmed) {
			cur.Stack.Elided = true
			// TODO(maruel): New state.
			return true, nil
		}
		if len(trimmed) == 0 {
			s.state = betweenRoutine
			return true, nil
		}
		if s.holdRegisters(line, trimmed) {
			return true, nil
		}
		// A thread interrupted on its system stack, which has goroutine ID 0,
		// prints the goroutine that it runs right after the frames of that
		// stack; see sighandler() in src/runtime/signal_unix.go.
		if cur.ID == 0 && s.scanRoutineHeader(trimmed) {
			return true, nil
		}
		if found, err := s.scanFuncLine(cur, line, trimmed); found {
			return err == nil, err
		}
		s.state = done
		return false, nil

	case gotFileCreated, gotAncestorElided:
		if len(trimmed) == 0 {
			s.state = betweenRoutine
			return true, nil
		}
		if s.holdRegisters(line, trimmed) {
			return true, nil
		}
		if s.state == gotAncestorElided {
			if found, err := cur.parseCreated(trimmed); found {
				s.state = gotCreated
				return err == nil, err
			}
		}
		if found, err := cur.parseAncestor(trimmed); found {
			s.state = gotFileFunc
			return err == nil, err
		}
		s.state = done
		return false, nil

	case gotUnavail:
		if len(trimmed) == 0 {
			s.state = betweenRoutine
			return true, nil
		}
		if found, err := cur.parseCreated(trimmed); found {
			s.state = gotCreated
			return err == nil, err
		}
		return false, fmt.Errorf("expected empty line after unavailable stack, got: %q", bytes.TrimSpace(trimmed))

		// Race detector.

	case gotRaceHeader1:
		if bytes.Equal(trimmed, raceHeader) {
			// TODO(maruel): We should buffer it in case the next line is not a
			// WARNING so we can output it back.
			s.state = gotRaceHeader2
			return true, nil
		}
		// TODO(maruel): While this shouldn't error out, it should still force the
		// output of raceHeaderFooter.
		s.state = looking
		return false, nil

	case gotRaceHeader2:
		if found, err := s.scanRaceOperation(trimmed); found {
			return err == nil, err
		}
		return false, fmt.Errorf("expected race condition, got: %q", bytes.TrimSpace(trimmed))

	case gotRaceOperationHeader, gotRaceOperationFile:
		if s.state == gotRaceOperationFile && len(trimmed) == 0 {
			s.state = betweenRaceOperations
			return true, nil
		}
		if s.state == gotRaceOperationHeader && bytes.Equal(trimLeftSpace(trimmed), raceNoStack) {
			s.state = gotRaceOperationFile
			return true, nil
		}
		c := Call{}
		if found, err := parseFunc(&c, trimLeftSpace(trimmed)); found {
			// Increase performance by always allocating 4 calls minimally.
			if cur.Stack.Calls == nil {
				cur.Stack.Calls = make([]Call, 0, 4)
			}
			cur.Stack.Calls = append(cur.Stack.Calls, c)
			s.state = gotRaceOperationFunc
			return err == nil, err
		}
		if s.state == gotRaceOperationFile {
			return false, fmt.Errorf("expected an empty line after a race file, got: %q", trimmed)
		}
		return false, fmt.Errorf("expected a function after a race operation, got: %q", trimmed)

	case gotRaceOperationFunc:
		if found, err := cur.Stack.Calls[len(cur.Stack.Calls)-1].parseRaceFile(trimmed); err != nil {
			return false, err
		} else if !found {
			return false, fmt.Errorf("expected a file after a race function, got: %q", trimmed)
		}
		s.state = gotRaceOperationFile
		return true, nil

	case betweenRaceOperations, betweenRaceGoroutines:
		if s.state == betweenRaceOperations {
			if found, err := s.scanRaceOperation(trimmed); found {
				return err == nil, err
			}
		}
		if match := reRaceGoroutine.FindSubmatch(trimmed); match != nil {
			id, ok := atou(match[1])
			if !ok {
				return false, fmt.Errorf("failed to parse goroutine id on line: %q", bytes.TrimSpace(trimmed))
			}
			i := slices.IndexFunc(s.Goroutines, func(g *Goroutine) bool { return g.ID == id })
			if i == -1 {
				// With GORACE=print_full_thread_history=1, the race runtime also
				// prints the goroutines that created those of the report.
				i = len(s.Goroutines)
				s.Goroutines = append(s.Goroutines, &Goroutine{ID: id})
			}
			s.Goroutines[i].State = string(match[2])
			s.goroutineIndex = i
			s.state = gotRaceGoroutineHeader
			return true, nil
		}
		return false, fmt.Errorf("expected an operator or goroutine, got: %q", trimmed)

	case gotRaceGoroutineHeader, gotRaceGoroutineFile:
		if s.state == gotRaceGoroutineFile {
			if len(trimmed) == 0 {
				s.state = betweenRaceGoroutines
				return true, nil
			}
			if bytes.Equal(trimmed, raceHeaderFooter) {
				s.state = done
				return true, nil
			}
		} else if bytes.Equal(trimLeftSpace(trimmed), raceNoStack) {
			s.state = gotRaceGoroutineFile
			return true, nil
		}
		g := s.Goroutines[s.goroutineIndex]
		c := Call{}
		if found, err := parseFunc(&c, trimLeftSpace(trimmed)); found {
			g.CreatedBy.Calls = append(g.CreatedBy.Calls, c)
			s.state = gotRaceGoroutineFunc
			return err == nil, err
		}
		return false, fmt.Errorf("expected a function after a race operation or a race file, got: %q", trimmed)

	case gotRaceGoroutineFunc:
		c := s.Goroutines[s.goroutineIndex].CreatedBy.Calls
		if found, err := c[len(c)-1].parseRaceFile(trimmed); err != nil {
			return false, err
		} else if !found {
			return false, fmt.Errorf("expected a file after a race function, got: %q", trimmed)
		}
		s.state = gotRaceGoroutineFile
		return true, nil

	default:
		return false, errors.New("internal error")
	}
}

// isSingleComplete returns true when the snapshot is a dump of only the calling
// goroutine, by runtime.Stack(buf, false), and only an ancestor can follow.
//
// The first frame is the caller of runtime.Stack, which tells whether it asked
// for all the goroutines.
func (s *scanningState) isSingleComplete() bool {
	if (s.state != gotFileCreated && s.state != gotFileFunc) || len(s.Goroutines) != 1 {
		return false
	}
	g := s.Goroutines[0]
	if len(g.Stack.Calls) == 0 {
		return false
	}
	switch g.Stack.Calls[0].Func.Complete {
	case "runtime/debug.Stack",
		"net/http.(*conn).serve.func1",
		// HTTP/2 as of Go 1.27, in older versions, and in x/net.
		"net/http/internal/http2.(*serverConn).runHandler.func1",
		"net/http.(*http2serverConn).runHandler.func1",
		"golang.org/x/net/http2.(*serverConn).runHandler.func1":
	default:
		return false
	}
	if s.state == gotFileCreated {
		return true
	}
	// The main goroutine has no creator.
	st, _ := g.section()
	return len(st.Calls) != 0 && st.Calls[len(st.Calls)-1].Func.Complete == "main.main"
}

// scanFuncLine scans the first line of a frame: a complete frame of code
// outside Go without a symbolizer, or a line held until the next one decides
// whether it is a Go function or the name of a function outside Go.
//
// It only returns an error if it also returns true.
func (s *scanningState) scanFuncLine(g *Goroutine, line, trimmed []byte) (bool, error) {
	// The runtime prints no frame of code outside Go in an ancestor.
	if m := reNonGo.FindSubmatch(trimmed); m != nil && len(g.Ancestors) == 0 {
		pc, err := parsePC(m[1], trimmed)
		if err != nil {
			return true, err
		}
		g.Stack.Calls = append(g.Stack.Calls, Call{PC: pc})
		s.state = gotFileFunc
		return true, nil
	}
	// The runtime prints a function at the start of the line.
	if len(trimmed) == 0 || trimmed[0] == ' ' || trimmed[0] == '\t' {
		return false, nil
	}
	s.pending = append(s.pending[:0], line...)
	s.state = gotFunc
	return true, nil
}

// scanRoutineHeader parses a goroutine header and starts its goroutine. It
// releases the held lines.
//
// The indentation of the first header is the prefix of every line of the
// snapshot; scan removes it from the others, so they have none left.
func (s *scanningState) scanRoutineHeader(trimmed []byte) bool {
	match := reRoutineHeader.FindSubmatch(trimmed)
	if match == nil {
		return false
	}
	if s.state != looking && len(match[1]) != 0 {
		return false
	}
	set := match[5]
	if match[4] != nil {
		set = match[4]
	}
	id, idOK := atou(match[2])
	labels, labelsOK := parseLabels(set)
	if !idOK || !labelsOK {
		return false
	}
	// See runtime/traceback.go.
	// "<state>, \d+ minutes, locked to thread"
	items := bytes.Split(match[3], commaSpace)
	sleep := 0
	locked := false
	for i := 1; i < len(items); i++ {
		if bytes.Equal(items[i], lockedToThread) {
			locked = true
			continue
		}
		// Look for duration, if any.
		if match2 := reMinutes.FindSubmatch(items[i]); match2 != nil {
			sleep, _ = atou(match2[1])
		}
	}
	if id != 0 && (s.state == gotRegisters || s.state == gotFileFunc) {
		// A thread that the signal of a crash dump is relayed to prints the
		// goroutine that it runs, after the relay lines or after the frames of
		// its system stack, goroutine 0. The first thread printed it already, as
		// running on another thread without its stack, or with the stack of
		// its system call; this print replaces it.
		s.Goroutines = slices.DeleteFunc(s.Goroutines, func(g *Goroutine) bool { return g.ID == id })
	}
	g := &Goroutine{
		State:    string(items[0]),
		SleepMin: sleep,
		SleepMax: sleep,
		Locked:   locked,
		ID:       id,
		Labels:   labels,
		First:    len(s.Goroutines) == 0,
	}
	// Increase performance by always allocating 4 goroutines minimally.
	if s.Goroutines == nil {
		s.Goroutines = make([]*Goroutine, 0, 4)
	}
	s.Goroutines = append(s.Goroutines, g)
	if s.state == looking {
		// TODO: Accept a text prefix, e.g. a timestamp or "[pod] " that a log
		// collector adds to each line. Only spaces and tabs are matched, so
		// such a dump, or a race report, passes through as text.
		s.prefix = append([]byte{}, match[1]...)
	}
	s.state = gotRoutineHeader
	s.pending = s.pending[:0]
	return true
}

// scanRaceOperation parses the header of a memory access of a race report, the
// current one then the previous one, and starts its goroutine.
//
// It only returns an error if it also returns true.
func (s *scanningState) scanRaceOperation(trimmed []byte) (bool, error) {
	m := reRaceOperation.FindSubmatch(trimmed)
	if m == nil {
		return false, nil
	}
	op, previous := bytes.CutPrefix(m[1], racePrevious)
	if previous != (len(s.Goroutines) != 0) {
		return false, nil
	}
	addr, err := strconv.ParseUint(unsafeString(m[2]), 0, 64)
	if err != nil {
		return true, fmt.Errorf("failed to parse address on line: %q", bytes.TrimSpace(trimmed))
	}
	id := raceMainGoroutineID
	if m[3] != nil {
		var ok bool
		if id, ok = atou(m[3]); !ok {
			return true, fmt.Errorf("failed to parse goroutine id on line: %q", bytes.TrimSpace(trimmed))
		}
	}
	s.Goroutines = append(s.Goroutines, &Goroutine{ID: id, First: !previous, RaceWrite: bytes.EqualFold(op, raceWrite), RaceAddr: addr})
	s.state = gotRaceOperationHeader
	return true, nil
}

// holdRegisters holds a line of a register dump that follows a goroutine and,
// once in state gotRegisters, a relay line.
func (s *scanningState) holdRegisters(line, trimmed []byte) bool {
	if !reRegisters.Match(trimmed) && (s.state != gotRegisters || !reRelayLine.Match(trimmed)) {
		return false
	}
	s.pending = append(s.pending, line...)
	s.state = gotRegisters
	return true
}

// heldLines returns the lines held in state gotRegisters without the prefix,
// each ending with "\n".
func (s *scanningState) heldLines() []byte {
	var b []byte
	for l := range bytes.Lines(s.pending) {
		l, _ = trimEOL(l)
		b = append(append(b, bytes.TrimPrefix(l, s.prefix)...), '\n')
	}
	return b
}

// heldName returns the held line without its prefix and line ending.
func (s *scanningState) heldName() []byte {
	l, _ := trimEOL(s.pending)
	return l[len(s.prefix):]
}

// takeGoFunc appends the held line as a Go function call to the stack of g
// or of its last ancestor and releases it. It returns false when the held line
// is not one, which ends the snapshot before it, an error right after the
// goroutine header or for a call of an ancestor with arguments other than
// "...". It also returns false with the error of arguments that do not parse;
// the call is appended without them and the held line stays in the suffix.
func (s *scanningState) takeGoFunc(g *Goroutine) (bool, error) {
	c := Call{}
	found, err := parseFunc(&c, s.heldName())
	if !found {
		if len(g.Stack.Calls) == 0 {
			return false, fmt.Errorf("expected a function after a goroutine header, got: %q", bytes.TrimSpace(s.pending))
		}
		return false, nil
	}
	if err == nil && len(g.Ancestors) != 0 && (!c.Args.Elided || len(c.Args.Values) != 0) {
		return false, fmt.Errorf("expected a function with (...) in an ancestor, got: %q", bytes.TrimSpace(s.pending))
	}
	st, _ := g.section()
	// Increase performance by always allocating 4 calls minimally.
	if st.Calls == nil {
		st.Calls = make([]Call, 0, 4)
	}
	st.Calls = append(st.Calls, c)
	if err != nil {
		return false, err
	}
	s.pending = s.pending[:0]
	return true, nil
}

// isFramesElidedLine returns true for "...N frames elided...".
func isFramesElidedLine(line []byte) bool {
	n, ok := bytes.CutPrefix(line, threeDots)
	if !ok {
		return false
	}
	if n, ok = bytes.CutSuffix(n, []byte(" frames elided...")); !ok {
		return false
	}
	_, ok = atou(n)
	return ok
}

// parseFunc only return an error if it also returns true.
//
// Uses reFunc.
func parseFunc(c *Call, line []byte) (bool, error) {
	if match := reFunc.FindSubmatch(line); match != nil {
		if err := c.Func.Init(string(match[1])); err != nil {
			return true, err
		}
		// It is also done in c.init() but do it here in case of a corrupted trace
		// for the file section.
		c.ImportPath = c.Func.ImportPath

		args, err := parseArgs(match[2])
		if err != nil {
			return true, fmt.Errorf("%w on line: %q", err, bytes.TrimSpace(line))
		}
		c.Args = args
		return true, nil
	}
	return false, nil
}

// parseArgs parses a collection of comma-separated arguments into an Args
// struct.
func parseArgs(line []byte) (Args, error) {
	const maxDepth = 6 // 5 from traceback.go, +1 for top level
	var args Args
	frames := [maxDepth]*Args{&args}
	stack := frames[:1]
	for s := range bytes.SplitSeq(line, commaSpace) {
		opened, a, closed := trimCurlyBrackets(s)
		for range opened {
			cur := stack[len(stack)-1]
			cur.Values = append(cur.Values, Arg{})
			next := &cur.Values[len(cur.Values)-1]
			next.IsAggregate = true
			if len(stack) == maxDepth {
				return Args{}, errors.New("nested aggregate-typed arguments exceeded depth limit")
			}
			stack = stack[:len(stack)+1]
			stack[len(stack)-1] = &next.Fields
		}
		if len(a) > 0 {
			cur := stack[len(stack)-1]
			switch {
			case bytes.Equal(a, threeDots):
				cur.Elided = true
			case bytes.Equal(a, underscore):
				arg := Arg{IsOffsetTooLarge: true}
				cur.Values = append(cur.Values, arg)
			default:
				inaccurate := bytes.HasSuffix(a, inaccurateQuestionMark)
				if inaccurate {
					a = a[:len(a)-len(inaccurateQuestionMark)]
				}

				v, err := strconv.ParseUint(unsafeString(a), 0, 64)
				if err != nil {
					return Args{}, errors.New("failed to parse int")
				}
				// Assume the stack was generated with the same bitness (32 vs 64) as
				// the code processing it.
				arg := Arg{Value: v, IsPtr: v > pointerFloor && v < pointerCeiling, IsInaccurate: inaccurate}
				cur.Values = append(cur.Values, arg)
			}
		}
		for range closed {
			if len(stack) == 1 {
				return Args{}, errors.New("unmatched closing curly bracket")
			}
			stack = stack[:len(stack)-1]
		}
	}
	if len(stack) != 1 {
		return Args{}, errors.New("unmatched opening curly bracket")
	}
	return args, nil
}

// parseFile only return an error if also processing a Call.
//
// Uses reFile.
func parseFile(c *Call, line []byte) (bool, error) {
	if match := reFile.FindSubmatch(line); match != nil {
		return true, c.initFile(match, line)
	}
	return false, nil
}

// parsePC parses the program counter b of a frame on line.
func parsePC(b, line []byte) (uint64, error) {
	pc, err := strconv.ParseUint(unsafeString(b), 0, 64)
	if err != nil {
		return 0, fmt.Errorf("failed to parse pc on line: %q", bytes.TrimSpace(line))
	}
	return pc, nil
}

// trimEOL returns line without its line ending, and whether it had one.
func trimEOL(line []byte) ([]byte, bool) {
	if l, ok := bytes.CutSuffix(line, crlf); ok {
		return l, true
	}
	return bytes.CutSuffix(line, lf)
}

// hasPrefix returns true if any of s is the prefix of p.
func hasPrefix(p string, s map[string]string) bool {
	lp := len(p)
	for prefix := range s {
		if l := len(prefix); lp > l+1 && p[:l] == prefix && p[l] == '/' {
			return true
		}
	}
	return false
}

// hasSrcPrefix returns true if any of s is the prefix of p with /src/ or
// /pkg/mod/.
func hasSrcPrefix(p string, s map[string]string) bool {
	lp := len(p)
	const src = "/src/"
	const pkgmod = "/pkg/mod/"
	for prefix := range s {
		l := len(prefix)
		if lp > l+len(src) && p[:l] == prefix && p[l:l+len(src)] == src {
			return true
		}
		if lp > l+len(pkgmod) && p[:l] == prefix && p[l:l+len(pkgmod)] == pkgmod {
			return true
		}
	}
	return false
}

// modCachePath returns the path relative to GOPATH/pkg/mod of the source path
// p that a -trimpath build prints for a module with a version,
// "<module>@<version>/<file>", e.g. "github.com/!burnt!sushi/toml@v1.3.2/a.go"
// for "github.com/BurntSushi/toml@v1.3.2/a.go", or "" for another path. A
// module path does not start with '/' nor holds ':', as a Windows drive does.
func modCachePath(p string) string {
	mod, rest, ok := strings.Cut(p, "@")
	if !ok || strings.HasPrefix(mod, "/") || strings.IndexByte(mod, ':') != -1 {
		return ""
	}
	v, file, ok := strings.Cut(rest, "/")
	if !ok {
		return ""
	}
	return escapeModPath(mod+"@"+v) + "/" + file
}

// getFiles returns all the source files deduped and ordered.
func getFiles(goroutines []*Goroutine) []string {
	files := map[string]struct{}{}
	for _, g := range goroutines {
		for c := range g.frames() {
			// The roots come from Go frames; a C frame is classified by them. The
			// test main has no file.
			if c.PC == 0 && !c.isTestMain() {
				files[c.RemoteSrcPath] = struct{}{}
			}
		}
	}
	if len(files) == 0 {
		return nil
	}
	out := make([]string, 0, len(files))
	for f := range files {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

// splitPath splits a path using "/" as separator into its components.
//
// The first item has its initial path separator kept.
func splitPath(p string) []string {
	if p == "" {
		return nil
	}
	var out []string
	s := ""
	for _, c := range p {
		if c != '/' || (len(out) == 0 && strings.Count(s, "/") == len(s)) {
			s += string(c)
		} else if s != "" {
			out = append(out, s)
			s = ""
		}
	}
	if s != "" {
		out = append(out, s)
	}
	return out
}

// isFile returns true if the path is a valid file.
func isFile(p string) bool {
	// TODO(maruel): Is it faster to open the file or to stat it? Worth a perf
	// test on Windows.
	i, err := os.Stat(p)
	return err == nil && !i.IsDir()
}

// isRootedIn returns a root if the file split in parts exists under root.
//
// Uses "/" as path separator.
func isRootedIn(root string, parts []string) string {
	for i := 1; i < len(parts); i++ {
		suffix := pathJoin(parts[i:]...)
		if isFile(pathJoin(root, suffix)) {
			return pathJoin(parts[:i]...)
		}
	}
	return ""
}

// reModule find the module line in a go.mod file. It works even on CRLF file.
var reModule = regexp.MustCompile(`(?m)^module\s+([^\n\r]+)\r?$`)

type gomodCache map[string]struct{}

// isGoModule returns the string to the directory containing a go.mod file, and
// the go import path it represents, if found.
func (g *gomodCache) isGoModule(parts []string) (root, importPath string) {
	for i := len(parts); i > 0; i-- {
		prefix := pathJoin(parts[:i]...)
		// Was already looked up.
		if _, ok := (*g)[prefix]; ok {
			break
		}
		(*g)[prefix] = struct{}{}
		p := pathJoin(prefix, "go.mod")
		if runtime.GOOS == "windows" {
			p = strings.ReplaceAll(p, "/", pathSeparator)
		}
		/* #nosec G304 */
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if match := reModule.FindSubmatch(b); match != nil {
			return prefix, string(match[1])
		}
	}
	return "", ""
}

// getGOPATHs returns parsed GOPATH or its default, using "/" as path separator.
func getGOPATHs() []string {
	var out []string
	if gp := os.Getenv("GOPATH"); gp != "" {
		for _, v := range filepath.SplitList(gp) {
			// Disallow non-absolute paths?
			if v != "" {
				if runtime.GOOS == "windows" {
					v = strings.ReplaceAll(v, pathSeparator, "/")
				}
				// Trim trailing "/".
				if l := len(v); v[l-1] == '/' {
					v = v[:l-1]
				}
				out = append(out, v)
			}
		}
	}
	if len(out) == 0 {
		var homeDir string
		u, err := user.Current()
		if err != nil {
			homeDir = os.Getenv("HOME")
			if homeDir == "" {
				panic(fmt.Sprintf("Could not get current user or $HOME: %s\n", err.Error()))
			}
		} else {
			homeDir = u.HomeDir
		}
		p := homeDir + "/go"
		if runtime.GOOS == "windows" {
			p = strings.ReplaceAll(p, pathSeparator, "/")
		}
		out = []string{p}
	}
	return out
}

// atou is a fast Atoi() function.
//
// It is a very simplified version of strconv.Atoi() that it never go into the
// slow path and it operates on []byte instead of string so it doesn't do
// memory allocation. It will fail on edge cases like prefix of zeros and other
// things that the panic stack trace generator never outputs.
//
// It doesn't handle negative values.
func atou(s []byte) (int, bool) {
	if l := len(s); strconv.IntSize == 32 && (0 < l && l < 10) || strconv.IntSize == 64 && (0 < l && l < 19) {
		n := 0
		for _, ch := range s {
			if ch -= '0'; ch > 9 {
				return 0, false
			}
			n = n*10 + int(ch)
		}
		return n, true
	}
	return 0, false
}

// parseLabels parses a label set matched by reRoutineHeader, or nil.
//
// It returns false when a quoted key or value is not a valid Go string
// literal.
func parseLabels(set []byte) ([]Label, bool) {
	if set == nil {
		return nil, true
	}
	pairs := reLabel.FindAllSubmatch(set, -1)
	labels := make([]Label, len(pairs))
	for i, p := range pairs {
		k, ok := unquoteLabel(p[1])
		if !ok {
			return nil, false
		}
		v, ok := unquoteLabel(p[2])
		if !ok {
			return nil, false
		}
		labels[i] = Label{Key: k, Value: v}
	}
	return labels, true
}

// unquoteLabel decodes a label key or value matched by labelToken.
func unquoteLabel(b []byte) (string, bool) {
	if len(b) == 0 || b[0] != '"' {
		return string(b), true
	}
	s, err := strconv.Unquote(string(b))
	return s, err == nil
}

// trimLeftSpace is the faster equivalent of bytes.TrimLeft(s, "\t ").
func trimLeftSpace(s []byte) []byte {
	for i, ch := range s {
		if ch != '\t' && ch != ' ' {
			return s[i:]
		}
	}
	return nil
}

// trimCurlyBrackets is the faster equivalent of
// bytes.TrimRight(bytes.TrimLeft(s, "{"), "}"). The function
// also returns the number of curly brackets trimmed from the
// left and the right.
func trimCurlyBrackets(s []byte) (left int, trimmed []byte, right int) {
	i, j := 0, len(s)
	for ; i < j; i++ {
		if s[i] != '{' {
			break
		}
	}
	for ; i < j; j-- {
		if s[j-1] != '}' {
			break
		}
	}
	return i, s[i:j], len(s) - j
}

// unsafeString performs an unsafe conversion from a []byte to a string. The
// returned string will share the underlying memory with the []byte which thus
// allows the string to be mutable through the []byte. We're careful to use
// this method only in situations in which the []byte will not be modified.
//
// A workaround for the absence of https://github.com/golang/go/issues/2632.
func unsafeString(b []byte) string {
	/* #nosec G103 */
	return *(*string)(unsafe.Pointer(&b))
}
