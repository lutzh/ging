# ging: changes to Go

ging is a fork of the Go toolchain. This file lists every change it makes
compared to upstream Go, with the reasons for each change and how it was
implemented.

Base: Go 1.27.5 (`release-branch.go1.27`).

---

## 1. Self tail-recursion elimination

### What it does

When a function calls itself as the last thing it does (a *tail call*),
the compiler turns the call into a jump back to the start of the function
instead of making a real call. The recursion then runs in constant stack space:

```go
func sum(n, acc int) int {          func sum(n, acc int) int {
    if n == 0 {                     top:
        return acc                      if n == 0 { return acc }
    }                       ==>         n, acc = n-1, acc+n
    return sum(n-1, acc+n)              goto top
}                                   }
```

Without this change, `sum(100_000_000, 0)` crashes with
`goroutine stack exceeds 1000000000-byte limit`. With it, `sum` runs as a
loop and finishes in milliseconds.

Only **self** recursion is handled: a function calling itself directly.
Mutual recursion (`a` calls `b` calls `a`) and calls through function values
or interfaces are not transformed.

### Using it

The optimization is **on by default**.

| How                              | Effect                                                     |
|----------------------------------|------------------------------------------------------------|
| *(nothing)*                      | tail calls to the function itself are eliminated           |
| `-gcflags=-d=tailrec=0`          | turned off; standard Go behavior                           |
| `-gcflags=-d=tailrec=2`          | turned on, and each eliminated call is reported            |
| `//go:notailrec` on a function   | that function is left alone                                |
| `-gcflags=-N` (no optimizations) | turned off, like other optimizations                       |

Use `-gcflags=all=...` to apply a flag to all packages, including the
standard library.

### Which calls are tail calls

- `return f(args...)`, where `f` is the function itself. This works for
  functions with one or more results; the results must be passed through
  unchanged.
- In a function without results: a call `f(args...)` that is the last
  statement in tail position, or that is directly followed by `return`.
  Tail position follows `if`/`else`, blocks, and `switch`/`select` cases.

This covers plain functions, methods (value and pointer receivers), generic
functions and variadic calls (both `f(a, b)` and `f(xs...)`).

`return 1 + f(n-1)` is **not** a tail call: the addition happens after the
call returns.

### When a function is left alone

The transformation is only applied when it cannot change what the program
does, apart from stack traces. A function is not transformed if:

- **it uses `defer`.** Deferred calls must run when each activation
  returns.
- **it calls `recover`.** `recover` only works in a directly deferred
  activation.
- **a parameter or result has its address taken**, or is captured by a
  closure. With real recursion every activation has its own copy of the
  variable, while the loop reuses a single one.
- **it is marked `//go:uintptrkeepalive` or `//go:uintptrescapes`.** These
  directives give the call special rules for keeping arguments alive.
- **it is marked `//go:notailrec`.**
- **it is a closure or a compiler-generated wrapper.**

Even in an eligible function, a single call is skipped if its arguments pass
a reference into the current frame: the address of a local (`&x`, or slicing
a local array with `buf[:]`), a closure, or a method value. A real call can
keep such a local on the stack. The loop has to reuse the frame, so the local
would move to the heap and be allocated on every iteration. Inside the
runtime, where heap allocation is forbidden, that would be a compile error.

### Observable differences from standard Go

- Eliminated calls do not appear in stack traces, panic output,
  `runtime.Callers`/`runtime.Caller`, pprof profiles or execution traces.
  This is inherent to the optimization, and it's why upstream Go doesn't do
  it.
- Code that recurses *on purpose*, for example to grow the goroutine stack or
  to produce a deep stack trace, gets a loop instead. Mark such functions
  `//go:notailrec`.
- A self-recursive function without other calls can become a leaf function,
  which has no stack-check prologue. With asynchronous preemption disabled
  (`GODEBUG=asyncpreemptoff=1`) it then has no synchronous preemption point,
  the same as any ordinary loop.

### How it was implemented

**Where.** A new compiler pass in `src/cmd/compile/internal/tailrec`
rewrites the compiler's intermediate representation (IR). It is called from
`gc/main.go` after type checking and before inlining and escape analysis.
Both points of the order matter:

- **Before inlining.** Go's inliner inlines one level of a direct recursion
  into the function itself. That turns `return f(...)` into an inlined
  copy of `f` and hides the tail call. Running before inlining avoids
  this. Copies of `f` inlined into *other* functions are re-read from the
  export data, so they keep the original recursive form, which is still
  correct.
- **Before escape analysis.** Escape analysis already treats a label that is
  the target of a backward `goto` as a loop head
  (`escape/escape.go`, "looping" labels). As a result, a local declared in
  the body whose address escapes still gets fresh storage on every
  iteration, exactly as with recursion.

**What the rewrite does.** For each eligible function, the pass:

1. puts a label (`.tailrec0`) at the start of the body, and
2. replaces each tail call with a block that
   - runs the call's init statements,
   - assigns all arguments to the receiver and parameters in **one parallel
     assignment** (`OAS2`), so every argument is evaluated before any
     parameter changes, as for a real call (this is what makes
     `swap(b, a, n-1)` work),
   - **resets the results to zero**, because a new activation starts with
     zeroed named results, and
   - does `goto .tailrec0`.

