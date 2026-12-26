package cfront

import (
	"strconv"

	"github.com/puffball1567/koichiro/internal/ir"
)

// emitOperation brings an instruction that only one kind of check reads, or only some, into the form of
// a description. emitFits refuses one with an operand its operation has no member for.
func emitOperation(s *stmt) ir.Operation {
	switch s.ik {
	case ikObligation:
		emitFits(s, 7, 0, 0, 0)
		return ir.Obligation{Var: emitVar(s.a, s.aKey), Contract: emitTakenOver(s)}
	case ikBorrow:
		emitFits(s, 7, 0, 0, 0)
		return ir.Borrow{Var: emitVar(s.a, s.aKey), From: s.b}
	case ikIncomingPtr:
		emitFits(s, 3, 0, 0, 0)
		return ir.Incoming{Var: emitVar(s.a, s.aKey)}
	case ikRealloc:
		emitFits(s, 15, 0, 0, 0)
		return ir.Realloc{Var: emitVar(s.a, s.aKey), Src: emitVar(s.b, s.bKey)}
	case ikFieldAlloc:
		emitFits(s, 23, 1, 0, 0)
		return ir.FieldAlloc{Field: emitVar(s.a, s.aKey), Resource: s.b, OwnerIsLocal: s.off&1 != 0, Owner: ir.ID(s.cKey)}
	case ikFieldStore:
		emitFits(s, 31, 1, 0, 0)
		return ir.FieldStore{Src: emitVar(s.a, s.aKey), Field: emitVar(s.b, s.bKey), OwnerIsLocal: s.off&1 != 0, Owner: ir.ID(s.cKey)}
	case ikFieldBaseEscape:
		emitFits(s, 3, 0, 0, 0)
		return ir.OwnerLeaves{Var: emitVar(s.a, s.aKey)}
	case ikOwnedReturn:
		emitFits(s, 23, -1, 0, 0)
		return ir.OwnedReturn{Var: emitVar(s.a, s.aKey), What: ir.ReturnedValue(emitWord(s, s.off, 4)), Why: s.b, Through: s.cKey}
	case ikRaiiAlloc:
		emitFits(s, 7, 0, 0, 0)
		return ir.Construct{Var: emitVar(s.a, s.aKey), Class: s.b}
	case ikRaiiMove:
		emitFits(s, 15, 0, 0, 0)
		return ir.MoveInto{Src: emitVar(s.a, s.aKey), Dst: emitVar(s.b, s.bKey)}
	case ikArenaAlloc:
		emitFits(s, 15, 0, 0, 0)
		return ir.ArenaAlloc{Var: emitVar(s.a, s.aKey), Arena: emitVar(s.b, s.bKey)}
	case ikMaybeFreedResult:
		emitFits(s, 7, 0, 0, 0)
		return ir.MaybeFreedResult{Var: emitVar(s.a, s.aKey), Callee: s.b}
	case ikLinkRead:
		emitFits(s, 31, 0, 0, 0)
		return ir.NextElement{Dst: emitVar(s.a, s.aKey), Src: emitVar(s.b, s.bKey), Link: s.cKey}
	case ikListDrain:
		emitFits(s, 3, 0, 0, 0)
		return ir.Drained{Var: emitVar(s.a, s.aKey)}
	case ikReArm:
		emitFits(s, 3, 0, 0, 0)
		return ir.ElementAgain{Var: emitVar(s.a, s.aKey)}
	case ikNonVirtualDelete:
		emitFits(s, 7, 1, 0, 0)
		return ir.DeleteThroughBase{Var: emitVar(s.a, s.aKey), Class: s.b, Derived: s.off&1 != 0}
	case ikThrow:
		emitFits(s, 5, 0, 0, 0)
		return ir.Throw{What: s.a, Type: s.b}
	case ikNoReturn:
		emitFits(s, 5, -1, 0, 0)
		return ir.NoReturn{What: ir.NoReturnKind(emitWord(s, s.off, 2)), Label: s.a, Why: s.b}
	case ikUniqueCheck:
		emitFits(s, 31, -1, 7, 0)
		return ir.DistinctArguments{First: emitVar(s.a, s.aKey), Second: emitVar(s.b, s.bKey), Declaration: emitList(s.cKey, "|"), Relation: ir.ArgumentRelation(emitWord(s, s.off, 4)), FirstIsParameter: s.off2&1 != 0, SecondIsParameter: s.off2&2 != 0, FirstIsLocal: s.off2&4 != 0}
	case ikUniqueEscape:
		emitFits(s, 31, -1, 1, 0)
		return ir.ParameterKept{Var: emitVar(s.a, s.aKey), Parameter: s.b, How: ir.KeptHow(emitWord(s, s.off, 3)), Borrowed: s.off2&1 != 0, Callee: s.cKey, CalleeParameter: s.bKey}
	case ikMayLongjmp:
		emitFits(s, 29, 63, 0, 0)
		return ir.MayJump{Callee: s.a, Always: s.off&1 != 0, Declared: s.off&2 != 0, LandsHere: s.off&4 != 0, TargetUnknown: s.off&8 != 0, OtherTarget: s.off&16 != 0, MayLeave: s.off&32 != 0, Skipped: emitSkipped(s, s.b), Landings: emitLandings(s, s.bKey), Targets: emitList(s.cKey, "\t")}
	case ikSetjmp:
		emitFits(s, 1, 0, 0, 0)
		return ir.UnsupportedLanding{Callee: s.a}
	case ikLongjmpUnmodeled:
		emitFits(s, 1, 0, 0, 0)
		return ir.UnsupportedJump{Callee: s.a}
	case ikJmpLocalRead:
		emitFits(s, 3, 0, 0, 0)
		return ir.LandingRead{Var: emitVar(s.a, s.aKey)}
	case ikJmpLocalWrite:
		emitFits(s, 3, 3, 0, 0)
		return ir.LandingWrite{Var: emitVar(s.a, s.aKey), Certain: s.off&1 != 0, Changed: s.off&2 != 0}
	case ikCount:
		emitFits(s, 31, -1, -1, 0)
		return ir.Count{Event: ir.CountEvent(emitWord(s, s.off, 16)), Var: emitVar(s.a, s.aKey), Other: emitVar(s.b, s.bKey), Value: int64(s.off2), Places: emitPlaces(s.cKey)}
	case ikIndex:
		emitFits(s, 31, -1, -1, -1)
		return ir.Index{Value: emitVar(s.a, s.aKey), Count: emitVar(s.b, s.bKey), Size: int64(s.off), Offset: int64(s.off2), CountOffset: int64(s.off3), Sign: s.cKey}
	case ikValidate:
		emitFits(s, 15, -1, 0, 0)
		return ir.Bounded{Value: emitVar(s.a, s.aKey), Below: emitVar(s.b, s.bKey), Offset: int64(s.off)}
	case ikTaint:
		emitFits(s, 3, 0, 0, 0)
		return ir.Unbounded{Value: emitVar(s.a, s.aKey)}
	case ikScalarStep:
		emitFits(s, 19, -1, 0, 0)
		return ir.StepValue{Value: emitVar(s.a, s.aKey), By: int64(s.off), Sign: s.cKey}
	case ikLowBound:
		emitFits(s, 3, -1, 0, 0)
		return ir.AtLeast{Value: emitVar(s.a, s.aKey), Limit: int64(s.off)}
	case ikValueCopy:
		emitFits(s, 15, 0, 0, 0)
		return ir.CopyValue{Dst: emitVar(s.a, s.aKey), Src: emitVar(s.b, s.bKey)}
	case ikArgRelCheck:
		emitFits(s, 31, -1, -1, 3)
		return ir.RelationArgument{First: emitVar(s.a, s.aKey), Second: emitVar(s.b, s.bKey), Declaration: emitList(s.cKey, "|"), FirstOffset: int64(s.off), SecondOffset: int64(s.off2), Inclusive: s.off3&1 != 0, SecondUnsigned: s.off3&2 != 0}
	case ikArgLowCheck:
		emitFits(s, 31, -1, -1, 0)
		return ir.LimitArgument{Value: emitVar(s.a, s.aKey), Callee: s.b, Parameter: s.bKey, Limit: int64(s.off), Offset: int64(s.off2), Kind: s.cKey}
	case ikMaintainsCheck:
		emitFits(s, 15, -1, 1, 0)
		return ir.Maintains{Field: emitVar(s.a, s.aKey), Limit: emitVar(s.b, s.bKey), By: int64(s.off), Inclusive: s.off2&1 != 0}
	case ikInvariantWrite:
		emitFits(s, 3, 0, 0, 0)
		return ir.ProtectedWrite{Field: emitVar(s.a, s.aKey)}
	case ikEstablishCheck:
		emitFits(s, 31, -1, 3, 0)
		return ir.Establishes{Field: emitVar(s.a, s.aKey), Limit: emitVar(s.b, s.bKey), Offset: int64(s.off), Inclusive: s.off2&1 != 0, LimitUnsigned: s.off2&2 != 0, Value: ir.ID(s.cKey)}
	case ikLowInvariantCheck:
		emitFits(s, 19, -1, 3, 0)
		return ir.MaintainsLow{Field: emitVar(s.a, s.aKey), Offset: int64(s.off), Assigns: s.off2&1 != 0, Unsigned: s.off2&2 != 0, Value: ir.ID(s.cKey)}
	case ikInitWrite:
		emitFits(s, 3, 0, 0, 0)
		return ir.Assigned{Var: emitVar(s.a, s.aKey)}
	case ikInitRead:
		emitFits(s, 3, 0, 0, 0)
		return ir.Read{Var: emitVar(s.a, s.aKey)}
	case ikVariantAccess:
		emitFits(s, 15, -1, 0, 0)
		return ir.Variant{Member: emitVar(s.a, s.aKey), Tag: emitVar(s.b, s.bKey), Value: int64(s.off)}
	case ikRefDerive:
		emitFits(s, 27, 1, 0, 0)
		return ir.Refer{Var: emitVar(s.a, s.aKey), Into: emitInto(s, s.bKey), Like: emitList(s.cKey, "\x1e"), Element: s.off&1 != 0}
	case ikRefDistinct:
		emitFits(s, 1, 0, 0, 0)
		return ir.Distinct{Names: emitList(s.a, ";")}
	case ikRefReturn:
		emitFits(s, 31, 1, 0, 0)
		return ir.ReferReturned{Var: emitVar(s.a, s.aKey), Into: emitVar(s.b, s.bKey), DeclaresOther: s.off&1 != 0, Through: s.cKey}
	case ikRefUse:
		emitFits(s, 3, 1, 0, 0)
		return ir.ReferUsed{Var: emitVar(s.a, s.aKey), ByLoop: s.off&1 != 0}
	case ikRefInvalidate:
		emitFits(s, 31, -1, 1, 0)
		return ir.Invalidate{What: s.a, Callee: s.b, Steps: s.bKey, Storage: s.cKey, How: ir.InvalidateHow(emitWord(s, s.off, 4)), NamesGlobals: s.off2&1 != 0, Root: ir.ID(s.aKey)}
	case ikRefNotPreserved:
		emitFits(s, 21, -1, -1, 0)
		return ir.NotPreserved{What: s.a, Parameter: s.b, Callee: s.cKey, How: ir.InvalidateHow(emitWord(s, s.off, 4)), Form: int64(s.off2)}
	case ikLockAcquire:
		emitFits(s, 15, 0, 0, 0)
		return ir.Lock{Lock: emitVar(s.a, s.aKey), Class: emitVar(s.b, s.bKey)}
	case ikLockRelease:
		emitFits(s, 15, 0, 0, 0)
		return ir.Unlock{Lock: emitVar(s.a, s.aKey), Class: emitVar(s.b, s.bKey)}
	case ikLockUnknown:
		emitFits(s, 5, 0, 0, 0)
		return ir.LockNotFollowed{What: s.a, Callee: s.b}
	case ikLockCall:
		emitFits(s, 1, 0, 0, 0)
		return ir.PathsMayChange{Callee: s.a}
	case ikLockRebind:
		emitFits(s, 11, 0, 0, 0)
		return ir.LockPathAssigned{Var: emitVar(s.a, s.aKey), Src: ir.ID(s.bKey)}
	case ikGuardedAccess:
		emitFits(s, 31, 0, 0, 0)
		return ir.GuardedAccess{Field: emitVar(s.a, s.aKey), Lock: emitVar(s.b, s.bKey), Through: ir.ID(s.cKey)}
	case ikGuardedEscape:
		emitFits(s, 19, 0, 0, 0)
		return ir.GuardedAddress{Field: emitVar(s.a, s.aKey), Through: ir.ID(s.cKey)}
	case ikRequiredLockCall:
		emitFits(s, 13, 0, 0, 0)
		return ir.LockedCall{Callee: s.a, Lock: emitVar(s.b, s.bKey)}
	case ikIndirectCall:
		emitFits(s, 7, 0, 0, 0)
		return ir.IndirectCall{Pointer: emitVar(s.a, s.aKey), Acquires: emitList(s.b, ";")}
	case ikFnAssign:
		emitFits(s, 5, -1, 0, 0)
		return ir.UndeclaredTarget{Pointer: s.a, Function: s.b, What: ir.TargetProblem(emitWord(s, s.off, 3))}
	case ikSharedUndeclared:
		emitFits(s, 31, 1, 0, 0)
		return ir.UndeclaredShared{What: emitVar(s.a, s.aKey), Lock: s.b, IsVariable: s.off&1 != 0, Type: ir.ID(s.bKey), Through: ir.ID(s.cKey)}
	case ikSetOnceAccess:
		emitFits(s, 19, 1, 0, 0)
		return ir.SetOnceAccess{Field: emitVar(s.a, s.aKey), Writes: s.off&1 != 0, Through: ir.ID(s.cKey)}
	case ikConfinedUse:
		emitFits(s, 31, 0, 0, 0)
		return ir.ConfinedUse{What: emitVar(s.a, s.aKey), Type: emitVar(s.b, s.bKey), Through: ir.ID(s.cKey)}
	case ikConfinedShared:
		emitFits(s, 23, 0, 0, 0)
		return ir.ConfinedShared{What: emitVar(s.a, s.aKey), Type: s.b, Through: ir.ID(s.cKey)}
	case ikUnsharedCall:
		emitFits(s, 21, 0, 0, 0)
		return ir.UnsharedCall{Callee: s.a, Argument: s.b, Var: ir.ID(s.cKey)}
	case ikUnsharedStart:
		emitFits(s, 3, 0, 0, 0)
		return ir.Unshared{Var: emitVar(s.a, s.aKey)}
	case ikUnsharedEnd:
		emitFits(s, 11, 3, 0, 0)
		return ir.MayBeShared{Var: emitVar(s.a, s.aKey), Certain: s.off&1 != 0, Copied: s.off&2 != 0, Handle: ir.ID(s.bKey)}
	case ikThreadStart:
		emitFits(s, 27, 1, 1, 1)
		return ir.ThreadStart{Object: emitVar(s.a, s.aKey), InFrame: s.off&1 != 0, OneAtATime: s.off2&1 != 0, First: s.off3&1 != 0, Handle: ir.ID(s.bKey), EachOf: ir.ID(s.cKey)}
	case ikThreadJoin:
		emitFits(s, 8, 0, 0, 0)
		return ir.ThreadJoin{Handle: ir.ID(s.bKey)}
	case ikLentUse:
		emitFits(s, 11, 0, 0, 0)
		return ir.LentUse{Var: emitVar(s.a, s.aKey), EachOf: ir.ID(s.bKey)}
	case ikLentRound:
		emitFits(s, 8, 0, 0, 0)
		return ir.NextRound{Loop: ir.ID(s.bKey)}
	case ikPtrLoad:
		emitFits(s, 31, -1, 1, 0)
		return ir.PointerLoad{Pointer: emitVar(s.a, s.aKey), From: emitVar(s.b, s.bKey), Origin: ir.PointerOrigin(emitWord(s, s.off, 4)), Adds: s.off2&1 != 0, Field: ir.ID(s.cKey)}
	case ikPtrUse:
		emitFits(s, 3, -1, 0, 0)
		return ir.PointerUse{Pointer: emitVar(s.a, s.aKey), How: ir.PointerUseHow(emitWord(s, s.off, 3))}
	case ikPtrTaken:
		emitFits(s, 16, 0, 0, 0)
		return ir.FieldTaken{Field: ir.ID(s.cKey)}
	}
	emitCannot(instrName(s.ik) + " (line " + strconv.Itoa(s.line) + ")")
	return nil
}
