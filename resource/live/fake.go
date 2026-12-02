package live

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/impulseframework/impulse/accesstypes"
)

// Fake is an in-memory Service for tests: the record is a map, a publish keeps the
// documents Fanout produced per principal with the fake's clock as their timestamp and
// the write's id, the identity answers a recognizable payload and remembers what it
// revoked, and a
// signal runs the kind's subscriptions synchronously and is remembered. Every method
// fails with Err when it is set, so a caller's logged-failure path can be driven. It is
// safe for concurrent use.
type Fake struct {
	// Now is the fake's clock, time.Now by default.
	Now func() time.Time
	// Err, when set, is every method's answer.
	Err error

	mu               sync.Mutex
	subs             map[string]Subscription
	changes          map[string][]FakeChange
	revoked          []string
	lookups          int
	publishs         []FakePublish
	signals          []Kind
	subscriptions    map[Kind]map[int]func()
	nextSubscription int
}

// FakeChange is one change document the fake holds, with the fake's timestamp, the id
// the document was written under, and the id of the write that published it last.
type FakeChange struct {
	ChangeDocument
	ID    string
	At    time.Time
	Write string
}

// FakePublish is one Publish call the fake received.
type FakePublish struct {
	Domain accesstypes.Domain
	Writes Writes
}

// What the fake's Token answers: an emulator-shaped payload.
const (
	fakeProject  = "fake-project"
	fakeDatabase = "(default)"
	fakeEmulator = "fake:0"
)

// NewFake returns an empty fake on the wall clock.
func NewFake() *Fake {
	return &Fake{
		Now:           time.Now,
		subs:          make(map[string]Subscription),
		changes:       make(map[string][]FakeChange),
		subscriptions: make(map[Kind]map[int]func()),
	}
}

var _ Service = (*Fake)(nil)

