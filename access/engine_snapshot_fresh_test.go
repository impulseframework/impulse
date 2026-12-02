package access

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/impulseframework/impulse/access/internal/policy"
	"github.com/impulseframework/impulse/accesstypes"
)

// idleBound is the heartbeat interval of the engines these tests build: the bound a
// check holds the snapshot to.
const idleBound = time.Minute

// countedStore is a policy store that counts the reads of the policy made of it, the
// engine's reads of what changed and the whole reads alike, and holds a read open while a
// test wants one in flight. A held read has taken the store's rows before it waits, as a
// read in flight has: what is written while it waits is not in it.
type countedStore struct {
	*fakeStore
	reads atomic.Int64

	mu      sync.Mutex
	hold    chan struct{}
	entered chan struct{}
}

func newCountedStore(store *fakeStore) *countedStore {
	return &countedStore{fakeStore: store, entered: make(chan struct{}, 1024)}
}

func (s *countedStore) ReadPolicy(ctx context.Context) (*policy.Records, error) {
	s.reads.Add(1)
	records, err := s.fakeStore.ReadPolicy(ctx)
	s.waitWhileHeld()

	return records, err
}

func (s *countedStore) ReadPolicyChanges(ctx context.Context, held map[accesstypes.PolicyScope]time.Time) (*policy.Changes, error) {
	s.reads.Add(1)
	changes, err := s.fakeStore.ReadPolicyChanges(ctx, held)
	s.waitWhileHeld()

	return changes, err
}

// waitWhileHeld holds a read that has taken the store's rows open while the test holds
// the reads (holdReads), announcing it on entered first.
func (s *countedStore) waitWhileHeld() {
	s.mu.Lock()
	hold := s.hold
	s.mu.Unlock()
	if hold != nil {
		s.entered <- struct{}{}
		<-hold
	}
}

// holdReads holds open the reads that begin from now, each announcing itself on entered
// once it has taken the store's rows, until release is called.
func (s *countedStore) holdReads() (entered <-chan struct{}, release func()) {
	hold := make(chan struct{})
	s.mu.Lock()
	s.hold = hold
	s.mu.Unlock()

	return s.entered, func() {
		s.mu.Lock()
		s.hold = nil
		s.mu.Unlock()
		close(hold)
	}
}

// awaitRead waits for a read the store holds open to begin, and fails the test when
// none does: the read the test was written to see was never made.
func awaitRead(t *testing.T, entered <-chan struct{}) {
	t.Helper()

	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("no read of the policy store began")
	}
}

// idleEngine builds an engine as an instance that gets no CPU between requests has it:
// no reload loop and no signal watch run (noLoops), so nothing but a check reads the
// store, on a clock the test moves, with idleBound as the heartbeat interval. The
// reload errors the engine reports are counted.
func idleEngine(t *testing.T, store Store) (e *snapshotEngine, clock *movedClock, reported *atomic.Int64) {
	t.Helper()

	reported = new(atomic.Int64)
	opts := defaultClientOptions()
	opts.collection = fixtureCollection
	opts.heartbeatInterval = idleBound
	opts.onReloadError = func(error) { reported.Add(1) }
	clock = newMovedClock(noon)
	e = newSnapshotEngine(store, nil, opts)
	e.noLoops = true
	e.clock = clock.now
	t.Cleanup(func() {
		if err := e.close(); err != nil {
			t.Errorf("snapshotEngine.close() error = %v", err)
		}
	})

	return e, clock, reported
}

// advance moves the clock on by d.
func (c *movedClock) advance(d time.Duration) {
	c.nanos.Add(int64(d))
}

// lists asks the engine whether erin lists the resource in tenant1.
func lists(e *snapshotEngine, resource accesstypes.Resource) (bool, error) {
	got, err := e.checkUserResources(context.Background(), accesstypes.NewEnvironment(), "erin", tenant1Scope, "List", resource)
	if err != nil {
		return false, err
	}

	return got[0].granted, nil
}

// listsWidgets asks the engine whether erin lists widgets in tenant1: what the write
// grantWidgets makes, as another instance's, turns from denied to granted.
func listsWidgets(t *testing.T, e *snapshotEngine) bool {
	t.Helper()

	granted, err := lists(e, "widgets")
	if err != nil {
		t.Fatalf("checkUserResources() error = %v, want an answer from a snapshot", err)
	}

	return granted
}