Locals declared in the body need no special handling. In the IR, a
declaration without an initializer (`var x T`) is an explicit assignment
`x = zero`, so it runs again on every iteration.

**Matching calls.** By this stage type checking has already normalized
calls. Method calls are rewritten to `T.M(recv, args...)` (`FixMethodCall`),
and variadic arguments are packed into an explicit slice
(`FixVariadicCall`). A self call is therefore a direct call whose static
callee is the function itself, with one argument per receiver/parameter,
each of identical type. A multi-value `return f(...)` arrives in the IR as
`return (t0, t1 = f(...); t0), t1`; the pass recognizes that form too.

**The `//go:notailrec` directive.** The directive is a new pragma flag,
`ir.NoTailRec`. It uses the last free bit of `ir.PragmaFlag`, so the values
of the existing flags, which are written into export data, stay the same as
upstream. It is registered in `noder/lex.go` as a function directive. That
way it is accepted in the standard library, and putting it anywhere other
than on a function is reported as a "misplaced compiler directive".

**Flag.** `base.Debug.TailRec` (`-d=tailrec`) defaults to 1 in
`base/flag.go`.

### Changed files

Compiler:

- `src/cmd/compile/internal/tailrec/tailrec.go`: new, the pass itself
- `src/cmd/compile/internal/gc/main.go`: calls the pass before inlining
- `src/cmd/compile/internal/base/debug.go`: the `-d=tailrec` flag
- `src/cmd/compile/internal/base/flag.go`: defaults the flag to 1 (on)
- `src/cmd/compile/internal/ir/node.go`: the `NoTailRec` pragma flag
- `src/cmd/compile/internal/noder/lex.go`: registers `//go:notailrec`

Tests for the feature:

- `test/tailrec.go`: errorcheck test listing which calls are transformed
  and which must not be
- `test/tailrec_run.go`: checks run-time semantics (argument evaluation order,
  zeroed results and locals, distinct escaping locals, methods, generics,
  variadics) and recursion 10 million calls deep under a 1 MB stack limit
- `test/tailrec_off.go`: checks that `-d=tailrec=0` keeps one stack frame per
  call

Upstream tests annotated with `//go:notailrec`, because they recurse on
purpose:

| File | Functions | Why |
|------|-----------|-----|
| `src/runtime/pprof/pprof_test.go` | `allocDeep`, `blockChanDeep`, `blockMutexDeep`, `goroutineDeep`, `growstack` | expect a stack of exact depth; grow the stack |
| `src/runtime/testdata/testprog/traceback_ancestors.go` | `recurseThenCallGo` | counts recursion frames in a traceback |
| `src/internal/trace/testdata/testprog/stacks.go` | `syncPreemptPoint` | the self call is what makes it a preemption point |
| `src/runtime/proc_test.go` | `stackGrowthRecursive` | grows the stack |
| `src/runtime/stack_test.go` | `useStackAndCall`, `countp` | grows the stack |
| `src/runtime/gc_test.go` | `countpwg` | grows the stack |
| `src/runtime/defer_test.go` | `recurseFn`, `rec1` | grows the stack |
| `src/runtime/testdata/testprog/framepointer.go` | `grow` | forces a stack copy |
| `src/runtime/testdata/testprogcgo/issue63739.go` | `stackGrow` | stack growth during cgo calls |
| `src/hash/maphash/maphash_test.go` | `stackGrow` | grows the stack |
| `src/reflect/all_test.go` | `useStack` | grows the stack |

The first three tests failed with the optimization on. The others still
passed, but no longer tested what they were meant to: as loops, they never
grew the stack. They were found by listing every eliminated call in test
code, using `go test -run='^$' -gcflags=-d=tailrec=2 std` and the same for
the testdata programs, and reviewing each one.

### Verification

- With the optimization on (the default), `make.bash` builds the toolchain
  with itself, so the compiler, runtime and standard library are all
  compiled with tail calls eliminated. After that, all 27 phases of
  `run.bash` pass: `ALL TESTS PASSED`, with the same 467 packages as
  unmodified Go 1.27.5.
- With the optimization off, `run.bash` also passes in full.

### Known limitations

- **Pointer to a local via a variable.** If a pointer to a local reaches the
  tail call through a variable (`p := &buf; f(p)`), the call is still
  transformed. The result is correct, but `buf` moves to the heap. Inside
  the runtime that would be a compile error.
- **Inlining costs.** The inliner rates the transformed (loop) form of a
  function, while callers inline the original recursive form from export
  data. Inlining stays correct either way; only the cost estimate is
  slightly off.
- **Calls that become direct later.** An interface call that
  devirtualization turns into a self call later in the pipeline is not
  transformed.

### Development note

`VERSION` is a release string (`go1.27.5`). For release versions the `go`
command identifies the compiler by that string, not by a hash of the
binary, so it does **not** notice a rebuilt compiler and reuses stale
cached objects. After changing the compiler, run `go install cmd/compile` and
then either `go clean -cache` or build with `go build -a`.
