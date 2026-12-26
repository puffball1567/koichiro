package engine

import (
	"strconv"
	"strings"

	"github.com/puffball1567/koichiro/internal/ir"
)

func joinPlaces(places [][]string) string {
	joined := make([]string, len(places))
	for i, p := range places {
		joined[i] = strings.Join(p, rcTokSep)
	}
	return strings.Join(joined, rcPathSep)
}

// operands lays out the operations of one check, or of several, that only it reads. It returns
// nil for an operation that is not among them.
func operands(line int, op ir.Operation) *stmt {
	switch x := op.(type) {
	case ir.Obligation:
		return &stmt{line: line, ik: ikObligation, a: x.Var.Name, aKey: string(x.Var.ID), b: [...]string{"", "moves", "adopts"}[x.Contract]}
	case ir.Borrow:
		return &stmt{line: line, ik: ikBorrow, a: x.Var.Name, aKey: string(x.Var.ID), b: x.From}
	case ir.Incoming:
		return &stmt{line: line, ik: ikIncomingPtr, a: x.Var.Name, aKey: string(x.Var.ID)}
	case ir.Realloc:
		return &stmt{line: line, ik: ikRealloc, a: x.Var.Name, aKey: string(x.Var.ID), b: x.Src.Name, bKey: string(x.Src.ID)}
	case ir.FieldAlloc:
		s := &stmt{line: line, ik: ikFieldAlloc, a: x.Field.Name, aKey: string(x.Field.ID), b: x.Resource, cKey: string(x.Owner)}
		if x.OwnerIsLocal {
			s.off |= 1
		}
		return s
	case ir.FieldStore:
		s := &stmt{line: line, ik: ikFieldStore, a: x.Src.Name, aKey: string(x.Src.ID), b: x.Field.Name, bKey: string(x.Field.ID), cKey: string(x.Owner)}
		if x.OwnerIsLocal {
			s.off |= 1
		}
		return s
	case ir.OwnerLeaves:
		return &stmt{line: line, ik: ikFieldBaseEscape, a: x.Var.Name, aKey: string(x.Var.ID)}
	case ir.OwnedReturn:
		return &stmt{line: line, ik: ikOwnedReturn, a: x.Var.Name, aKey: string(x.Var.ID), off: int(x.What), b: x.Why, cKey: x.Through}
	case ir.Construct:
		return &stmt{line: line, ik: ikRaiiAlloc, a: x.Var.Name, aKey: string(x.Var.ID), b: x.Class}
	case ir.MoveInto:
		return &stmt{line: line, ik: ikRaiiMove, a: x.Src.Name, aKey: string(x.Src.ID), b: x.Dst.Name, bKey: string(x.Dst.ID)}
	case ir.ArenaAlloc:
		return &stmt{line: line, ik: ikArenaAlloc, a: x.Var.Name, aKey: string(x.Var.ID), b: x.Arena.Name, bKey: string(x.Arena.ID)}
	case ir.MaybeFreedResult:
		return &stmt{line: line, ik: ikMaybeFreedResult, a: x.Var.Name, aKey: string(x.Var.ID), b: x.Callee}
	case ir.NextElement:
		return &stmt{line: line, ik: ikLinkRead, a: x.Dst.Name, aKey: string(x.Dst.ID), b: x.Src.Name, bKey: string(x.Src.ID), cKey: x.Link}
	case ir.Drained:
		return &stmt{line: line, ik: ikListDrain, a: x.Var.Name, aKey: string(x.Var.ID)}
	case ir.ElementAgain:
		return &stmt{line: line, ik: ikReArm, a: x.Var.Name, aKey: string(x.Var.ID)}
	case ir.DeleteThroughBase:
		s := &stmt{line: line, ik: ikNonVirtualDelete, a: x.Var.Name, aKey: string(x.Var.ID), b: x.Class}
		if x.Derived {
			s.off |= 1
		}
		return s
	case ir.Throw:
		return &stmt{line: line, ik: ikThrow, a: x.What, b: x.Type}
	case ir.NoReturn:
		return &stmt{line: line, ik: ikNoReturn, off: int(x.What), a: x.Label, b: x.Why}
	case ir.DistinctArguments:
		s := &stmt{line: line, ik: ikUniqueCheck, a: x.First.Name, aKey: string(x.First.ID), b: x.Second.Name, bKey: string(x.Second.ID), cKey: strings.Join(x.Declaration, "|"), off: int(x.Relation)}
		if x.FirstIsParameter {
			s.off2 |= 1
		}
		if x.SecondIsParameter {
			s.off2 |= 2
		}
		if x.FirstIsLocal {
			s.off2 |= 4
		}
		return s
	case ir.ParameterKept:
		s := &stmt{line: line, ik: ikUniqueEscape, a: x.Var.Name, aKey: string(x.Var.ID), b: x.Parameter, off: int(x.How), cKey: x.Callee, bKey: x.CalleeParameter}
		if x.Borrowed {
			s.off2 |= 1
		}
		return s
	case ir.MayJump:
		s := &stmt{line: line, ik: ikMayLongjmp, a: x.Callee, cKey: strings.Join(x.Targets, "\t")}
		if x.Always {
			s.off |= 1
		}
		if x.Declared {
			s.off |= 2
		}
		if x.LandsHere {
			s.off |= 4
		}
		if x.TargetUnknown {
			s.off |= 8
		}
		if x.OtherTarget {
			s.off |= 16
		}
		if x.MayLeave {
			s.off |= 32
		}
		var b strings.Builder
		for _, o := range x.Skipped {
			b.WriteString(o.Name + "\t" + o.Type + "\t" + strconv.Itoa(int(o.Line)) + "\n")
		}
		s.b = b.String()
		at := make([]string, len(x.Landings))
		for i, l := range x.Landings {
			at[i] = strconv.Itoa(int(l.ID)) + ":" + strconv.Itoa(int(l.Line))
		}
		s.bKey = strings.Join(at, ",")
		return s
	case ir.UnsupportedLanding:
		return &stmt{line: line, ik: ikSetjmp, a: x.Callee}
	case ir.UnsupportedJump:
		return &stmt{line: line, ik: ikLongjmpUnmodeled, a: x.Callee}
	case ir.LandingRead:
		return &stmt{line: line, ik: ikJmpLocalRead, a: x.Var.Name, aKey: string(x.Var.ID)}
	case ir.LandingWrite:
		s := &stmt{line: line, ik: ikJmpLocalWrite, a: x.Var.Name, aKey: string(x.Var.ID)}
		if x.Certain {
			s.off |= 1
		}
		if x.Changed {
			s.off |= 2
		}
		return s
	case ir.Count:
		return &stmt{line: line, ik: ikCount, off: int(x.Event), a: x.Var.Name, aKey: string(x.Var.ID), b: x.Other.Name, bKey: string(x.Other.ID), off2: int(x.Value), cKey: joinPlaces(x.Places)}
	case ir.Index:
		return &stmt{line: line, ik: ikIndex, a: x.Value.Name, aKey: string(x.Value.ID), b: x.Count.Name, bKey: string(x.Count.ID), off: int(x.Size), off2: int(x.Offset), off3: int(x.CountOffset), cKey: x.Sign}
	case ir.Bounded:
		return &stmt{line: line, ik: ikValidate, a: x.Value.Name, aKey: string(x.Value.ID), b: x.Below.Name, bKey: string(x.Below.ID), off: int(x.Offset)}
	case ir.Unbounded:
		return &stmt{line: line, ik: ikTaint, a: x.Value.Name, aKey: string(x.Value.ID)}
	case ir.StepValue:
		return &stmt{line: line, ik: ikScalarStep, a: x.Value.Name, aKey: string(x.Value.ID), off: int(x.By), cKey: x.Sign}
	case ir.AtLeast:
		return &stmt{line: line, ik: ikLowBound, a: x.Value.Name, aKey: string(x.Value.ID), off: int(x.Limit)}
	case ir.CopyValue:
		return &stmt{line: line, ik: ikValueCopy, a: x.Dst.Name, aKey: string(x.Dst.ID), b: x.Src.Name, bKey: string(x.Src.ID)}
	case ir.RelationArgument:
		s := &stmt{line: line, ik: ikArgRelCheck, a: x.First.Name, aKey: string(x.First.ID), b: x.Second.Name, bKey: string(x.Second.ID), cKey: strings.Join(x.Declaration, "|"), off: int(x.FirstOffset), off2: int(x.SecondOffset)}
		if x.Inclusive {
			s.off3 |= 1
		}
		if x.SecondUnsigned {
			s.off3 |= 2
		}
		return s
	case ir.LimitArgument:
		return &stmt{line: line, ik: ikArgLowCheck, a: x.Value.Name, aKey: string(x.Value.ID), b: x.Callee, bKey: x.Parameter, off: int(x.Limit), off2: int(x.Offset), cKey: x.Kind}
	case ir.Maintains:
		s := &stmt{line: line, ik: ikMaintainsCheck, a: x.Field.Name, aKey: string(x.Field.ID), b: x.Limit.Name, bKey: string(x.Limit.ID), off: int(x.By)}
		if x.Inclusive {
			s.off2 |= 1
		}
		return s
	case ir.ProtectedWrite:
		return &stmt{line: line, ik: ikInvariantWrite, a: x.Field.Name, aKey: string(x.Field.ID)}
	case ir.Establishes:
		s := &stmt{line: line, ik: ikEstablishCheck, a: x.Field.Name, aKey: string(x.Field.ID), b: x.Limit.Name, bKey: string(x.Limit.ID), off: int(x.Offset), cKey: string(x.Value)}
		if x.Inclusive {
			s.off2 |= 1
		}
		if x.LimitUnsigned {
			s.off2 |= 2
		}
		return s
	case ir.MaintainsLow:
		s := &stmt{line: line, ik: ikLowInvariantCheck, a: x.Field.Name, aKey: string(x.Field.ID), off: int(x.Offset), cKey: string(x.Value)}
		if x.Assigns {
			s.off2 |= 1
		}
		if x.Unsigned {
			s.off2 |= 2
		}
		return s
	case ir.Assigned:
		return &stmt{line: line, ik: ikInitWrite, a: x.Var.Name, aKey: string(x.Var.ID)}
	case ir.Read:
		return &stmt{line: line, ik: ikInitRead, a: x.Var.Name, aKey: string(x.Var.ID)}
	case ir.Variant:
		return &stmt{line: line, ik: ikVariantAccess, a: x.Member.Name, aKey: string(x.Member.ID), b: x.Tag.Name, bKey: string(x.Tag.ID), off: int(x.Value)}
	case ir.Refer:
		s := &stmt{line: line, ik: ikRefDerive, a: x.Var.Name, aKey: string(x.Var.ID), cKey: strings.Join(x.Like, "\x1e")}
		into := make([]string, len(x.Into))
		for i, r := range x.Into {
			into[i] = strings.Join([]string{r.Root, r.Steps, r.Name, r.Storage}, rcTokSep)
			if r.Callee != "" {
				into[i] += rcTokSep + r.Callee
			}
		}
		s.bKey = strings.Join(into, rcPathSep)
		if x.Element {
			s.off |= 1
		}
		return s
	case ir.Distinct:
		return &stmt{line: line, ik: ikRefDistinct, a: strings.Join(x.Names, ";")}
	case ir.ReferReturned:
		s := &stmt{line: line, ik: ikRefReturn, a: x.Var.Name, aKey: string(x.Var.ID), b: x.Into.Name, bKey: string(x.Into.ID), cKey: x.Through}
		if x.DeclaresOther {
			s.off |= 1
		}
		return s
	case ir.ReferUsed:
		s := &stmt{line: line, ik: ikRefUse, a: x.Var.Name, aKey: string(x.Var.ID)}
		if x.ByLoop {
			s.off |= 1
		}
		return s
	case ir.Invalidate:
		s := &stmt{line: line, ik: ikRefInvalidate, a: x.What, b: x.Callee, bKey: x.Steps, cKey: x.Storage, off: int(x.How), aKey: string(x.Root)}
		if x.NamesGlobals {
			s.off2 |= 1
		}
		return s
	case ir.NotPreserved:
		return &stmt{line: line, ik: ikRefNotPreserved, a: x.What, b: x.Parameter, cKey: x.Callee, off: int(x.How), off2: int(x.Form)}
	case ir.Lock:
		return &stmt{line: line, ik: ikLockAcquire, a: x.Lock.Name, aKey: string(x.Lock.ID), b: x.Class.Name, bKey: string(x.Class.ID)}
	case ir.Unlock:
		return &stmt{line: line, ik: ikLockRelease, a: x.Lock.Name, aKey: string(x.Lock.ID), b: x.Class.Name, bKey: string(x.Class.ID)}
	case ir.LockNotFollowed:
		return &stmt{line: line, ik: ikLockUnknown, a: x.What, b: x.Callee}
	case ir.PathsMayChange:
		return &stmt{line: line, ik: ikLockCall, a: x.Callee}
	case ir.LockPathAssigned:
		return &stmt{line: line, ik: ikLockRebind, a: x.Var.Name, aKey: string(x.Var.ID), bKey: string(x.Src)}
	case ir.GuardedAccess:
		return &stmt{line: line, ik: ikGuardedAccess, a: x.Field.Name, aKey: string(x.Field.ID), b: x.Lock.Name, bKey: string(x.Lock.ID), cKey: string(x.Through)}
	case ir.GuardedAddress:
		return &stmt{line: line, ik: ikGuardedEscape, a: x.Field.Name, aKey: string(x.Field.ID), cKey: string(x.Through)}
	case ir.LockedCall:
		return &stmt{line: line, ik: ikRequiredLockCall, a: x.Callee, b: x.Lock.Name, bKey: string(x.Lock.ID)}
	case ir.IndirectCall:
		return &stmt{line: line, ik: ikIndirectCall, a: x.Pointer.Name, aKey: string(x.Pointer.ID), b: strings.Join(x.Acquires, ";")}
	case ir.UndeclaredTarget:
		return &stmt{line: line, ik: ikFnAssign, a: x.Pointer, b: x.Function, off: int(x.What)}
	case ir.UndeclaredShared:
		s := &stmt{line: line, ik: ikSharedUndeclared, a: x.What.Name, aKey: string(x.What.ID), b: x.Lock, bKey: string(x.Type), cKey: string(x.Through)}
		if x.IsVariable {
			s.off |= 1
		}
		return s
	case ir.SetOnceAccess:
		s := &stmt{line: line, ik: ikSetOnceAccess, a: x.Field.Name, aKey: string(x.Field.ID), cKey: string(x.Through)}
		if x.Writes {
			s.off |= 1
		}
		return s
	case ir.ConfinedUse:
		return &stmt{line: line, ik: ikConfinedUse, a: x.What.Name, aKey: string(x.What.ID), b: x.Type.Name, bKey: string(x.Type.ID), cKey: string(x.Through)}
	case ir.ConfinedShared:
		return &stmt{line: line, ik: ikConfinedShared, a: x.What.Name, aKey: string(x.What.ID), b: x.Type, cKey: string(x.Through)}
	case ir.UnsharedCall:
		return &stmt{line: line, ik: ikUnsharedCall, a: x.Callee, b: x.Argument, cKey: string(x.Var)}
	case ir.Unshared:
		return &stmt{line: line, ik: ikUnsharedStart, a: x.Var.Name, aKey: string(x.Var.ID)}
	case ir.MayBeShared:
		s := &stmt{line: line, ik: ikUnsharedEnd, a: x.Var.Name, aKey: string(x.Var.ID), bKey: string(x.Handle)}
		if x.Certain {
			s.off |= 1
		}
		if x.Copied {
			s.off |= 2
		}
		return s
	case ir.ThreadStart:
		s := &stmt{line: line, ik: ikThreadStart, a: x.Object.Name, aKey: string(x.Object.ID), bKey: string(x.Handle), cKey: string(x.EachOf)}
		if x.InFrame {
			s.off |= 1
		}
		if x.OneAtATime {
			s.off2 |= 1
		}
		if x.First {
			s.off3 |= 1
		}
		return s
	case ir.ThreadJoin:
		return &stmt{line: line, ik: ikThreadJoin, bKey: string(x.Handle)}
	case ir.LentUse:
		return &stmt{line: line, ik: ikLentUse, a: x.Var.Name, aKey: string(x.Var.ID), bKey: string(x.EachOf)}
	case ir.NextRound:
		return &stmt{line: line, ik: ikLentRound, bKey: string(x.Loop)}
	case ir.PointerLoad:
		s := &stmt{line: line, ik: ikPtrLoad, a: x.Pointer.Name, aKey: string(x.Pointer.ID), b: x.From.Name, bKey: string(x.From.ID), off: int(x.Origin), cKey: string(x.Field)}
		if x.Adds {
			s.off2 |= 1
		}
		return s
	case ir.PointerUse:
		return &stmt{line: line, ik: ikPtrUse, a: x.Pointer.Name, aKey: string(x.Pointer.ID), off: int(x.How)}
	case ir.FieldTaken:
		return &stmt{line: line, ik: ikPtrTaken, cKey: string(x.Field)}
	}
	return nil
}
