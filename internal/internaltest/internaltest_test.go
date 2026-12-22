// Copyright 2026 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Tests the retrieval of recorded goroutine snapshots.

package internaltest

import (
	"errors"
	"io/fs"
	"testing"
)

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
