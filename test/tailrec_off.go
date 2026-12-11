// run -gcflags=-d=tailrec=0

// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Test that -d=tailrec=0 disables tail-recursion elimination:
// every recursive call keeps its own stack frame.

package main

import (
	"fmt"
	"runtime"
)

//go:noinline
func depth() int {
	pc := make([]uintptr, 1000)
	return runtime.Callers(0, pc)
}

func rec(n int) int {
	if n == 0 {
		return depth()
	}
	return rec(n - 1)
}

func main() {
	const n = 100
	if d0, d := rec(0), rec(n); d-d0 != n {
		panic(fmt.Sprintf("recursion of %d left %d extra frames, want %d", n, d-d0, n))
	}
}