// answer is what a check made on a goroutine of its own came to.
type answer struct {
	granted bool
	err     error
}

// Test_snapshotEngine_idleInstance_bound pins the bound on an instance whose loops do
// not run: a change another instance wrote is not seen inside the heartbeat interval,
// with no read of the store, and is seen by the first check past it; checks arriving
// together past the bound cost one read of the store between them, and every one of
// them is answered from it.
func Test_snapshotEngine_idleInstance_bound(t *testing.T) {
	t.Parallel()

	const checks = 50

	store := newCountedStore(engineFakeStore(t))
	e, clock, _ := idleEngine(t, store)

	if listsWidgets(t, e) {
		t.Fatal("widgets granted before the change")
	}
	if got := store.reads.Load(); got != 1 {
		t.Fatalf("store reads for the first check = %d, want 1: the first load", got)
	}

	// Another instance grants widgets. Nothing tells this one.
	grantWidgets(t, store.fakeStore)

	for _, age := range []time.Duration{0, idleBound / 2, idleBound} {
		clock.set(noon.Add(age))
		if listsWidgets(t, e) {
			t.Errorf("%s after the last read: the check saw the change, want the snapshot's answer inside the bound", age)
		}
	}
	if got := store.reads.Load(); got != 1 {
		t.Errorf("store reads inside the bound = %d, want still 1", got)
	}

	// Past the bound the instance gets requests again, many at once.
	clock.set(noon.Add(idleBound + time.Second))
	entered, release := store.holdReads()
	answers := make(chan answer, checks)
	for range checks {
		go func() {
			granted, err := lists(e, "widgets")
			answers <- answer{granted: granted, err: err}
		}()
	}
	awaitRead(t, entered)
	// The other checks arrive while the read is in flight. The counts below hold
	// whenever they arrive: one that comes after the read has landed reads nothing.
	time.Sleep(50 * time.Millisecond)
	release()

	for range checks {
		if got := <-answers; got.err != nil || !got.granted {
			t.Errorf("a check past the bound = (%v, %v), want the change seen", got.granted, got.err)
		}
	}
	if got := store.reads.Load(); got != 2 {
		t.Errorf("store reads after %d checks arriving together past the bound = %d, want 2: the first load and one read for them all", checks, got)
	}

	// The bound holds again from that read.
	clock.advance(idleBound)
	if !listsWidgets(t, e) {
		t.Error("widgets denied after the reload")
	}
	if got := store.reads.Load(); got != 2 {
		t.Errorf("store reads inside the bound of the reload = %d, want still 2", got)
	}
}

