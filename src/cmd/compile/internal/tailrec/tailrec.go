// Copyright 2026 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package tailrec implements self tail-recursion elimination.
//
// A call from a function to itself in tail position, such as
//
//	func sum(n, acc int) int {
//		if n == 0 {
//			return acc
//		}
//		return sum(n-1, acc+n)
//	}
//
// is rewritten into a jump back to the start of the function:
//
//	func sum(n, acc int) int {
//	top:
//		if n == 0 {
//			return acc
//		}
//		n, acc = n-1, acc+n
//		goto top
//	}
//
// so the recursion runs in constant stack space.
//
// The pass operates on IR before inlining and escape analysis.
// Running before inlining matters because the inliner inlines one
// level of a direct recursion, which would hide the tail call; inline
// bodies of the function used elsewhere are re-read from export data
// and keep their original recursive form, which is still correct.
// Escape analysis recognizes the backward goto as a loop, so locals
// declared in the function body are still freshly allocated on every
// iteration when their address escapes.
//
// The transformation is only applied when it cannot be observed other
// than through stack traces and stack depth: the function must not use
// defer or recover, and no parameter or result may have its address
// taken or be captured by a closure (each recursive call would have
// its own copy, while the loop reuses one).
//
// The pass is enabled by default. -d=tailrec=0 disables it and restores
// the standard Go behavior; -d=tailrec=2 additionally reports each
// eliminated call. It is also disabled by -N.
//
// A single function opts out with the //go:notailrec directive, for
// example when it recurses on purpose to grow the stack or to produce
// deep stack traces.
package tailrec

import (
	"cmd/compile/internal/base"
	"cmd/compile/internal/ir"
	"cmd/compile/internal/typecheck"
	"cmd/compile/internal/types"
	"cmd/internal/src"
)

// Funcs applies tail-recursion elimination to fns.
func Funcs(fns []*ir.Func) {
	if base.Debug.TailRec == 0 || base.Flag.N != 0 {
		return
	}
	for _, fn := range fns {
		if ir.MatchAstDump(fn, "tailrec") {
			ir.AstDump(fn, "tailrec before, "+ir.FuncName(fn))
		}
		if Func(fn) && ir.MatchAstDump(fn, "tailrec") {
			ir.AstDump(fn, "tailrec after, "+ir.FuncName(fn))
		}
	}
	ir.CurFunc = nil
}

// Func applies tail-recursion elimination to fn and
// reports whether fn was changed.
func Func(fn *ir.Func) bool {
	if !eligible(fn) {
		return false
	}

	r := &rewriter{
		fn:     fn,
		params: fn.Type().RecvParams(),
		void:   fn.Type().NumResults() == 0,
	}

	ir.CurFunc = fn
	defer func() { ir.CurFunc = nil }()

	r.stmts(fn.Body, true)
	if r.label == nil {
		return false
	}

	// Place the jump target at the very start of the body.
	pos := fn.Pos()
	if len(fn.Body) > 0 {
		pos = fn.Body[0].Pos()
	}
	fn.Body.Prepend(ir.NewLabelStmt(pos, r.label))
	return true
}

// eligible reports whether fn may be transformed at all,
// independent of whether it contains any tail-recursive calls.
func eligible(fn *ir.Func) bool {
	if len(fn.Body) == 0 || fn.Wrapper() || fn.IsClosure() || fn.Nname == nil {
		return false
	}
	if fn.Pragma&ir.NoTailRec != 0 {
		// Opted out with //go:notailrec.
		return false
	}
	if fn.Pragma&(ir.UintptrKeepAlive|ir.UintptrEscapes) != 0 {
		// The argument liveness of these calls is special; leave them alone.
		return false
	}

	// Parameters and results are reused across iterations,
	// so none of them may have its identity observed.
	isParamOrResult := func(n ir.Node) bool {
		name, ok := n.(*ir.Name)
		if !ok {
			return false
		}
		name = name.Canonical()
		return name.Curfn == fn && (name.Class == ir.PPARAM || name.Class == ir.PPARAMOUT)
	}
	for _, f := range fn.Type().RecvParamsResults() {
		if name, ok := f.Nname.(*ir.Name); ok && name.Addrtaken() {
			return false
		}
	}

	bad := ir.Any(fn, func(n ir.Node) bool {
		switch n.Op() {
		case ir.ODEFER, ir.ORECOVER:
			// Deferred calls run when each activation returns, and
			// recover only works in a directly deferred activation.
			return true
		case ir.OADDR:
			// Belt and braces, in case Addrtaken was not set.
			return isParamOrResult(ir.OuterValue(n.(*ir.AddrExpr).X))
		case ir.OCLOSURE:
			for _, cv := range n.(*ir.ClosureExpr).Func.ClosureVars {
				if isParamOrResult(cv.Outer) {
					return true
				}
			}
		}
		return false
	})
	return !bad
}

