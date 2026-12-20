// Copyright 2018 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Tests HTML rendering, source links, symbol names, and snapshot output.

package stack

import (
	"bytes"
	"errors"
	"fmt"
	"go/build"
	"html/template"
	"io"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strconv"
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

func TestGenerate(t *testing.T) {
	t.Parallel()
	// Confirms that nobody forgot to regenate data.go.
	htmlRaw, err := loadGoroutines()
	if err != nil {
		t.Fatal(err)
	}
	if string(htmlRaw) != indexHTML {
		t.Fatal("please run go generate")
	}
}

// TestGetSrcBranchURL also tests pkgURL and srcURL and symbol.
func TestGetSrcBranchURL(t *testing.T) {
	t.Parallel()
	ver := runtime.Version()
	const prefix = "devel +"
	if strings.HasPrefix(ver, prefix) {
		ver = ver[len(prefix) : len(prefix)+10]
	}
	ver = url.QueryEscape(ver)
	data := []struct {
		name        string
		c           Call
		url, branch template.URL
		pkgURL      template.URL
		loc         Location
	}{
		{
			"stdlib",
			newCallLocal(
				"net/http.(*Server).Serve",
				Args{},
				goroot+"/src/net/http/server.go",
				2933),
			template.URL("https://github.com/golang/go/blob/" + ver + "/src/net/http/server.go#L2933"), //nolint:gosec // Built from the local toolchain version.
			template.URL(ver), //nolint:gosec // Built from the local toolchain version.
			"https://golang.org/pkg/net/http#Server.Serve",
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
			"v0.1.6",
			"https://pkg.go.dev/github.com/mattn/go-colorable@v0.1.6#NonColorable.Write",
			GoPkg,
		},
		/* TODO(maruel): Fix this.
		{
			"gomodref_with_dot",
			newCallLocal(
				"gopkg.in/fsnotify%2ev1.NewWatcher",
				Args{},
				gopath+"/pkg/mod/gopkg.in/fsnotify.v1@v1.4.7/inotify.go",
				59),
			"file:////home/user/go/pkg/mod/gopkg.in/fsnotify.v1@v1.4.7/inotify.go",
			"v1.4.7",
			"https://pkg.go.dev/gopkg.in/fsnotify.v1@v1.4.7#NewWatcher",
			GoPkg,
		},
		*/
		{
			"gomod_commit_ref",
			newCallLocal(
				"golang.org/x/sys/unix.Nanosleep",
				Args{},
				gopath+"/pkg/mod/golang.org/x/sys@v0.0.0-20200223170610-d5e6a3e2c0ae/unix/zsyscall_linux_amd64.go",
				1160),
			"https://github.com/golang/sys/blob/d5e6a3e2c0ae/unix/zsyscall_linux_amd64.go#L1160",
			"v0.0.0-20200223170610-d5e6a3e2c0ae",
			"https://pkg.go.dev/golang.org/x/sys@v0.0.0-20200223170610-d5e6a3e2c0ae/unix#Nanosleep",
			GoPkg,
		},
		{
			"vendor",
			newCallLocal(
				"github.com/maruel/panicparse/vendor/golang.org/x/sys/unix.Nanosleep",
				Args{},
				gopath+"/src/github.com/maruel/panicparse/vendor/golang.org/x/sys/unix/zsyscall_linux_amd64.go",
				1100),
			"https://github.com/golang/sys/blob/master/unix/zsyscall_linux_amd64.go#L1100",
			"master",
			"https://godoc.org/golang.org/x/sys/unix#Nanosleep",
			GOPATH,
		},
		{
			"cgo_stdlib",
			func() Call {
				c := newCCall("runtime.asmcgocall", goroot+"/src/runtime/asm_amd64.s", 970, 0x47e043)
				c.updateLocations(goroot, goroot, gomods, gopaths)
				return c
			}(),
			template.URL("https://github.com/golang/go/blob/" + ver + "/src/runtime/asm_amd64.s#L970"), //nolint:gosec // Built from the local toolchain version.
			template.URL(ver), //nolint:gosec // Built from the local toolchain version.
			"",
			Stdlib,
		},
		{
			"windows",
			Call{RemoteSrcPath: "c:/random.go"},
			"file:///c:/random.go",
			"",
			"",
			LocationUnknown,
		},
		{
			"windows_local",
			Call{LocalSrcPath: "c:/random.go"},
			"file:///c:/random.go",
			"",
			"",
			LocationUnknown,
		},
		{
			"empty",
			Call{},
			"",
			"",
			"",
			LocationUnknown,
		},
	}
	for i, line := range data {
		t.Run(fmt.Sprintf("%d-%s", i, line.name), func(t *testing.T) {
			t.Parallel()
			link, branch := getSrcBranchURL(&line.c)
			if link != line.url {
				t.Errorf("%q != %q", link, line.url)
			}
			if branch != line.branch {
				t.Errorf("%q != %q", branch, line.branch)
			}
			if link := srcURL(&line.c); link != line.url {
				t.Errorf("%q != %q", link, line.url)
			}
			if link := pkgURL(&line.c); link != line.pkgURL {
				t.Errorf("%q != %q", link, line.pkgURL)
			}
			if line.c.Location != line.loc {
				t.Errorf("%s != %s", line.loc, line.c.Location)
			}
		})
	}
}

func TestSymbol(t *testing.T) {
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
			newFunc("main.baz"),
			"baz",
		},
	}
	for i, line := range data {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			if s := symbol(&line.in); s != line.want {
				t.Fatalf("%q != %q", s, line.want)
			}
		})
	}
}