// Test_snapshotEngine_idleInstance_hint pins a hint on an instance whose loops do not
// run: once the hint is recorded, the next check reads the store before it answers and
// sees the change, inside the bound; the checks after it read nothing until another
// hint or the bound; and a hint that arrives while a read is in flight is not cleared
// by that read, so the check after it reads once more.
func Test_snapshotEngine_idleInstance_hint(t *testing.T) {
	t.Parallel()

	store := newCountedStore(engineFakeStore(t))
	e, clock, _ := idleEngine(t, store)
	listsGadgets := func() bool {
		t.Helper()
		granted, err := lists(e, "gadgets")
		if err != nil {
			t.Fatalf("checkUserResources() error = %v", err)
		}

		return granted
	}

	if listsWidgets(t, e) {
		t.Fatal("widgets granted before the change")
	}

	// Another instance grants widgets and announces it; the announcement reaches this
	// instance, whose loop does not run.
	grantWidgets(t, store.fakeStore)
	e.hinted()
	if !listsWidgets(t, e) {
		t.Error("the first check after the hint did not see the change")
	}
	if got := store.reads.Load(); got != 2 {
		t.Errorf("store reads after the first check behind a hint = %d, want 2: the first load and the hint's read", got)
	}
	for range 5 {
		listsWidgets(t, e)
	}
	if got := store.reads.Load(); got != 2 {
		t.Errorf("store reads for the checks after it = %d, want still 2", got)
	}

	// A hint while a read is in flight. The read in flight began behind an earlier
	// hint and has taken the store's rows; then another instance grants gadgets and
	// announces it.
	e.hinted()
	entered, release := store.holdReads()
	inFlight := make(chan answer, 1)
	go func() {
		granted, err := lists(e, "gadgets")
		inFlight <- answer{granted: granted, err: err}
	}()
	awaitRead(t, entered)
	if err := store.InsertGrant(context.Background(), tenant1Policy, "Editor", "List", "gadgets", "", ""); err != nil {
		t.Fatalf("InsertGrant() error = %v", err)
	}
	e.hinted()
	release()
	if got := <-inFlight; got.err != nil || got.granted {
		t.Errorf("the check whose read began before the grant = (%v, %v), want it answered from that read", got.granted, got.err)
	}
	if got := store.reads.Load(); got != 3 {
		t.Fatalf("store reads once the read in flight landed = %d, want 3", got)
	}

	if !listsGadgets() {
		t.Error("the check after a hint that arrived during a read did not see the change: the read in flight cleared the hint")
	}
	if got := store.reads.Load(); got != 4 {
		t.Errorf("store reads after it = %d, want 4: one more read for the hint that arrived during the last", got)
	}
	listsGadgets()
	if got := store.reads.Load(); got != 4 {
		t.Errorf("store reads for the check after that = %d, want still 4", got)
	}

	// With nothing announced, the bound alone asks for the next read.
	clock.advance(idleBound + time.Second)
	listsGadgets()
	if got := store.reads.Load(); got != 5 {
		t.Errorf("store reads for the first check past the bound = %d, want 5", got)
	}
}

// Test_snapshotEngine_idleInstance_failedRead pins a store read that fails on the
// check's path: it is reported, the last good snapshot answers, the checks that come
// in the pause after it are answered from that snapshot with no read and no report,
// a hint from another instance included, and the first check after the pause tries the
// store again. A policy write of this instance ends the pause: the store has accepted
// a write, so the next check reads it and sees the write.
func Test_snapshotEngine_idleInstance_failedRead(t *testing.T) {
	t.Parallel()

	store := newCountedStore(engineFakeStore(t))
	e, clock, reported := idleEngine(t, store)

	if listsWidgets(t, e) {
		t.Fatal("widgets granted before the change")
	}
	grantWidgets(t, store.fakeStore)
	clock.advance(idleBound + time.Second)

	steps := []struct {
		name string
		// wait is how long after the step before it the check is made.
		wait         time.Duration
		do           func()
		storeErr     error
		wantGranted  bool
		wantReads    int64
		wantReported int64
	}{
		{name: "the read past the bound fails", storeErr: errors.New("store down"), wantGranted: false, wantReads: 2, wantReported: 1},
		{
			name: "a check at the end of the pause reads nothing, though the store is back",
			wait: reloadPause - time.Nanosecond, storeErr: nil, wantGranted: false, wantReads: 2, wantReported: 1,
		},
		{
			name:     "a hint inside the pause does not make a check read",
			do:       e.hinted,
			storeErr: nil, wantGranted: false, wantReads: 2, wantReported: 1,
		},
		{
			name: "the first check after the pause tries the store again",
			wait: time.Nanosecond, storeErr: errors.New("store down"), wantGranted: false, wantReads: 3, wantReported: 2,
		},
		{
			name:     "a check inside the next pause, with no write of this instance, reads nothing",
			storeErr: nil, wantGranted: false, wantReads: 3, wantReported: 2,
		},
		{
			name:     "a policy write of this instance inside the pause makes the next check read; that read fails and is reported",
			do:       e.policyWritten,
			storeErr: errors.New("store down"), wantGranted: false, wantReads: 4, wantReported: 3,
		},
		{
			name:     "the read that failed after the write began a pause of its own: a check inside it reads nothing",
			storeErr: nil, wantGranted: false, wantReads: 4, wantReported: 3,
		},
		{
			name:     "a second write inside that pause makes the next check read, and it sees the write",
			do:       e.policyWritten,
			storeErr: nil, wantGranted: true, wantReads: 5, wantReported: 3,
		},
		{name: "the check after it reads nothing", storeErr: nil, wantGranted: true, wantReads: 5, wantReported: 3},
	}
	// One engine's history, so the steps run in order.
	for _, step := range steps {
		clock.advance(step.wait)
		if step.do != nil {
			step.do()
		}
		store.setFail(step.storeErr)
		if got := listsWidgets(t, e); got != step.wantGranted {
			t.Errorf("%s: widgets granted = %v, want %v", step.name, got, step.wantGranted)
		}
		if got := store.reads.Load(); got != step.wantReads {
			t.Errorf("%s: store reads so far = %d, want %d", step.name, got, step.wantReads)
		}
		if got := reported.Load(); got != step.wantReported {
			t.Errorf("%s: reload errors reported so far = %d, want %d", step.name, got, step.wantReported)
		}
	}
}

