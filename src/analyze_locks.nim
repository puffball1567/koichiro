## The lock checks of `@threadsafe` scope, included by analyze.nim: which locks are held at each
## point of a function, and what that makes of every access, acquire, release and exit.

type LockState = object
  dead: bool                       ## no path reaches this point
  must: HashSet[string]            ## held on every path; also `unsharedMark & var`, see below
  may: HashSet[tuple[key, at: string]] ## held on some path, and which acquire took it: two
                                   ## names with the same `at` are one lock, known twice
  same: HashSet[string]            ## "x|y": on every path, pointers x and y are equal
  maybeSame: HashSet[string]       ## "x|y": on some path
  given: HashSet[string]           ## on some path, the object this variable designates was stored
                                   ## where another thread can find it
  holds: HashSet[string]           ## "x|y": on some path, the object of x holds a pointer to the
                                   ## object of y: whoever is given x can reach y
  lent: HashSet[tuple[thread, v: string]] ## on some path, this running thread was given the
                                   ## object of v; "" = a thread that is never seen to end
  round: HashSet[string]           ## "v|loop": an element of v was given away in this iteration
  elements: HashSet[string]        ## "v|loop": the threads that have v were each given an element
                                   ## by this loop ("" = all of it)
  loads: HashSet[tuple[p: string, kind: int, lock, disp, field: string]]
                                   ## on some path, the pointer p came from this protected field
  less: HashSet[string]            ## "x|y": the address x is known to be below y

const
  lockSep = "\x1f"
  unsharedMark = "\x01unshared:"   ## in `must`: the object this variable designates is declared
                                   ## `@unshared` and nothing has made it reachable since

proc joinLocks(x: var LockState, y: LockState) =
  ## The state where two paths meet.
  if y.dead: return
  if x.dead:
    x = y
    return
  x.must = x.must * y.must
  x.same = x.same * y.same
  x.less = x.less * y.less
  x.may = x.may + y.may
  x.given = x.given + y.given
  x.holds = x.holds + y.holds
  x.lent = x.lent + y.lent
  x.round = x.round + y.round
  x.elements = x.elements + y.elements
  x.loads = x.loads + y.loads
  x.maybeSame = x.maybeSame + y.maybeSame

proc isUnshared(st: LockState, v: string): bool =
  ## Can no other thread reach the object of `v`: it was never handed out, and every thread that
  ## was given it has ended?
  if v.len == 0 or (unsharedMark & v) notin st.must: return false
  for (_, x) in st.lent:
    if x == v: return false
  true

proc reachable(st: LockState, v: string): seq[string]

proc mayHold(st: LockState): HashSet[string] =
  for (k, _) in st.may: result.incl k

proc partners(pairs: HashSet[string], v: string): seq[string] =
  for p in pairs:
    let f = p.split(lockSep)
    if f.len == 2:
      if f[0] == v: result.add f[1]
      elif f[1] == v: result.add f[0]

proc reachable(st: LockState, v: string): seq[string] =
  ## The variables whose objects can be reached by whoever is given the object of `v`.
  result = @[v]
  var i = 0
  while i < result.len:
    let x = result[i]
    inc i
    for y in partners(st.maybeSame, x):
      if y notin result: result.add y
    for p in st.holds:
      let f = p.split(lockSep)
      if f[0] == x and f[1] notin result: result.add f[1]

