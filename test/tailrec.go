// errorcheck -0 -d=tailrec=2

// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Test which calls are turned into loops by self tail-recursion
// elimination, and which are not.

package p

// Transformed.

func sum(n, acc int) int {
	if n == 0 {
		return acc
	}
	return sum(n-1, acc+n) // ERROR "tail recursion eliminated: call to sum"
}

func multi(a, b, n int) (int, int) {
	if n == 0 {
		return a, b
	}
	return multi(b, a, n-1) // ERROR "tail recursion eliminated: call to multi"
}

func void(n int, p *int) {
	if n == 0 {
		return
	}
	*p++
	void(n-1, p) // ERROR "tail recursion eliminated: call to void"
}

func voidReturn(n int) {
	if n > 0 {
		voidReturn(n - 1) // ERROR "tail recursion eliminated: call to voidReturn"
		return
	}
	println()
}

func voidIfElse(n int) {
	if n%2 == 0 {
		voidIfElse(n - 1) // ERROR "tail recursion eliminated: call to voidIfElse"
	} else if n > 0 {
		voidIfElse(n - 2) // ERROR "tail recursion eliminated: call to voidIfElse"
	}
}

func inSwitch(a, b uint) uint {
	switch {
	case b == 0:
		return a
	default:
		return inSwitch(b, a%b) // ERROR "tail recursion eliminated: call to inSwitch"
	}
}

func voidSwitch(n int) {
	switch n {
	case 0:
	case 1:
		voidSwitch(0) // ERROR "tail recursion eliminated: call to voidSwitch"
	default:
		voidSwitch(n - 1) // ERROR "tail recursion eliminated: call to voidSwitch"
	}
}

func inLoop(n int) int {
	for i := 0; i < n; i++ {
		if i == 3 {
			return inLoop(n - 1) // ERROR "tail recursion eliminated: call to inLoop"
		}
	}
	return n
}

func named(n int) (r int) {
	r += n
	if n == 0 {
		return
	}
	return named(n - 1) // ERROR "tail recursion eliminated: call to named"
}

type T struct{ k int }

func (t T) value(n int) int {
	if n == 0 {
		return t.k
	}
	return T{t.k + 1}.value(n - 1) // ERROR "tail recursion eliminated: call to T.value"
}

func (t *T) pointer(n int) int {
	if n == 0 {
		return t.k
	}
	return t.pointer(n - 1) // ERROR "tail recursion eliminated: call to \(\*T\).pointer"
}

func variadic(n int, xs ...int) int {
	if n == 0 {
		return len(xs)
	}
	return variadic(n-1, append(xs, n)...) // ERROR "tail recursion eliminated: call to variadic"
}

func variadicImplicit(n int, xs ...int) int {
	if n == 0 {
		return len(xs)
	}
	return variadicImplicit(n-1, n, n) // ERROR "tail recursion eliminated: call to variadicImplicit"
}

func blankParam(n int, _ string) int {
	if n == 0 {
		return 0
	}
	return blankParam(n-1, "x") // ERROR "tail recursion eliminated: call to blankParam"
}

// A closure that does not capture parameters or results is fine.
func closureLocal(n int) int {
	x := 1
	f := func() int { return x }
	if n == 0 {
		return f()
	}
	return closureLocal(n - 1) // ERROR "tail recursion eliminated: call to closureLocal"
}

// Not transformed.

//go:notailrec
func optedOut(n int) int {
	if n == 0 {
		return 0
	}
	return optedOut(n - 1)
}

func notTail(n int) int {
	if n == 0 {
		return 0
	}
	return 1 + notTail(n-1)
}

func notTailVoid(n int) {
	if n == 0 {
		return
	}
	notTailVoid(n - 1)
	println()
}

func notTailInLoopBody(n int) {
	for i := 0; i < n; i++ {
		notTailInLoopBody(n - 1)
	}
}

func fallthroughCase(n int) {
	switch n {
	case 1:
		fallthroughCase(0)
		fallthrough
	case 2:
		println()
	}
}

func withDefer(n int) int {
	defer println()
	if n == 0 {
		return 0
	}
	return withDefer(n - 1)
}

func withRecover(n int) int {
	if recover() != nil || n == 0 {
		return 0
	}
	return withRecover(n - 1)
}

var sink *int

func addrParam(n int) int {
	sink = &n
	if n == 0 {
		return 0
	}
	return addrParam(n - 1)
}

func addrResult(n int) (r int) {
	sink = &r
	if n == 0 {
		return 0
	}
	return addrResult(n - 1)
}

func closureParam(n int) int {
	f := func() int { return n }
	if n == 0 {
		return f()
	}
	return closureParam(n - 1)
}

type A [4]int

func arrayParam(a A, n int) int {
	s := a[:] // takes the address of a
	if n == 0 {
		return s[0]
	}
	return arrayParam(a, n-1)
}

// Passing a reference into the current frame to the tail call.

func addrLocal(x *byte, n int) {
	var buf [16]byte
	if n == 0 {
		return
	}
	addrLocal(&buf[0], n-1)
}

func sliceLocal(s []byte, n int) {
	var buf [16]byte
	if n == 0 {
		return
	}
	sliceLocal(buf[:], n-1)
}

func closureArg(f func() int, n int) int {
	x := n
	if n == 0 {
		return f()
	}
	return closureArg(func() int { return x }, n-1)
}

func (t T) methodValueArg(f func(int) int, n int) int {
	if n == 0 {
		return f(0)
	}
	return t.methodValueArg(t.value, n-1)
}

// Passing a pointer received from the caller is fine.
func addrParamPassthrough(p *int, n int) int {
	if n == 0 {
		return *p
	}
	return addrParamPassthrough(p, n-1) // ERROR "tail recursion eliminated: call to addrParamPassthrough"
}

func otherFunc(n int) int {
	if n == 0 {
		return 0
	}
	return sum(n, 0)
}

var fv func(int) int

func viaFuncValue(n int) int {
	fv = viaFuncValue
	if n == 0 {
		return 0
	}
	return fv(n - 1)
}

type I interface{ m(int) int }

func (t T) m(n int) int {
	var i I = t
	if n == 0 {
		return 0
	}
	return i.m(n - 1)
}

func goStmt(n int) {
	if n == 0 {
		return
	}
	go goStmt(n - 1)
}

func mutualA(n int) int {
	if n == 0 {
		return 0
	}
	return mutualB(n - 1)
}

func mutualB(n int) int {
	return mutualA(n)
}

func closureSelf(n int) int {
	var f func(int) int
	f = func(n int) int {
		if n == 0 {
			return 0
		}
		return f(n - 1)
	}
	return f(n)
}