// Test_snapshotEngine_idleInstance_storeDown pins what a store that refuses at once
// costs an instance: the checks that find the snapshot due together read the store once
// and report once, the checks that come inside the pause after read nothing more, and
// the checks that come after the pause read it once more between them. Every one of
// them is answered from the last good snapshot.
func Test_snapshotEngine_idleInstance_storeDown(t *testing.T) {
	t.Parallel()

	const checks = 50
	store := newCountedStore(engineFakeStore(t))
	e, clock, reported := idleEngine(t, store)
	if listsWidgets(t, e) {
		t.Fatal("widgets granted before the change")
	}
	grantWidgets(t, store.fakeStore)
	clock.advance(idleBound + time.Second)
	store.setFail(errors.New("store down"))

	waves := []struct {
		name         string
		advance      time.Duration
		wantReads    int64
		wantReported int64
	}{
		{name: "the checks that find the snapshot due", advance: 0, wantReads: 1, wantReported: 1},
		{name: "the checks inside the pause", advance: reloadPause / 2, wantReads: 1, wantReported: 1},
		{name: "the checks after the pause", advance: reloadPause / 2, wantReads: 2, wantReported: 2},
	}
	before := store.reads.Load()
	for _, wave := range waves {
		clock.advance(wave.advance)
		answers := make(chan answer, checks)
		for range checks {
			go func() {
				granted, err := lists(e, "widgets")
				answers <- answer{granted: granted, err: err}
			}()
		}
		for range checks {
			if got := <-answers; got.err != nil || got.granted {
				t.Errorf("%s: a check = (%v, %v), want the last good snapshot's answer", wave.name, got.granted, got.err)
			}
		}
		if got := store.reads.Load() - before; got != wave.wantReads {
			t.Errorf("%s: store reads so far for %d checks a wave = %d, want %d", wave.name, checks, got, wave.wantReads)
		}
		if got := reported.Load(); got != wave.wantReported {
			t.Errorf("%s: reload errors reported so far = %d, want %d", wave.name, got, wave.wantReported)
		}
	}
}

