// Copyright 2026 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Unsupported-platform fallback for the SIGQUIT scenario.

//go:build !linux

package main

import "fmt"

// panicSigquit needs /proc and tgkill to make the dump the same in every run.
func panicSigquit() {
	_, _ = fmt.Fprintln(stdErr, "'panic sigquit' needs Linux.")
}
