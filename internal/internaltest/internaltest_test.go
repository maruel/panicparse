// Copyright 2026 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Tests the retrieval of recorded goroutine snapshots.

package internaltest

import (
	"errors"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestNeedsRace(t *testing.T) {
	t.Parallel()
	for cmd, want := range map[string]bool{"race": true, "race_main": true, "racer": false, "str": false} {
		if got := NeedsRace(cmd); got != want {
			t.Errorf("NeedsRace(%q) = %t, want %t", cmd, got, want)
		}
	}
}

func TestRecording(t *testing.T) {
	t.Parallel()
	t.Run("error", func(t *testing.T) {
		t.Parallel()
		defer func() {
			err, _ := recover().(error)
			if !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("want a panic with %v, got %v", fs.ErrNotExist, err)
			}
		}()
		Recording("linux_amd64_race", "panicweb")
	})
}

func TestRecordings(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile("capture.sh")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)\nreadonly recordings=\(\n(.*?)\n\)\n`).FindSubmatch(b)
	if m == nil {
		t.Fatal("capture.sh has no list of recordings")
	}
	want := strings.Fields(string(m[1]))
	var got []string
	for dir, scenario := range Recordings() {
		got = append(got, dir+"/"+scenario)
	}
	if !slices.Equal(want, got) {
		t.Fatalf("Recordings() = %q, want the list of capture.sh, %q", got, want)
	}
}