// Test_snapshotEngine_servingInstance pins what the loops still do on an instance that
// is serving, and what they cost: a hint shows the change to the very next check, a
// local write likewise, each for one read of the store, whoever made it, the check or
// the loop; and the loop reloads on a hint and on its tick with no check asking.
func Test_snapshotEngine_servingInstance(t *testing.T) {
	t.Parallel()

	// peeks reads the engine's current snapshot without asking the engine anything, so
	// no check's own read can be what brought a change in.
	peeks := func(e *snapshotEngine) bool {
		snap := e.peek()

		return snap != nil && snap.decideUserResources("erin", tenant1Scope, "List", "widgets")[0].granted
	}

	t.Run("a hint shows the change to the next check for one read of the store", func(t *testing.T) {
		t.Parallel()

		store := newCountedStore(engineFakeStore(t))
		sig := newFakeSignal()
		opts := defaultClientOptions()
		opts.signal = sig
		e := testEngine(t, store, opts)
		if listsWidgets(t, e) {
			t.Fatal("widgets granted before the change")
		}
		select {
		case <-sig.watchStarted:
		case <-time.After(5 * time.Second):
			t.Fatal("ChangeSignal.Watch was never started")
		}
		before := store.reads.Load()

		grantWidgets(t, store.fakeStore)
		sig.trigger()
		if !listsWidgets(t, e) {
			t.Error("the first check after the hint did not see the change")
		}
		// The loop was woken by the same hint; whichever of the two read the store, the
		// other found the read made.
		time.Sleep(100 * time.Millisecond)
		if got := store.reads.Load() - before; got != 1 {
			t.Errorf("store reads for one hint = %d, want 1 between the loop and the check", got)
		}
	})

	t.Run("a local write shows to the next check for one read of the store", func(t *testing.T) {
		t.Parallel()

		store := newCountedStore(engineFakeStore(t))
		e := testEngine(t, store, nil)
		if listsWidgets(t, e) {
			t.Fatal("widgets granted before the write")
		}
		before := store.reads.Load()

		grantWidgets(t, store.fakeStore)
		e.policyChanged()
		if !listsWidgets(t, e) {
			t.Error("the first check after the write did not see it")
		}
		time.Sleep(100 * time.Millisecond)
		if got := store.reads.Load() - before; got != 1 {
			t.Errorf("store reads for one local write = %d, want 1 between the loop and the check", got)
		}
	})

	t.Run("the loop reloads on a hint with no check asking", func(t *testing.T) {
		t.Parallel()

		store := newCountedStore(engineFakeStore(t))
		sig := newFakeSignal()
		opts := defaultClientOptions()
		opts.signal = sig
		e := testEngine(t, store, opts)
		if listsWidgets(t, e) {
			t.Fatal("widgets granted before the change")
		}
		select {
		case <-sig.watchStarted:
		case <-time.After(5 * time.Second):
			t.Fatal("ChangeSignal.Watch was never started")
		}

		grantWidgets(t, store.fakeStore)
		sig.trigger()
		waitUntil(t, "the loop never reloaded on the hint", func() bool {
			return peeks(e)
		})
	})

	t.Run("the loop reloads on its tick with no check asking", func(t *testing.T) {
		t.Parallel()

		store := newCountedStore(engineFakeStore(t))
		opts := defaultClientOptions()
		opts.collection = fixtureCollection
		opts.heartbeatInterval = 20 * time.Millisecond
		e := newSnapshotEngine(store, nil, opts)
		// The engine's clock does not move, so the snapshot never passes its bound:
		// what reloads is the tick asking for the read, as the loop's ticker must.
		e.clock = newMovedClock(noon).now
		t.Cleanup(func() {
			if err := e.close(); err != nil {
				t.Errorf("snapshotEngine.close() error = %v", err)
			}
		})
		if err := e.waitReady(context.Background()); err != nil {
			t.Fatalf("waitReady() error = %v", err)
		}

		grantWidgets(t, store.fakeStore)
		waitUntil(t, "the loop never reloaded on its tick", func() bool {
			return peeks(e)
		})
	})
}

// Test_snapshotEngine_tick pins the loop's heartbeat: every tick reads the store,
// whatever the snapshot's age, so on an instance that is serving it is the loop that
// reads as each interval ends and not the check that finds it ended; and the check
// after a tick reads nothing.
func Test_snapshotEngine_tick(t *testing.T) {
	t.Parallel()

	store := newCountedStore(engineFakeStore(t))
	e, _, _ := idleEngine(t, store)
	if listsWidgets(t, e) {
		t.Fatal("widgets granted before the change")
	}

	// The clock does not move: the snapshot stays inside its bound throughout.
	grantWidgets(t, store.fakeStore)
	for tick := int64(1); tick <= 3; tick++ {
		e.tick()
		if got := store.reads.Load(); got != 1+tick {
			t.Errorf("store reads after tick %d = %d, want %d: the first load and one read a tick", tick, got, 1+tick)
		}
	}
	if !listsWidgets(t, e) {
		t.Error("the check after a tick did not see the change the tick read")
	}
	if got := store.reads.Load(); got != 4 {
		t.Errorf("store reads after the check behind the ticks = %d, want still 4", got)
	}
}