proc analyzeLocks(fn: Func, lockOrder: seq[tuple[before, after: string]],
                  vouched: HashSet[int]): seq[Diag] =
  ## One flow analysis over the function. It follows two sets: the locks held on EVERY path
  ## (what an access, a release or a `@requires_lock` call may rely on) and the locks held on
  ## SOME path (what may still be held at an exit, or be acquired twice). `break`, `continue`
  ## and `goto` carry their state to where they jump, and a loop body is analysed with what its
  ## previous iteration leaves, until nothing changes.
  ##  * UNGUARDED_ACCESS, GUARDED_ESCAPE — a `@guarded_by` field without its lock; its address
  ##  * UNDECLARED_SHARED_FIELD — a field beside a lock, about which nothing is declared
  ##  * UNDECLARED_SHARED_DATA — a struct without a lock, or a variable every thread can reach,
  ##    about which nothing is declared
  ##  * CONFINED_SHARED — an object of a `@confined` type that another thread is given
  ##  * NOT_UNSHARED — a call to an `@unshared` function with an object that may be shared
  ##  * SET_ONCE_WRITTEN — a `@set_once` field written where the object may be shared
  ##  * LOCK_LEAKED, LOCK_NOT_ACQUIRED — an exit that breaks the declared balance
  ##  * DOUBLE_LOCK, UNLOCK_WITHOUT_LOCK, REQUIRED_LOCK_NOT_HELD, LOCK_NOT_FOLLOWED
  ##  * LOCK_ORDER_VIOLATION, SAME_CLASS_NO_ORDER, UNDECLARED_INDIRECT_CALL, UNDECLARED_FN_TARGET
  var diags: seq[Diag]
  var said = initHashSet[string]()
  var quiet = 0                                      # > 0 while a fixpoint is being computed
  proc report(line: int, code, msg: string) =
    if quiet > 0: return
    let id = $line & lockSep & code & lockSep & msg
    if id in said: return
    said.incl id
    diags.add Diag(line: line, code: code, msg: msg, sev: sevError)

  var acquiresSet, releasesSet = initHashSet[string]()
  var dispOf = initTable[string, string]()           # lock key -> display name
  for (k, d) in fn.acquiresLocks: acquiresSet.incl k; dispOf[k] = d
  for (k, d) in fn.releasesLocks: releasesSet.incl k; dispOf[k] = d
  for (k, d) in fn.requiresLocks: dispOf[k] = d
  var orderSet = initHashSet[string]()               # "before|after", by display
  for pair in lockOrder: orderSet.incl(pair.before & lockSep & pair.after)
  var frame = initTable[string, string]()            # objects in this frame given to a thread
  var lentAt = initTable[string, int]()              # where a thread was given an object
  var classOf, baseOf = initTable[string, string]()  # lock key -> its @lock_class, its base
  proc disp(k: string): string = dispOf.getOrDefault(k, k)

  proc aliasesOf(k: string, pairs: HashSet[string]): seq[string] =
    ## The keys naming the same lock through another pointer to the same object.
    let i = k.find("::")
    if i > 0 and not k.startsWith(unsharedMark):
      # a USR can itself contain "::", so try every variable the pairs know
      for p in pairs:
        let f = p.split(lockSep)
        for (x, y) in [(f[0], f[1]), (f[1], f[0])]:
          if k.startsWith(x & "::"): result.add y & k[x.len .. ^1]
    for x in partners(pairs, k): result.add x

  proc checkExit(line: int, st: LockState) =
    if fn.name != "main":                            # the process ends with it
      for (_, v) in st.lent:
        if v in frame:
          report(line, "LENT_TO_THREAD",
            "this returns while a thread that was given '" & frame[v] & "' may still be running: " &
            "'" & frame[v] & "' is gone with the function. Join the thread before returning, or " &
            "give it an object from the heap.")
    for (k, d) in fn.unsharedKeys:
      if not isUnshared(st, k):
        report(line, "NOT_UNSHARED",
          "this function declares `@unshared(" & d & ")`, and its callers go on using '" & d &
          "' without a lock after it returns, but here '" & d & "' may have been handed to " &
          "another thread. Hand it out in a function that does not declare it, after this one.")
    var told = initHashSet[string]()               # one lock can be known by several pointers
    for k in toSeq(st.mayHold).sorted:
      let names = @[k] & aliasesOf(k, st.same)
      if names.anyIt(it in acquiresSet or it in told or
                     it in fn.requiresLocks.mapIt(it.key)): continue
      told.incl k
      let d = disp(k)
      if k in releasesSet:
        report(line, "LOCK_LEAKED",
          "'" & d & "' is declared `@releases(" & d & ")` (held by the caller at entry), " &
          "but it is still held at this exit — release it before returning.")
      else:
        report(line, "LOCK_LEAKED",
          "'" & d & "' is acquired in this function but still held at this exit — a leaked " &
          "lock (deadlock on the next acquire). Release it on every path, or declare " &
          "`@acquires(" & d & ")` if the caller takes it held.")
    for (k, d) in fn.acquiresLocks:
      if k notin st.must:
        report(line, "LOCK_NOT_ACQUIRED",
          "'" & d & "' is declared `@acquires(" & d & ")` but it is not provably held on " &
          "this exit path — acquire it on every path, or drop the `@acquires`.")

  proc rebind(st: var LockState, v, source: string) =
    ## The pointer `v` now designates what `source` does ("" = something else entirely): a lock
    ## held through the old value of `v` is no longer the lock `v->…` names.
    if v == source: return
    if v.startsWith("*::"):                          # every path through a field of this name
      let step = v[1 .. ^1] & "::"
      st.must = st.must.toSeq.filterIt(step notin it).toHashSet
      st.same = st.same.toSeq.filterIt(v[1 .. ^1] notin it).toHashSet
      return
    proc ofVar(k, x: string): bool =
      k == x or k.startsWith(x & "::") or k.startsWith(x & "[") or ("[" & x & "]") in k or
        k == unsharedMark & x
    proc under(k, x: string): bool =                 # as ofVar, but not through an index
      k == x or k.startsWith(x & "::") or k.startsWith(x & "[") or k == unsharedMark & x
    if source in st.given: st.given.incl v else: st.given.excl v
    let kept = st.loads.toSeq
    st.loads = kept.filterIt(it.p != v).toHashSet
    if source.len > 0:
      for l in kept:
        if l.p == source: st.loads.incl (v, l.kind, l.lock, l.disp, l.field)
    proc renamed(k: string): string =
      if k == source: v
      elif k == unsharedMark & source: unsharedMark & v
      else: v & k[source.len .. ^1]
    var must = initHashSet[string]()
    for k in st.must:
      if not ofVar(k, v): must.incl k
      if source.len > 0 and under(k, source):
        must.incl renamed(k)
        dispOf.mgetOrPut(renamed(k), disp(k)) = disp(k)
    st.must = must
    var may: typeof(st.may)
    for (k, at) in st.may:
      if not ofVar(k, v): may.incl (k, at)
      else:                                          # still held, under whatever name is left
        let others = aliasesOf(k, st.maybeSame)
        for o in others: may.incl (o, at)
        if others.len == 0:
          let lost = "\x02" & k                      # nothing here leads to it any more
          dispOf[lost] = disp(k)
          may.incl (lost, at)
      if source.len > 0 and under(k, source): may.incl (renamed(k), at)
    st.may = may
    proc without(pairs: HashSet[string]): HashSet[string] =
      for p in pairs:
        let f = p.split(lockSep)
        if not ofVar(f[0], v) and not ofVar(f[1], v): result.incl p
    var lent: typeof(st.lent)
    for (t, x) in st.lent:                           # the handle or the object behind `v` is lost
      if x == v and v notin frame: continue          # a variable whose own storage was given stays
      lent.incl ((if t.len > 0 and ofVar(t, v): "" else: t), x)
    if source.len > 0:
      for (t, x) in st.lent:
        if x == source: lent.incl ((if t.len > 0 and ofVar(t, v): "" else: t), v)
    st.lent = lent
    st.same = without(st.same)
    st.maybeSame = without(st.maybeSame)
    st.less = without(st.less)
    if source.len > 0:
      for x in partners(st.same, source): st.same.incl(v & lockSep & x)
      for x in partners(st.maybeSame, source): st.maybeSame.incl(v & lockSep & x)
      st.same.incl(v & lockSep & source)
      st.maybeSame.incl(v & lockSep & source)

  proc lentConflict(st: LockState, v, loop: string): bool =
    ## May a running thread have what is used here: the object of `v`, or — inside the loop that
    ## gives each thread an element of its own — the element the loop is at?
    if not st.lent.anyIt(it.v == v): return false
    loop.len == 0 or (v & lockSep & loop) in st.round or
      st.elements.anyIt(it.startsWith(v & lockSep) and it != v & lockSep & loop)

  proc unsharedBase(st: LockState, field: string): bool =
    ## Is the field part of an object no other thread can reach?
    for k in st.must:
      if k.startsWith(unsharedMark) and field.startsWith(k[unsharedMark.len .. ^1] & "::") and
         isUnshared(st, k[unsharedMark.len .. ^1]): return true

  proc acquire(st: var LockState, s: Stmt) =
    if s.aKey notin dispOf: dispOf[s.aKey] = s.a
    let held = st.mayHold
    if s.aKey in held or aliasesOf(s.aKey, st.same).anyIt(it in held):
      report(s.line, "DOUBLE_LOCK",
        "'" & s.a & "' is already held on a path reaching here — re-acquiring it " &
        "self-deadlocks a non-recursive mutex. Acquire it once, or mark this " &
        "`@unsafe` if it is a recursive lock.")
    for hk in held:
      if (s.a & lockSep & disp(hk)) in orderSet:
        report(s.line, "LOCK_ORDER_VIOLATION",
          "'" & s.a & "' is declared `@lock_order(" & s.a & " < " & disp(hk) &
          ")` to be acquired BEFORE '" & disp(hk) & "', but '" & disp(hk) &
          "' is already held here — the reverse order, an AB-BA deadlock. Acquire " &
          "them in the declared order on every path.")
    if s.b.len > 0:
      # two instances of one lock class: the one acquired first must be provably the lower
      classOf[s.aKey] = s.b
      baseOf[s.aKey] = s.bKey
      for hk in held:
        if hk == s.aKey or classOf.getOrDefault(hk, "") != s.b: continue
        let hb = baseOf.getOrDefault(hk, "")
        if hb.len == 0 or s.bKey.len == 0 or (hb & lockSep & s.bKey) notin st.less:
          report(s.line, "SAME_CLASS_NO_ORDER",
            "'" & s.a & "' and the already-held '" & disp(hk) &
            "' are two instances of lock class `" & s.b & "` — acquiring both without a " &
            "canonical order risks an AB-BA deadlock (another thread may take them in the " &
            "opposite order). Acquire them lower-address-first under an `if (" &
            "<lower> < <higher>)` guard (or `@unsafe` if a fixed order is otherwise " &
            "guaranteed).")
    for k in aliasesOf(s.aKey, st.same):
      st.must.incl k
      if k notin dispOf: dispOf[k] = s.a
    st.must.incl s.aKey
    st.may.incl (s.aKey, $s.line & ":" & s.aKey)

  proc release(st: var LockState, s: Stmt) =
    if s.aKey notin st.must:
      report(s.line, "UNLOCK_WITHOUT_LOCK",
        "'" & s.a & "' is released here but it is not provably held on every path " &
        "reaching this point — undefined behaviour on an unlocked mutex (or a " &
        "double-unlock). Hold it unconditionally before releasing, or declare " &
        "`@releases(" & s.a & ")` if the caller holds it at entry.")
    for k in aliasesOf(s.aKey, st.maybeSame): st.must.excl k
    var taken = initHashSet[string]()
    for (k, at) in st.may:
      if k == s.aKey: taken.incl at
    let certain = aliasesOf(s.aKey, st.same)
    let possible = aliasesOf(s.aKey, st.maybeSame)
    var left: typeof(st.may)
    for (k, at) in st.may:
      if k == s.aKey or k in certain or (at in taken and k in possible): continue
      left.incl (k, at)
    st.may = left
    st.must.excl s.aKey

  proc step(st: var LockState, s: Stmt) =
    let unshared = isUnshared(st, s.cKey)
    case s.ik
    of ikLockAcquire: acquire(st, s)
    of ikLockRelease: release(st, s)
    of ikLockRebind: rebind(st, s.aKey, s.bKey)
    of ikUnsharedStart: st.must.incl(unsharedMark & s.aKey)
    of ikUnsharedEnd:
      if (s.off and 2) != 0:
        # a copy of the struct holds what the struct held
        for f in toSeq(st.holds).mapIt(it.split(lockSep)):
          if f[0] != s.aKey or f[1] == s.bKey: continue
          if isUnshared(st, s.bKey): st.holds.incl(s.bKey & lockSep & f[1])
          else:
            for x in reachable(st, f[1]):
              st.must.excl(unsharedMark & x)
              st.given.incl x
        return
      # stored in an object that is itself not shared yet, it is not shared either
      if isUnshared(st, s.bKey):
        st.holds.incl(s.bKey & lockSep & s.aKey)
        return
      for x in reachable(st, s.aKey):                # and everything that can be reached from it
        st.must.excl(unsharedMark & x)
        if s.off == 0: st.given.incl x
    of ikThreadStart:
      # a handle that is used again loses the thread it stood for
      if s.bKey.len > 0:
        # (one start can give several objects: `off3` = 1 on the first; a key made by a loop over
        # an array of handles stands for one thread after the other)
        for (t, v) in st.lent.toSeq:
          if t == s.bKey and s.off3 == 1 and
             not (t.endsWith("\x04]") and lentAt.getOrDefault(t & lockSep & v) == s.line):
            st.lent.excl (t, v)
            st.lent.incl ("", v)
      for x in reachable(st, s.aKey):
        if s.off2 == 1 and x == s.aKey and st.lent.anyIt(it.v == x):
          report(s.line, "LENT_TO_THREAD",
            "'" & s.a & "' is given to a thread here while another one may still have it, and " &
            "nothing protects it: the two threads race. Give each its own, join the first one " &
            "before starting the second, or put it in a struct with a lock.")
        st.lent.incl (s.bKey, x)
        lentAt[s.bKey & lockSep & x] = s.line
        let loop = (if x == s.aKey: s.cKey else: "")
        st.elements.incl (x & lockSep & loop)
        st.round.incl (x & lockSep & loop)
      if s.off == 1: frame[s.aKey] = s.a
    of ikThreadJoin:
      for (t, v) in st.lent.toSeq:
        if t == s.bKey: st.lent.excl (t, v)
      let left = st.lent.mapIt(it.v)
      st.elements = st.elements.toSeq.filterIt(it.split(lockSep)[0] in left).toHashSet
    of ikLentRound:
      st.round = st.round.toSeq.filterIt(not it.endsWith(lockSep & s.bKey)).toHashSet
    of ikPtrTaken:
      st.loads = st.loads.toSeq.filterIt(it.field != s.cKey).toHashSet
    of ikPtrLoad:
      if s.off2 == 0: st.loads = st.loads.toSeq.filterIt(it.p != s.aKey).toHashSet
      if s.off == 0 and unsharedBase(st, s.cKey): return
      if s.off == 3:                                 # as `bKey` was: it may have come from there
        for l in st.loads.toSeq:
          if l.p == s.bKey: st.loads.incl (s.aKey, l.kind, l.lock, l.disp, l.field)
        st.maybeSame.incl(s.aKey & lockSep & s.bKey)
        return
      for p in @[s.aKey] & (if s.off2 == 1: partners(st.maybeSame, s.aKey) else: @[]):
        st.loads.incl (p, s.off, s.bKey, s.b, s.cKey)
    of ikPtrUse:
      for l in st.loads:
        if l.p != s.aKey: continue
        case l.kind
        of 0:
          if s.off != 2 and l.lock.len > 0 and l.lock in st.must: continue
          if s.off == 2:
            report(s.line, "GUARDED_ESCAPE",
              "'" & s.a & "' points into data that '" & l.disp & "' protects, and here it goes " &
              "where it can be used after the lock is released. Copy what is needed while the " &
              "lock is held, or take the data out of the field first.")
          else:
            report(s.line, "UNGUARDED_ACCESS",
              "'" & s.a & "' points into data that '" & l.disp & "' protects, and is used here " &
              "without '" & l.disp & "' provably held on this path — a data race. Use it while " &
              "the lock is held, copy the data, or take it out of the field first.")
        of 1:
          if s.off == 1:
            report(s.line, "SET_ONCE_WRITTEN",
              "'" & s.a & "' leads to the data of '" & l.disp & "', declared `@set_once`, and it " &
              "is written here where other threads may read it without a lock. Declare the field " &
              "`@guarded_by(<lock>)` instead, or write the data before the object is shared.")
        else:
          report(s.line, "UNDECLARED_SHARED_DATA",
            "'" & s.a & "' is used here, and koichiro cannot tell what it points to: it was made " &
            "from a number. Nothing shows whether another thread uses the same memory.")
    of ikLentUse:
      if lentConflict(st, s.aKey, s.bKey):
        report(s.line, "LENT_TO_THREAD",
          "'" & s.a & "' is used here while a thread that was given its address may still be " &
          "running: the two race. Join the thread first, or give it a copy of its own.")
    of ikLockUnknown:
      report(s.line, "LOCK_NOT_FOLLOWED",
        "'" & s.b & "' is called on a lock koichiro cannot identify here: whether it is released, " &
        "taken twice, or the one that protects an access cannot be checked. Take a pointer to the " &
        "lock or to its object first (`S *s = ...;`) and use it for the lock, the access and the " &
        "unlock.")
    of ikLockCall:
      st.must = st.must.toSeq.filterIt("::~" notin it).toHashSet
      st.same = st.same.toSeq.filterIt("::~" notin it).toHashSet
    of ikUnsharedCall:
      if unshared: return
      report(s.line, "NOT_UNSHARED",
        "'" & s.a & "' declares `@unshared`: it uses the object without a lock, so no other " &
        "thread may reach it during the call. Nothing shows that for '" & s.b & "' here: it was " &
        "not made in this function, or it was stored or given to a thread that has not been " &
        "joined. Call it before the object is handed out or after the threads are joined, or " &
        "declare `@unshared(<parameter>)` on this function, so that its callers are checked.")
    of ikConfinedUse:
      if unshared or (s.cKey notin st.given and not lentConflict(st, s.cKey, s.bKey)): return
      report(s.line, "CONFINED_SHARED",
        "'" & s.a & "' is used here after the object was given to a thread that may still be " &
        "running, or stored where another one can find it. `" & s.b & "` is declared `@confined`: one thread at a time uses an object of it. " &
        "Finish with the object before handing it over, or join the thread first.")
    of ikConfinedShared:
      if s.b.len == 0:
        report(s.line, "CONFINED_SHARED",
          "'" & s.a & "' is declared `@confined`, but " & s.cKey & ": more than one thread can " &
          "use it. Declare which lock protects it (`@guarded_by`), or make it an atomic.")
        return
      if s.cKey.len > 0 and (unsharedMark & s.cKey) in st.must: return   # followed until the join
      report(s.line, "CONFINED_SHARED",
        "'" & s.a & "' is passed to a new thread, but `" & s.b & "` is declared `@confined` and " &
        "this function did not make the object: whoever it belongs to can go on using it. Give " &
        "the thread an object made here, or declare how the fields are protected.")
    of ikGuardedAccess:
      if unshared or (s.bKey.len > 0 and s.bKey in st.must): return
      if s.bKey.startsWith("="):                     # known by its spelling only
        if st.must.anyIt(not it.startsWith(unsharedMark) and disp(it) == s.b): return
      if s.bKey.len == 0:
        report(s.line, "UNGUARDED_ACCESS",
          "'" & s.a & "' is declared `@guarded_by(" & s.b & ")`, but koichiro cannot tell which " &
          "lock protects this access: the object is not reached through a plain variable here, " &
          "or the access runs at another time than the code around it. Take a pointer to the " &
          "object first, lock through that pointer and access the field through it, or mark " &
          "the access @unsafe.")
      else:
        report(s.line, "UNGUARDED_ACCESS",
          "'" & s.a & "' is declared `@guarded_by(" & s.b & ")`, but it is read/" &
          "written here without '" & s.b & "' provably held on this path — a data " &
          "race. Acquire '" & s.b & "' before the access (and release it after), or " &
          "mark the access @unsafe.")
    of ikGuardedEscape:
      # held or not: holding the lock now does not protect what is done through the pointer later
      if unshared: return
      report(s.line, "GUARDED_ESCAPE",
        "the address of guarded field '" & s.a & "' is taken here — a pointer to it " &
        "escapes the lock's protection, so koichiro cannot verify accesses through it are " &
        "guarded (an alias can race after the lock is released). Keep the access inline " &
        "(`" & s.a & "`) under the lock, or restructure so the address does not escape.")
    of ikSharedUndeclared:
      if unshared: return
      if s.b.len == 0:
        # one question for each type and function, unless it was answered `@unsafe` on the line
        let id = "asked" & lockSep & s.bKey
        if quiet > 0 or id in said: return
        if s.line notin vouched: said.incl id
        report(s.line, "UNDECLARED_SHARED_DATA",
          (if s.off == 1:
             "'" & s.a & "' is a variable every thread can reach, and nothing declares how it is " &
             "protected. "
           else:
             "'" & s.a & "' is accessed here, and nothing declares whether objects of `" & s.bKey &
             "` are shared between threads, or which lock protects them. ") &
          "If a lock does, put the code that uses it under the lock between " &
          "`@lock_start(<lock>)` and `@lock_end`, or declare `@guarded_by(<lock>)` on the " &
          (if s.off == 1: "variable" else: "field") & "; if it is written once before it is " &
          "shared, `@set_once`; if only one thread uses " &
          (if s.off == 1: "it, `@confined` on the variable."
           else: "an object at a time, `@confined` on the struct."))
        return
      report(s.line, "UNDECLARED_SHARED_FIELD",
        "'" & s.a & "' is accessed here, and its struct also holds the lock '" & s.b &
        "', but nothing declares whether that lock protects it — koichiro cannot tell a data " &
        "race from an intended access. Declare it on the field: `@guarded_by(" & s.b &
        ")` if it is only touched with the lock held, or `@set_once` if it is written before " &
        "the object is shared and only read afterwards. A function that runs before the " &
        "object is shared, or after it no longer is, declares `@unshared(<parameter>)`.")
    of ikSetOnceAccess:
      if s.off == 0 or unshared: return
      report(s.line, "SET_ONCE_WRITTEN",
        "'" & s.a & "' is declared `@set_once`, but it is written here (or a pointer that can " &
        "write it is handed out) where the object may already be shared — a data race with " &
        "every reader that relies on the declaration. Write it only in a function that declares " &
        "`@unshared(<variable>)`, or declare the field `@guarded_by(<lock>)` instead.")
    of ikRequiredLockCall:
      var held = false
      if s.bKey.len > 0: held = s.bKey in st.must
      else:
        for hk in st.must:
          if disp(hk) == s.b: held = true
      if not held:
        report(s.line, "REQUIRED_LOCK_NOT_HELD",
          "'" & s.a & "' is declared `@requires_lock(" & s.b & ")`, but '" & s.b &
          "' is not provably held on every path to this call — the callee accesses " &
          "state the caller must have locked (a data race). Acquire '" & s.b &
          "' before calling, or mark the call `@unsafe`.")
    of ikIndirectCall:
      if s.aKey != "T":
        if st.may.len > 0:
          report(s.line, "UNDECLARED_INDIRECT_CALL",
            "the call through '" & s.a & "' has no declared `@calls(...)` targets, so its " &
            "lock behaviour is unknown — calling it while holding a lock can deadlock " &
            "(the callee may take a lock in a conflicting order). Declare the callable " &
            "targets with `@calls(...)`; do not silence this with @unsafe.")
      else:
        for la in s.b.split(';'):
          if la.len == 0: continue
          for hk in st.mayHold:
            if (la & lockSep & disp(hk)) in orderSet:
              report(s.line, "LOCK_ORDER_VIOLATION",
                "the call through '" & s.a & "' may acquire '" & la &
                "', declared `@lock_order(" & la & " < " & disp(hk) &
                ")` to precede the already-held '" & disp(hk) &
                "' — an AB-BA deadlock via the callback. Reorder so the callback's lock " &
                "is taken first, or split the call out from the held region.")
    of ikFnAssign:
      let f = fnTargetFinding(s, "`@calls(...)`")
      report(s.line, f.code, f.msg)
    else: discard

  proc toggles(stmts: seq[Stmt], acq, rel: var HashSet[string], rebinds: var bool) =
    ## Every lock acquired / released anywhere in `stmts`.
    for s in stmts:
      case s.kind
      of stInstr:
        if s.ik == ikLockAcquire: acq.incl s.aKey
        elif s.ik == ikLockRelease: rel.incl s.aKey
        elif s.ik in {ikLockRebind, ikUnsharedEnd}: rebinds = true
      of stIf:
        if s.condLockKey.len > 0: acq.incl s.condLockKey
        toggles(s.thenBody, acq, rel, rebinds)
        toggles(s.elseBody, acq, rel, rebinds)
      of stLoop: toggles(s.loopBody, acq, rel, rebinds)
      of stSwitch:
        for c in s.cases: toggles(c, acq, rel, rebinds)
      of stTry:
        toggles(s.tryBody, acq, rel, rebinds)
        for h in s.handlers: toggles(h, acq, rel, rebinds)
      of stLabel: discard

  var gotoIn = initTable[string, LockState]()
  var tryDepth = 0
  proc walk(stmts: seq[Stmt], st: var LockState, breaks, conts: var seq[LockState]) =
    for s in stmts:
      if st.dead and s.kind != stLabel: continue
      case s.kind
      of stInstr:
        case s.ik
        of ikReturn:
          checkExit(s.line, st)
          st.dead = true
        of ikThrow:
          if tryDepth == 0: checkExit(s.line, st)
          st.dead = true
        of ikBreak:
          breaks.add st
          st.dead = true
        of ikContinue:
          conts.add st
          st.dead = true
        of ikGoto:
          if s.a in gotoIn: joinLocks(gotoIn[s.a], st)
          else: gotoIn[s.a] = st
          st.dead = true
        of ikUnsupportedGoto: st.dead = true       # refused by the ownership check
        else: step(st, s)
      of stIf:
        var other = st
        if s.condLockKey.len > 0:                  # trylock: held on the success branch only
          if s.condLockKey notin dispOf: dispOf[s.condLockKey] = s.condLockDisp
          if s.condLockOnThen:
            st.must.incl s.condLockKey; st.may.incl (s.condLockKey, $s.line & ":try")
          else:
            other.must.incl s.condLockKey; other.may.incl (s.condLockKey, $s.line & ":try")
        if s.condPtrOp.len > 0 and s.condPtrL.len > 0 and s.condPtrR.len > 0:
          let lr = s.condPtrL & lockSep & s.condPtrR
          let rl = s.condPtrR & lockSep & s.condPtrL
          if s.condPtrOp in ["<", "<="]: st.less.incl lr; other.less.incl rl
          else: st.less.incl rl; other.less.incl lr
        walk(s.thenBody, st, breaks, conts)
        walk(s.elseBody, other, breaks, conts)
        joinLocks(st, other)
      of stLoop:
        let entry = st
        let endless = s.doWhile and not s.contExits and not s.noBackEdge
                                                   # `while (1)`: left by a jump only
        let h = (if s.headerAt in 0 .. s.loopBody.len: s.headerAt else: s.loopBody.len)
        let own = s.loopBody[0 ..< h]              # the body, and what the loop itself runs
        let header = s.loopBody[h .. ^1]           # after it: increment and test
        proc iteration(top: LockState, outs: var seq[LockState]): LockState =
          result = top
          var cs: seq[LockState]
          walk(own, result, outs, cs)
          for c in cs: joinLocks(result, c)
          var late: seq[LockState]                 # a `continue` inside the header: none in C
          walk(header, result, outs, late)
          for c in late: joinLocks(result, c)
        var top = entry
        if not s.noBackEdge:
          inc quiet
          var settled = false
          for round in 0 ..< 24:
            var b: seq[LockState]
            var next = entry
            joinLocks(next, iteration(top, b))
            joinLocks(next, top)
            if next == top:
              settled = true
              break
            top = next
          if not settled: top.must.clear()         # no bound reached: rely on no lock
          dec quiet
        var outs: seq[LockState]
        var after = iteration(top, outs)
        if endless: after = LockState(dead: true)
        elif not s.doWhile: joinLocks(after, top)  # the test fails before an iteration
        for o in outs: joinLocks(after, o)
        st = after
      of stSwitch:
        var acc = (if s.hasDefault: LockState(dead: true) else: st)
        var outs: seq[LockState]
        for c in s.cases:
          var cv = st
          walk(c, cv, outs, conts)
          joinLocks(acc, cv)
        for o in outs: joinLocks(acc, o)
        st = acc
      of stTry:
        # a handler is entered from any point of the body: every lock the body takes may be
        # held there, and none it releases can be relied on
        var entry = st
        var acq, rel = initHashSet[string]()
        var rebinds = false
        toggles(s.tryBody, acq, rel, rebinds)
        for k in acq: entry.may.incl (k, $s.line & ":body:" & k)
        entry.must = (if rebinds or rel.len > 0: initHashSet[string]() else: entry.must)
        inc tryDepth
        walk(s.tryBody, st, breaks, conts)
        dec tryDepth
        for hb in s.handlers:
          var hv = entry
          walk(hb, hv, breaks, conts)
          joinLocks(st, hv)
      of stLabel:
        if s.labelName in gotoIn: joinLocks(st, gotoIn[s.labelName])

  var entry: LockState
  for (k, _) in fn.releasesLocks: entry.must.incl k; entry.may.incl (k, "entry:" & k)
  for (k, _) in fn.requiresLocks: entry.must.incl k; entry.may.incl (k, "entry:" & k)
  # a `goto` backwards reaches its label on a later round; only the last round reports
  inc quiet
  var before = -1
  for round in 0 ..< 24:
    var st = entry
    var b, c: seq[LockState]
    walk(fn.body, st, b, c)
    var size = 0
    for g in gotoIn.values: size += g.may.len + g.maybeSame.len + 1000 - g.must.len - g.same.len
    if size == before: break
    before = size
  dec quiet
  var st = entry
  var b, c: seq[LockState]
  walk(fn.body, st, b, c)
  if not st.dead: checkExit(fn.line, st)           # the end of the body returns
  diags