type rewriter struct {
	fn     *ir.Func
	params []*types.Field // receiver followed by parameters
	void   bool           // fn has no results
	label  *types.Sym     // jump target, allocated on first rewrite
}

// stmts rewrites tail-recursive calls in the statement list.
// tail reports whether falling off the end of the list
// returns from the function.
func (r *rewriter) stmts(list ir.Nodes, tail bool) {
	for i, n := range list {
		last := i == len(list)-1
		// In a function without results, "f(...); return" and a call
		// as the final statement in tail position are tail calls too.
		nextIsReturn := !last && list[i+1].Op() == ir.ORETURN
		if repl := r.stmt(n, tail && last, nextIsReturn); repl != nil {
			list[i] = repl
		}
	}
}

// stmt rewrites tail-recursive calls in statement n, which is in tail
// position if tail is set, or is followed by a return statement if
// beforeReturn is set. It returns a replacement for n, or nil.
func (r *rewriter) stmt(n ir.Node, tail, beforeReturn bool) ir.Node {
	switch n.Op() {
	case ir.ORETURN:
		return r.returnStmt(n.(*ir.ReturnStmt))

	case ir.OCALLFUNC:
		if r.void && (tail || beforeReturn) {
			call := n.(*ir.CallExpr)
			if r.isSelfCall(call) {
				return r.jump(call.Pos(), ir.TakeInit(call), call)
			}
		}

	case ir.OBLOCK:
		r.stmts(n.(*ir.BlockStmt).List, tail)

	case ir.OIF:
		n := n.(*ir.IfStmt)
		r.stmts(n.Body, tail)
		r.stmts(n.Else, tail)

	case ir.OFOR:
		r.stmts(n.(*ir.ForStmt).Body, false)

	case ir.ORANGE:
		r.stmts(n.(*ir.RangeStmt).Body, false)

	case ir.OSWITCH:
		// Falling off the end of a case leaves the switch. A case
		// ending in fallthrough ends in OFALL, which is never a call.
		for _, cas := range n.(*ir.SwitchStmt).Cases {
			r.stmts(cas.Body, tail)
		}

	case ir.OSELECT:
		for _, cas := range n.(*ir.SelectStmt).Cases {
			r.stmts(cas.Body, tail)
		}
	}
	return nil
}

// returnStmt rewrites "return f(...)" if f is the current function.
func (r *rewriter) returnStmt(ret *ir.ReturnStmt) ir.Node {
	if r.void {
		return nil
	}
	results := ret.Results

	// Single result: return f(...)
	if len(results) == 1 {
		if call, ok := results[0].(*ir.CallExpr); ok && r.isSelfCall(call) {
			init := ir.TakeInit(ret)
			init.Append(ir.TakeInit(call)...)
			return r.jump(ret.Pos(), init, call)
		}
		return nil
	}

	// Multiple results: the reader lowers "return f(...)" into
	//
	//	return (tmp0, tmp1 = f(...); tmp0), tmp1
	//
	// where the assignment is the init of an OCONVNOP around tmp0.
	if len(results) < 2 {
		return nil
	}
	wrap, ok := results[0].(*ir.ConvExpr)
	if !ok || wrap.Op() != ir.OCONVNOP || len(wrap.Init()) != 1 {
		return nil
	}
	as, ok := wrap.Init()[0].(*ir.AssignListStmt)
	if !ok || as.Op() != ir.OAS2FUNC || len(as.Lhs) != len(results) || len(as.Rhs) != 1 {
		return nil
	}
	call, ok := as.Rhs[0].(*ir.CallExpr)
	if !ok || !r.isSelfCall(call) {
		return nil
	}
	// Each result must be the temporary itself, without conversion.
	if wrap.X != as.Lhs[0] {
		return nil
	}
	for i := 1; i < len(results); i++ {
		if results[i] != as.Lhs[i] {
			return nil
		}
	}
	init := ir.TakeInit(ret)
	init.Append(ir.TakeInit(as)...) // declarations of the now unused temporaries
	init.Append(ir.TakeInit(call)...)
	return r.jump(ret.Pos(), init, call)
}