// Test_snapshotEngine_closed pins that a closed engine reads the store no more: its
// checks are answered from the last snapshot, whatever is written, announced or past
// the bound, and nothing is reported.
func Test_snapshotEngine_closed(t *testing.T) {
	t.Parallel()

	store := newCountedStore(engineFakeStore(t))
	e, clock, reported := idleEngine(t, store)
	if listsWidgets(t, e) {
		t.Fatal("widgets granted before the change")
	}
	if err := e.close(); err != nil {
		t.Fatalf("close() error = %v", err)
	}
	reads := store.reads.Load()

	grantWidgets(t, store.fakeStore)
	e.policyChanged()
	e.hinted()
	clock.advance(idleBound + time.Second)
	if listsWidgets(t, e) {
		t.Error("a closed engine's check saw a change, want the last snapshot's answer")
	}
	if got := store.reads.Load(); got != reads {
		t.Errorf("store reads after close = %d, want %d: a closed engine reads nothing", got, reads)
	}
	if got := reported.Load(); got != 0 {
		t.Errorf("reload errors reported = %d, want 0", got)
	}
}

// changesStore is a policy store that keeps, for each of the engine's reads of what
// changed, what the engine handed it and what the read answered.
type changesStore struct {
	*fakeStore

	mu      sync.Mutex
	held    []map[accesstypes.PolicyScope]time.Time
	answers []*policy.Changes
}

func (s *changesStore) ReadPolicyChanges(ctx context.Context, held map[accesstypes.PolicyScope]time.Time) (*policy.Changes, error) {
	changes, err := s.fakeStore.ReadPolicyChanges(ctx, held)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.held = append(s.held, held)
	s.answers = append(s.answers, changes)

	return changes, err
}

// reads answers what the engine handed each read of what changed, and what each answered,
// in order.
func (s *changesStore) reads() ([]map[accesstypes.PolicyScope]time.Time, []*policy.Changes) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.held), slices.Clone(s.answers)
}

// lastAnswer answers what the engine's last read of what changed answered, and fails the
// test where the engine made none.
func (s *changesStore) lastAnswer(t *testing.T) *policy.Changes {
	t.Helper()

	_, answers := s.reads()
	if len(answers) == 0 {
		t.Fatal("the engine never read what changed")
	}

	return answers[len(answers)-1]
}

// readsEmployeesIn asks the engine whether the person reads employees in the tenant.
func readsEmployeesIn(t *testing.T, e *snapshotEngine, user accesstypes.User, domain accesstypes.Domain) bool {
	t.Helper()

	got, err := e.checkUserResources(context.Background(), accesstypes.NewEnvironment(), user, accesstypes.DomainScope(domain), "Read", "employees")
	if err != nil {
		t.Fatalf("checkUserResources() error = %v", err)
	}

	return got[0].granted
}

// giveClerk writes, in the tenant, a custom role Clerk that reads employees and gives it
// to the person.
func giveClerk(t *testing.T, store *fakeStore, domain accesstypes.Domain, user accesstypes.User) {
	t.Helper()

	ctx := context.Background()
	place := accesstypes.DomainPolicyScope(domain)
	for _, err := range []error{
		store.InsertRole(ctx, place, "Clerk", aDescription),
		store.InsertGrant(ctx, place, "Clerk", "Read", "employees", "", ""),
		store.InsertUserRole(ctx, place, user, "Clerk", accesstypes.Period{}, "", nil),
	} {
		if err != nil {
			t.Fatalf("giving Clerk in %s: %v", domain, err)
		}
	}
}

// takeClerk takes the tenant's Clerk role and the person's membership of it: the
// tenant's last rows.
func takeClerk(t *testing.T, store *fakeStore, domain accesstypes.Domain, user accesstypes.User) {
	t.Helper()

	ctx := context.Background()
	place := accesstypes.DomainPolicyScope(domain)
	if err := store.DeleteUserRole(ctx, place, user, "Clerk", nil); err != nil {
		t.Fatalf("DeleteUserRole() error = %v", err)
	}
	if _, err := store.DeleteRole(ctx, place, "Clerk"); err != nil {
		t.Fatalf("DeleteRole() error = %v", err)
	}
}

// Test_snapshotEngine_firstReadIsTheWholeStore pins that the engine's first read of what
// changed asks for the whole store: it holds no changed row yet.
func Test_snapshotEngine_firstReadIsTheWholeStore(t *testing.T) {
	t.Parallel()

	store := &changesStore{fakeStore: engineFakeStore(t)}
	e, _, _ := idleEngine(t, store)
	if !readsEmployeesIn(t, e, "erin", "tenant1") {
		t.Fatal("erin does not read employees in tenant1")
	}

	held, answers := store.reads()
	if len(held) == 0 {
		t.Fatal("the engine never read what changed")
	}
	if held[0] != nil || !answers[0].Whole {
		t.Errorf("the first read was handed %v and answered whole = %v, want nil and the whole store", held[0], answers[0].Whole)
	}
}