func TestSnapshot(t *testing.T) {
	t.Parallel()
	t.Run("importDirs", func(t *testing.T) {
		t.Parallel()
		calls := []Call{
			{ImportPath: "main", LocalSrcPath: "/src/m/main.go"},
			{ImportPath: "example.com/m@v1.2.0/sub", LocalSrcPath: "/gopath/pkg/mod/example.com/m@v1.2.0/sub/a.go"},
			{ImportPath: "example.com/n@v1.0.0", LocalSrcPath: "/gopath/pkg/mod/example.com/n@v1.0.0/a.go"},
			{ImportPath: "example.com/n@v1.1.0", LocalSrcPath: "/gopath/pkg/mod/example.com/n@v1.1.0/a.go"},
			{ImportPath: "net/http", LocalSrcPath: "/goroot/src/net/http/server.go"},
			{ImportPath: "net/http", LocalSrcPath: "/goroot/src/net/http/transport.go"},
			{ImportPath: "unknown"},
		}
		// A package that only an ancestor executes.
		ancestors := []Ancestor{{Stack: Stack{Calls: []Call{{ImportPath: "example.com/o@v1.0.0", LocalSrcPath: "/gopath/pkg/mod/example.com/o@v1.0.0/a.go"}}}}}
		s := Snapshot{Goroutines: []*Goroutine{{Stack: Stack{Calls: calls}, Ancestors: ancestors}}}
		want := map[string]string{
			"example.com/m/sub": "/gopath/pkg/mod/example.com/m@v1.2.0/sub",
			"example.com/o":     "/gopath/pkg/mod/example.com/o@v1.0.0",
			// Two versions of a module.
			"example.com/n": "",
			"net/http":      "/goroot/src/net/http",
		}
		if diff := cmp.Diff(want, s.importDirs()); diff != "" {
			t.Fatalf("importDirs (-want +got):\n%s", diff)
		}
	})
	t.Run("ToHTML", func(t *testing.T) {
		t.Parallel()
		t.Run("race", func(t *testing.T) {
			t.Parallel()
			data := internaltest.PanicOutputs()["race"]
			if data == nil {
				t.Skip("-race is unsupported on this platform")
			}
			s, _, err := ScanSnapshot(bytes.NewReader(data), io.Discard, DefaultOpts())
			if err != nil {
				t.Fatal(err)
			}
			if s.Goroutines == nil {
				t.Fatal("missing context")
			}
			if s.Goroutines[0].RaceAddr == 0 {
				t.Fatal("expected a race")
			}
			if !s.IsRace() {
				t.Fatal("expected a race")
			}
			if err := s.ToHTML(io.Discard, ""); err != nil {
				t.Fatal(err)
			}
		})
		t.Run("creators", func(t *testing.T) {
			t.Parallel()
			buf := bytes.Buffer{}
			if err := getHeadersSnapshot(t).ToHTML(&buf, ""); err != nil {
				t.Fatal(err)
			}
			for _, w := range []string{"</span> in goroutine 3</span>", "</span> in goroutine 1</span>"} {
				if !strings.Contains(buf.String(), w) {
					t.Errorf("HTML misses %q", w)
				}
			}
		})
		t.Run("ancestors", func(t *testing.T) {
			t.Parallel()
			buf := bytes.Buffer{}
			if err := getAncestorsSnapshot(t).ToHTML(&buf, ""); err != nil {
				t.Fatal(err)
			}
			want := []string{
				"Originating from goroutine 8" + ancestorsCreatedBy,
				"Originating from goroutine 1",
				"Originating from goroutine 7" + ancestorsCreatedBy,
				"Originating from goroutine 1",
			}
			got := ancestorSummaries(buf.String())
			if diff := cmp.Diff(want, got); diff != "" {
				t.Fatalf("summary mismatch (-want +got):\n%s", diff)
			}
			// The stack of an ancestor follows its summary; the runtime prints no
			// argument.
			wantStack := "</summary><table class=\"stack\"><tr>\n" +
				"<td>0</td>\n<td>\n<a href=\"https://godoc.org/main\">main</a>\n</td>\n<td class=\"hastooltip\">\n" +
				"<span class=\"tooltip\">SrcPath: /gopath/src/github.com/maruel/panicparse/cmd/panic/main.go<br>Func: main.panicGoroutineCreators\n<br>Location: LocationUnknown\n</span>\n" +
				"<a href=\"file:////gopath/src/github.com/maruel/panicparse/cmd/panic/main.go\">main.go:204</a>\n</td>\n" +
				"<td>\n<span class=\"FuncMain Exported\"><a href=\"https://godoc.org/main\">panicGoroutineCreators</a></span>(<span class=\"args\"><span>…</span></span>)\n</td>\n" +
				"</tr></table></details>"
			_, last, _ := strings.Cut(buf.String(), "<summary>Originating from goroutine 1")
			last, _, _ = strings.Cut(last, "</details>")
			compareString(t, wantStack, last+"</details>")
		})
		t.Run("cgo", func(t *testing.T) {
			t.Parallel()
			data := []string{
				"goroutine 1 gp=0x1ada84e781e0 m=0 mp=0x5597a0 [syscall]:",
				"non-Go function",
				"\tpc=0x70b641b01d6f",
				"crashC2",
				"\t/src/cgprobe/c.c:89 pc=0x485c3e",
				"runtime.cgocall(0x48584b, 0x1ada84f1be88)",
				"\t/goroot/src/runtime/cgocall.go:167 +0x4b fp=0x1ada84f1be60 sp=0x1ada84f1be28 pc=0x4777ab",
				"",
			}
			s, _, err := ScanSnapshot(strings.NewReader(strings.Join(data, "\n")), io.Discard, defaultOpts())
			if !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			buf := bytes.Buffer{}
			if err := s.ToHTML(&buf, ""); err != nil {
				t.Fatal(err)
			}
			want := "<table class=\"stack\"><tr>\n" +
				"<td>0</td>\n<td>\n<a href=\"\"></a>\n</td>\n<td class=\"hastooltip\">\n" +
				"<span class=\"tooltip\">SrcPath: <br>Func: \n<br>Location: LocationUnknown\n</span>\n</td>\n" +
				"<td>\n<span class=\"FuncLocationUnknown\">non-Go function</span> pc=0x70b641b01d6f\n</td>\n" +
				"</tr><tr>\n" +
				"<td>1</td>\n<td>\n<a href=\"\"></a>\n</td>\n<td class=\"hastooltip\">\n" +
				"<span class=\"tooltip\">SrcPath: /src/cgprobe/c.c<br>Func: crashC2\n<br>Location: LocationUnknown\n</span>\n" +
				"<a href=\"file:////src/cgprobe/c.c\">c.c:89</a>\n</td>\n" +
				"<td>\n<span class=\"FuncLocationUnknown\">crashC2</span> pc=0x485c3e\n</td>\n" +
				"</tr><tr>\n" +
				"<td>2</td>\n<td>\n<a href=\"https://godoc.org/runtime\">runtime</a>\n</td>\n<td class=\"hastooltip\">\n" +
				"<span class=\"tooltip\">SrcPath: /goroot/src/runtime/cgocall.go<br>Func: runtime.cgocall\n<br>Location: LocationUnknown\n</span>\n" +
				"<a href=\"file:////goroot/src/runtime/cgocall.go\">cgocall.go:167</a>\n</td>\n" +
				"<td>\n<span class=\"FuncLocationUnknown\"><a href=\"https://godoc.org/runtime\">cgocall</a></span>(<span class=\"args\"><span>0x48584b, 0x1ada84f1be88</span></span>)\n</td>\n" +
				"</tr></table>"
			_, got, _ := strings.Cut(buf.String(), "<table class=\"stack\">")
			got, _, _ = strings.Cut(got, "</table>")
			compareString(t, want, "<table class=\"stack\">"+got+"</table>")
		})
		t.Run("labels", func(t *testing.T) {
			t.Parallel()
			buf := bytes.Buffer{}
			if err := getHeadersSnapshot(t).ToHTML(&buf, ""); err != nil {
				t.Fatal(err)
			}
			for _, w := range []string{
				`<span class="labels">{a: &#34;&lt;x y&gt;&#34;, b: 1}</span>`,
				`<span class="labels">{a: &#34;&lt;x y&gt;&#34;}</span>`,
			} {
				if !strings.Contains(buf.String(), w) {
					t.Errorf("HTML misses %q", w)
				}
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

//

// loadGoroutines should match what is in regen.go.
func loadGoroutines() ([]byte, error) {
	htmlRaw, err := os.ReadFile("goroutines.tpl")
	if err != nil {
		return nil, err
	}
	// Strip out leading whitespace.
	re := regexp.MustCompile("(\n[ \t]*)+")
	htmlRaw = re.ReplaceAll(htmlRaw, []byte("\n"))
	return htmlRaw, nil
}

// getHeadersSnapshot returns two goroutines created by one function from
// goroutines 3 and 1, sharing one of their labels.
func getHeadersSnapshot(t *testing.T) *Snapshot {
	data := []string{
		"goroutine 6 [chan receive] {a: \"<x y>\", b: 1}:",
		"main.func·001()",
		"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:72 +0x49",
		"created by main.mainImpl in goroutine 3",
		"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:74 +0xeb",
		"",
		"goroutine 7 [chan receive] {a: \"<x y>\"}:",
		"main.func·001()",
		"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:72 +0x49",
		"created by main.mainImpl in goroutine 1",
		"\t/gopath/src/github.com/maruel/panicparse/stack/stack.go:74 +0xeb",
		"",
	}
	s, _, err := ScanSnapshot(strings.NewReader(strings.Join(data, "\n")), io.Discard, defaultOpts())
	if !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	return s
}

// ancestorsCreatedBy is the HTML of the creator of goroutines 8 and 7 of
// getAncestorsSnapshot.
const ancestorsCreatedBy = ` <span class="created">Created by: <span class="call hastooltip"><span class="tooltip">` +
	"SrcPath: /gopath/src/github.com/maruel/panicparse/cmd/panic/main.go<br>Func: main.panicGoroutineCreators\n<br>Location: LocationUnknown\n" +
	`</span><a href="file:////gopath/src/github.com/maruel/panicparse/cmd/panic/main.go">main.go:204</a> <span class="FuncMain Exported">` +
	"\n" + `<a href="https://godoc.org/main">main.panicGoroutineCreators</a></span>()` + "\n</span></span>"

// reAncestorSummary matches the summary of an ancestor in the HTML output.
var reAncestorSummary = regexp.MustCompile(`(?s)<details class="ancestor"><summary>(.*?)</summary>`)

// ancestorSummaries returns the summaries of the ancestors in the HTML output.
func ancestorSummaries(html string) []string {
	matches := reAncestorSummary.FindAllStringSubmatch(html, -1)
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		out = append(out, m[1])
	}
	return out
}

// getAncestorsSnapshot returns two goroutines with the same signature,
// created by goroutines 8 and 7 that goroutine 1 created, captured from
// "panic goroutine_ancestors".
func getAncestorsSnapshot(t *testing.T) *Snapshot {
	data := []string{
		"goroutine 9 [sleep]:",
		"time.Sleep(0xdf8475800)",
		"\t/goroot/src/runtime/time.go:368 +0x165",
		"main.spawnSleepers.func1()",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:220 +0x2b",
		"created by main.spawnSleepers in goroutine 8",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:218 +0x9f",
		"[originating from goroutine 8]:",
		"main.spawnSleepers(...)",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:218 +0x9f",
		"main.panicGoroutineCreators.func1(...)",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:206 +0x1c",
		"created by main.panicGoroutineCreators",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:204 +0xc6",
		"[originating from goroutine 1]:",
		"main.panicGoroutineCreators(...)",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:204 +0xc6",
		"",
		"goroutine 17 [sleep]:",
		"time.Sleep(0xdf8475800)",
		"\t/goroot/src/runtime/time.go:368 +0x165",
		"main.spawnSleepers.func1()",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:220 +0x2b",
		"created by main.spawnSleepers in goroutine 7",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:218 +0x9f",
		"[originating from goroutine 7]:",
		"main.spawnSleepers(...)",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:218 +0x9f",
		"main.panicGoroutineCreators.func1(...)",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:206 +0x1c",
		"created by main.panicGoroutineCreators",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:204 +0xc6",
		"[originating from goroutine 1]:",
		"main.panicGoroutineCreators(...)",
		"\t/gopath/src/github.com/maruel/panicparse/cmd/panic/main.go:204 +0xc6",
		"",
	}
	s, suffix, err := ScanSnapshot(strings.NewReader(strings.Join(data, "\n")), io.Discard, defaultOpts())
	if !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if len(suffix) != 0 {
		t.Fatalf("unexpected suffix %q", suffix)
	}
	return s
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
							"main.func·001",
							Args{Values: []Arg{{Value: 0x11000000}, {Value: 2}}},
							"/gopath/src/github.com/maruel/panicparse/stack/stack.go",
							72),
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
						newCall(
							"DoStuff",
							Args{Values: []Arg{{Value: 0x11000000}, {Value: 2}}},
							"/gopath/src/foo/bar.go",
							72),
						newCall(
							"doStuffInternal",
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