// Register writes the subscriptions.
func (f *Fake) Register(_ context.Context, subs []Subscription) error {
	if f.Err != nil {
		return f.Err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, sub := range subs {
		sub = sub.Normalized()
		f.subs[sub.ID()] = sub
	}

	return nil
}

// Renew writes the lists, as Register does, and extends each row the fake holds,
// expired or not: a row it does not hold is refused with ErrNotRegistered and written
// nowhere.
func (f *Fake) Renew(_ context.Context, subs []Subscription) ([]Refusal, error) {
	if f.Err != nil {
		return nil, f.Err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var refused []Refusal
	for _, sub := range subs {
		sub = sub.Normalized()
		if _, held := f.subs[sub.ID()]; sub.IsRow() && !held {
			refused = append(refused, Refusal{Subscription: sub, Err: ErrNotRegistered})

			continue
		}
		f.subs[sub.ID()] = sub
	}

	return refused, nil
}

// Unsubscribe deletes the tab's subscriptions.
func (f *Fake) Unsubscribe(_ context.Context, principal, tab string) error {
	if f.Err != nil {
		return f.Err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, sub := range f.subs {
		if sub.Principal == principal && sub.Tab == tab {
			delete(f.subs, id)
		}
	}

	return nil
}

// UnsubscribeAll deletes the principal's subscriptions.
func (f *Fake) UnsubscribeAll(_ context.Context, principal string) error {
	if f.Err != nil {
		return f.Err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, sub := range f.subs {
		if sub.Principal == principal {
			delete(f.subs, id)
		}
	}

	return nil
}

// Unregister deletes the one subscription and leaves the others.
func (f *Fake) Unregister(_ context.Context, sub Subscription) error { //nolint:gocritic // hugeParam: the record's methods take subscriptions by value, as Register and Renew do, and Unregister is the one the read hands back
	if f.Err != nil {
		return f.Err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.subs, sub.ID())

	return nil
}

// SubscribersOfRow lists the live subscriptions to the row.
func (f *Fake) SubscribersOfRow(_ context.Context, res accesstypes.Resource, key string) ([]Subscription, error) {
	return f.lookup(func(sub Subscription) bool {
		return sub.Resource == res && sub.Key == key
	})
}

// SubscribersOfList lists the live subscriptions to the resource's list in the domain:
// the ones whose set of tenants holds it, each as that tenant's list.
func (f *Fake) SubscribersOfList(_ context.Context, res accesstypes.Resource, domain accesstypes.Domain) ([]Subscription, error) {
	return f.lookup(func(sub Subscription) bool {
		return sub.Resource == res && !sub.IsRow() && sub.Domain == domain
	})
}

// SubscribersOfResource lists every live subscription to the resource, a list once for
// each tenant of its set.
func (f *Fake) SubscribersOfResource(_ context.Context, res accesstypes.Resource) ([]Subscription, error) {
	return f.lookup(func(sub Subscription) bool {
		return sub.Resource == res
	})
}

// lookup answers one record query, counting it, over the live subscriptions in a stable
// order: each as the publisher is answered, once for each tenant of its set
// (Subscription.PerTenant).
func (f *Fake) lookup(match func(Subscription) bool) ([]Subscription, error) {
	if f.Err != nil {
		return nil, f.Err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookups++
	var found []Subscription
	for _, held := range f.subs {
		for _, sub := range held.PerTenant() {
			if match(sub) {
				found = append(found, sub)
			}
		}
	}
	sortSubscriptions(found)

	return Live(found, f.Now()), nil
}

// Publish fans the changes out and keeps the documents per principal, coalescing by id
// within the fake's current second as the Firestore implementation does: the later
// write's deleted flag, timestamp and id replace the earlier one's.
func (f *Fake) Publish(ctx context.Context, domain accesstypes.Domain, writes Writes) (Changes, error) {
	if f.Err != nil {
		return nil, f.Err
	}
	f.mu.Lock()
	f.publishs = append(f.publishs, FakePublish{Domain: domain, Writes: writes})
	f.mu.Unlock()

	changes, err := Fanout(ctx, f, domain, writes)
	if err != nil {
		return nil, err
	}

	now := f.Now()
	f.mu.Lock()
	defer f.mu.Unlock()
	for principal, docs := range changes {
		for _, doc := range docs {
			id := doc.ID(now.Unix())
			held := f.changes[principal]
			at := slices.IndexFunc(held, func(c FakeChange) bool {
				return c.ID == id
			})
			if at >= 0 {
				held[at].Deleted = doc.Deleted
				held[at].At = now
				held[at].Write = writes.ID

				continue
			}
			f.changes[principal] = append(held, FakeChange{ChangeDocument: doc, ID: id, At: now, Write: writes.ID})
		}
	}

	return changes, nil
}

// Token answers an emulator-shaped payload for uid.
func (f *Fake) Token(_ context.Context, uid string) (*TokenPayload, error) {
	if f.Err != nil {
		return nil, f.Err
	}

	return &TokenPayload{UID: uid, Project: fakeProject, Database: fakeDatabase, Emulator: fakeEmulator}, nil
}

// Revoke remembers uid.
func (f *Fake) Revoke(_ context.Context, uid string) error {
	if f.Err != nil {
		return f.Err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked = append(f.revoked, uid)

	return nil
}

// Signal remembers the kind and runs every subscription to it, synchronously and in
// subscription order, so a test sees the signal's effect when Signal returns. Nothing
// coalesces: the fake has no write in flight.
func (f *Fake) Signal(_ context.Context, kind Kind) error {
	if f.Err != nil {
		return f.Err
	}
	f.mu.Lock()
	f.signals = append(f.signals, kind)
	ids := make([]int, 0, len(f.subscriptions[kind]))
	for id := range f.subscriptions[kind] {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	wake := make([]func(), 0, len(ids))
	for _, id := range ids {
		wake = append(wake, f.subscriptions[kind][id])
	}
	f.mu.Unlock()

	for _, onSignal := range wake {
		onSignal()
	}

	return nil
}

// Subscribe registers onSignal to the kind until stop is called.
func (f *Fake) Subscribe(kind Kind, onSignal func()) (func(), error) {
	if f.Err != nil {
		return nil, f.Err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.nextSubscription
	f.nextSubscription++
	if f.subscriptions[kind] == nil {
		f.subscriptions[kind] = make(map[int]func())
	}
	f.subscriptions[kind][id] = onSignal

	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.subscriptions[kind], id)
	}, nil
}

// Signals returns the kinds signaled so far, in order.
func (f *Fake) Signals() []Kind {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.signals)
}

// Subscribers returns how many subscriptions the kind has.
func (f *Fake) Subscribers(kind Kind) int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.subscriptions[kind])
}

// Subscriptions returns every subscription the fake holds, expired ones included, in a
// stable order.
func (f *Fake) Subscriptions() []Subscription {
	f.mu.Lock()
	defer f.mu.Unlock()
	subs := make([]Subscription, 0, len(f.subs))
	for _, sub := range f.subs {
		subs = append(subs, sub)
	}
	sortSubscriptions(subs)

	return subs
}

// Changes returns the principal's change set in writing order.
func (f *Fake) Changes(principal string) []FakeChange {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.changes[principal])
}

// Revoked returns the uids revoked so far.
func (f *Fake) Revoked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.revoked)
}

// Lookups returns how many record queries the fake answered.
func (f *Fake) Lookups() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.lookups
}

// Publishes returns the Publish calls received so far.
func (f *Fake) Publishes() []FakePublish {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.publishs)
}

// sortSubscriptions orders subscriptions by principal, tab, resource, key and domain.
func sortSubscriptions(subs []Subscription) {
	slices.SortFunc(subs, func(a, b Subscription) int {
		return strings.Compare(
			a.Principal+"|"+a.Tab+"|"+string(a.Resource)+"|"+a.Key+"|"+string(a.Domain),
			b.Principal+"|"+b.Tab+"|"+string(b.Resource)+"|"+b.Key+"|"+string(b.Domain),
		)
	})
}