// Test_snapshotEngine_reloadReadsThePlaceThatChanged pins that a reload after a write in
// one tenant reads that tenant and no other, answers by it, and keeps the rows of the
// tenant that did not change as they were, not read again.
func Test_snapshotEngine_reloadReadsThePlaceThatChanged(t *testing.T) {
	t.Parallel()

	store := &changesStore{fakeStore: engineFakeStore(t)}
	giveClerk(t, store.fakeStore, "tenant2", "gus")
	e, _, _ := idleEngine(t, store)
	if readsEmployeesIn(t, e, "fay", "tenant1") || !readsEmployeesIn(t, e, "gus", "tenant2") {
		t.Fatal("before the write: fay reads employees in tenant1 or gus does not in tenant2")
	}
	tenant2 := e.peek().source.places[tenant2Policy]

	if err := store.InsertUserRole(context.Background(), tenant1Policy, "fay", "Editor", accesstypes.Period{}, "", nil); err != nil {
		t.Fatalf("InsertUserRole() error = %v", err)
	}
	e.policyChanged()

	if !readsEmployeesIn(t, e, "fay", "tenant1") {
		t.Error("fay does not read employees in tenant1 after her role was given")
	}
	last := store.lastAnswer(t)
	if last.Whole || len(last.Places) != 1 || last.Places[tenant1Policy] == nil {
		t.Errorf("the reload read places %v (whole = %v), want tenant1 alone", slices.Collect(maps.Keys(last.Places)), last.Whole)
	}
	if got := e.peek().source.places[tenant2Policy]; got != tenant2 {
		t.Error("tenant2's rows were replaced: a place that did not change keeps the rows it had")
	}
	if !readsEmployeesIn(t, e, "gus", "tenant2") {
		t.Error("gus no longer reads employees in tenant2")
	}
}

// Test_snapshotEngine_reloadWithNothingChangedKeepsTheSnapshot pins that a reload that finds
// no place changed keeps the snapshot it has and reports nothing again.
func Test_snapshotEngine_reloadWithNothingChangedKeepsTheSnapshot(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := &changesStore{fakeStore: engineFakeStore(t)}
	if err := store.InsertGrant(ctx, tenant1Policy, "Editor", "Read", "widgets", "", "state = "); err != nil {
		t.Fatalf("InsertGrant() error = %v", err)
	}
	e, _, reported := idleEngine(t, store)
	if !readsEmployeesIn(t, e, "erin", "tenant1") {
		t.Fatal("erin does not read employees in tenant1")
	}
	snap := e.peek()
	findings := reported.Load()
	if findings == 0 {
		t.Fatal("the grant the release cannot use was not reported")
	}

	settle(e)

	if e.peek() != snap {
		t.Error("a reload that found nothing changed swapped the snapshot")
	}
	if got := reported.Load(); got != findings {
		t.Errorf("reports after a reload that found nothing changed = %d, want still %d", got, findings)
	}
	if last := store.lastAnswer(t); last.Whole || len(last.Places) != 0 {
		t.Errorf("the reload read places %v (whole = %v), want none", slices.Collect(maps.Keys(last.Places)), last.Whole)
	}
}

// Test_snapshotEngine_lastRowOfAPlaceGone pins that a tenant whose last row went is
// answered as a tenant with no row: the role taken grants nothing, and the engine holds
// nothing of the tenant.
func Test_snapshotEngine_lastRowOfAPlaceGone(t *testing.T) {
	t.Parallel()

	store := &changesStore{fakeStore: engineFakeStore(t)}
	giveClerk(t, store.fakeStore, "tenant2", "gus")
	e, _, _ := idleEngine(t, store)
	if !readsEmployeesIn(t, e, "gus", "tenant2") {
		t.Fatal("gus does not read employees in tenant2")
	}

	takeClerk(t, store.fakeStore, "tenant2", "gus")
	e.policyChanged()

	if readsEmployeesIn(t, e, "gus", "tenant2") {
		t.Error("gus reads employees in tenant2 after his role and the role went")
	}
	if _, ok := e.peek().source.places[tenant2Policy]; ok {
		t.Error("the engine holds rows of tenant2 after its last row went")
	}
}