// isSelfCall reports whether call is a direct call to the current
// function whose arguments can be assigned to its parameters as is.
func (r *rewriter) isSelfCall(call *ir.CallExpr) bool {
	if call.Op() != ir.OCALLFUNC || ir.StaticCalleeName(call.Fun) != r.fn.Nname {
		return false
	}
	// Typecheck has already turned method calls into method
	// expression calls with the receiver as first argument
	// (FixMethodCall) and packed variadic arguments into a slice
	// (FixVariadicCall), so arguments and parameters correspond
	// one to one.
	if len(call.Args) != len(r.params) {
		return false
	}
	for i, arg := range call.Args {
		if !types.Identical(arg.Type(), r.params[i].Type) {
			return false
		}
		if r.refersToFrame(arg) {
			return false
		}
	}
	return true
}

// refersToFrame reports whether the call argument arg passes a
// reference into the current activation's frame: the address of a
// local (including slicing a local array), or a closure or method
// value that may capture locals. A real call can leave such a local on
// the stack, but the loop has to reuse the frame, so escape analysis
// would move the local to the heap and allocate it on every iteration.
// (In the runtime, where heap allocation is not allowed, that is a
// compile error.) Such calls are left alone.
func (r *rewriter) refersToFrame(arg ir.Node) bool {
	return ir.Any(arg, func(n ir.Node) bool {
		switch n.Op() {
		case ir.OADDR:
			name, ok := ir.OuterValue(n.(*ir.AddrExpr).X).(*ir.Name)
			return ok && name.Class == ir.PAUTO && name.Curfn == r.fn
		case ir.OCLOSURE, ir.OMETHVALUE:
			return true
		}
		return false
	})
}

// jump returns a statement that replaces the tail call: it runs init,
// assigns the call's arguments to the parameters, resets the results
// to their zero values (as on function entry) and jumps to the start
// of the function.
func (r *rewriter) jump(pos src.XPos, init ir.Nodes, call *ir.CallExpr) ir.Node {
	if r.label == nil {
		r.label = typecheck.AutoLabel(".tailrec")
	}
	if base.Debug.TailRec > 1 {
		base.WarnfAt(pos, "tail recursion eliminated: call to %v", r.fn.Nname)
	}

	stmts := init

	// Parallel assignment: all arguments are evaluated before any
	// parameter changes, exactly as for the call.
	lhs := make([]ir.Node, len(r.params))
	for i, f := range r.params {
		if name, ok := f.Nname.(*ir.Name); ok && !ir.IsBlank(name) {
			lhs[i] = name
		} else {
			lhs[i] = ir.BlankNode
		}
	}
	switch len(lhs) {
	case 0:
	case 1:
		stmts.Append(typecheck.Stmt(ir.NewAssignStmt(pos, lhs[0], call.Args[0])))
	default:
		stmts.Append(typecheck.Stmt(ir.NewAssignListStmt(pos, ir.OAS2, lhs, call.Args)))
	}

	// A fresh activation starts with zeroed (named) results.
	for _, f := range r.fn.Type().Results() {
		if name, ok := f.Nname.(*ir.Name); ok && !ir.IsBlank(name) {
			stmts.Append(typecheck.Stmt(ir.NewAssignStmt(pos, name, nil)))
		}
	}

	stmts.Append(ir.NewBranchStmt(pos, ir.OGOTO, r.label))
	return ir.NewBlockStmt(pos, stmts)
}
