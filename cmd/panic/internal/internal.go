// Copyright 2017 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Fixture frames for callbacks, promoted methods, generics, and stale argument words.

// Package internal is for use for panic.
package internal

// Callback calls back a function through an external then internal function.
func Callback(f func()) {
	callback(f)
}

// T has a method that an unnamed struct embedding it promotes.
type T struct{}

// M calls Gen with a type argument whose struct tag holds a '%'.
func (t *T) M() {
	Gen[struct {
		X int `fmt:"%02d"`
	}]()
}

// Raced is written by Gen without synchronization.
var Raced int

// Gen increments Raced.
//
//go:noinline
func Gen[X any]() {
	Raced++
}

// Words is a struct whose words staleWords leaves stale.
type Words struct {
	C complex64
	N int
	S string
}

// Sink keeps the words that [StaleWords] and staleWords use.
var Sink int

// StaleWords calls staleWords, which panics. Only the words of the arguments
// that a function uses after the call are live during the call, so a
// traceback marks the others stale with "?".
func StaleWords(s string, n int, b []byte, e any) {
	staleWords(1+2i, 3-4i, Words{})
	Sink = len(s) + len(b)
	if e != nil {
		Sink++
	}
}

func callback(f func()) {
	f()
}

// staleWords uses c and d after fail returns, which it never does.
//
//go:noinline
func staleWords(c complex128, d complex64, _ Words) { //nolint:unparam // The words of c and d that it uses are live during the call to fail.
	fail()
	Sink = int(real(c)) + int(imag(d))
}

//go:noinline
func fail() {
	panic("stale")
}