// Test_snapshotEngine_wholeAnswerReplaces pins a reload after more places changed than are
// read apart: the store is read whole, and every check answers by the store's rows, a
// tenant emptied in the same read among them.
func Test_snapshotEngine_wholeAnswerReplaces(t *testing.T) {
	t.Parallel()

	store := &changesStore{fakeStore: engineFakeStore(t)}
	giveClerk(t, store.fakeStore, "tenant2", "gus")
	e, _, _ := idleEngine(t, store)
	if !readsEmployeesIn(t, e, "gus", "tenant2") {
		t.Fatal("gus does not read employees in tenant2")
	}

	tenants := make([]accesstypes.Domain, 0, policy.PlacesReadApart+1)
	for i := range policy.PlacesReadApart + 1 {
		tenants = append(tenants, accesstypes.Domain(fmt.Sprintf("tenant-%02d", i)))
		giveClerk(t, store.fakeStore, tenants[i], "hal")
	}
	takeClerk(t, store.fakeStore, "tenant2", "gus")
	e.policyChanged()

	for _, tenant := range tenants {
		if !readsEmployeesIn(t, e, "hal", tenant) {
			t.Errorf("hal does not read employees in %s", tenant)
		}
	}
	if readsEmployeesIn(t, e, "gus", "tenant2") {
		t.Error("gus reads employees in tenant2 after tenant2 was emptied")
	}
	if !readsEmployeesIn(t, e, "erin", "tenant1") {
		t.Error("erin no longer reads employees in tenant1")
	}
	if last := store.lastAnswer(t); !last.Whole {
		t.Errorf("the reload after %d places changed read places apart, want the whole store", len(tenants)+1)
	}
	if _, ok := e.peek().source.places[tenant2Policy]; ok {
		t.Error("the engine holds rows of tenant2 after a whole read found none")
	}
}

// Test_snapshotEngine_reloadCompilesThePlaceThatChanged pins that a reload after a role
// given in one tenant compiles that tenant alone, so another tenant's compiled part is the
// one it was; and that a role given in every tenant, which compiles everything, reaches
// every tenant, one with no rows of its own among them.
func Test_snapshotEngine_reloadCompilesThePlaceThatChanged(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := &changesStore{fakeStore: engineFakeStore(t)}
	giveClerk(t, store.fakeStore, "tenant2", "gus")
	e, _, _ := idleEngine(t, store)
	if !readsEmployeesIn(t, e, "gus", "tenant2") {
		t.Fatal("gus does not read employees in tenant2")
	}
	tenant2 := e.peek().domains["tenant2"]

	if err := store.InsertUserRole(ctx, tenant1Policy, "fay", "Editor", accesstypes.Period{}, "", nil); err != nil {
		t.Fatalf("InsertUserRole() error = %v", err)
	}
	e.policyChanged()
	if !readsEmployeesIn(t, e, "fay", "tenant1") {
		t.Fatal("fay does not read employees in tenant1 after her role was given")
	}
	if e.peek().domains["tenant2"] != tenant2 {
		t.Error("tenant2 was compiled again after a role was given in tenant1 alone")
	}

	every := accesstypes.EveryDomainPolicyScope()
	for _, err := range []error{
		store.InsertRole(ctx, every, "Roamer", aDescription),
		store.InsertGrant(ctx, every, "Roamer", "Read", "employees", "", ""),
		store.InsertUserRole(ctx, every, "hal", "Roamer", accesstypes.Period{}, "", nil),
	} {
		if err != nil {
			t.Fatalf("giving Roamer in every tenant: %v", err)
		}
	}
	e.policyChanged()
	for _, tenant := range []accesstypes.Domain{"tenant1", "tenant2", "tenant9"} {
		if !readsEmployeesIn(t, e, "hal", tenant) {
			t.Errorf("hal does not read employees in %s after Roamer was given him in every tenant", tenant)
		}
	}
}
