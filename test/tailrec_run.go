// run

// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Test that self tail-recursion elimination preserves semantics
// and runs deep recursions in constant stack space.

package main

import (
	"fmt"
	"runtime/debug"
)

const deep = 10_000_000

func sum(n, acc int) int {
	if n == 0 {
		return acc
	}
	return sum(n-1, acc+n)
}

func countdown(n int, out *int) {
	if n == 0 {
		return
	}
	*out++
	countdown(n-1, out)
}

// Arguments are evaluated before any parameter is assigned.
func swap(a, b string, n int) (string, string) {
	if n == 0 {
		return a, b
	}
	return swap(b, a, n-1)
}

// Named results start at zero in every activation.
func named(n int) (r int) {
	r += n
	if n == 0 {
		return
	}
	return named(n - 1)
}

// Locals start at zero in every activation.
func local(n int) int {
	var x int
	x++
	if n > 0 {
		return local(n - 1)
	}
	return x
}

// Locals whose address escapes are distinct in every activation.
var ptrs []*int

func localAddr(n int) {
	x := n
	ptrs = append(ptrs, &x)
	if n == 0 {
		return
	}
	localAddr(n - 1)
}

// Closures over locals see the activation's own variable.
var funcs []func() int

func localClosure(n int) {
	x := n
	funcs = append(funcs, func() int { return x })
	if n == 0 {
		return
	}
	localClosure(n - 1)
}

type list struct {
	v    int
	next *list
}

func (l *list) last() int {
	if l.next == nil {
		return l.v
	}
	return l.next.last()
}

func variadic(n int, xs ...int) int {
	if n == 0 {
		return len(xs)
	}
	return variadic(n-1, append(xs, n)...)
}

// Argument side effects happen in order, once per call.
var trace []int

func note(x int) int {
	trace = append(trace, x)
	return x
}

func order(a, b, n int) int {
	if n == 0 {
		return a + b
	}
	return order(note(n), note(-n), n-1)
}

func gsum[T int | float64](xs []T, acc T) T {
	if len(xs) == 0 {
		return acc
	}
	return gsum(xs[1:], acc+xs[0])
}

func check(name string, got, want any) {
	if fmt.Sprint(got) != fmt.Sprint(want) {
		panic(fmt.Sprintf("%s: got %v, want %v", name, got, want))
	}
}

func main() {
	// Without tail-recursion elimination, these recursions
	// would exceed this stack limit.
	debug.SetMaxStack(1 << 20)

	check("sum", sum(deep, 0), deep*(deep+1)/2)

	var c int
	countdown(deep, &c)
	check("countdown", c, deep)

	a, b := swap("a", "b", deep+1)
	check("swap", a+b, "ba")

	check("named", named(5), 0)
	check("local", local(5), 1)

	localAddr(3)
	var got []int
	for _, p := range ptrs {
		got = append(got, *p)
	}
	check("localAddr", got, []int{3, 2, 1, 0})

	localClosure(3)
	got = nil
	for _, f := range funcs {
		got = append(got, f())
	}
	check("localClosure", got, []int{3, 2, 1, 0})

	var l *list
	for i := deep; i > 0; i-- {
		l = &list{i, l}
	}
	check("last", l.last(), deep)

	check("variadic", variadic(4), 4)

	check("order", order(0, 0, 2), 0)
	check("trace", trace, []int{2, -2, 1, -1})

	xs := make([]int, deep/10)
	for i := range xs {
		xs[i] = 1
	}
	check("gsum", gsum(xs, 0), deep/10)
}
