package live

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	perrors "github.com/go-playground/errors/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/resource"
)

// TestFake_Unregister pins that the fake takes back one subscription, found by its id
// whatever expiry it is handed with, and leaves every other one, the same tab's, the
// same row's in another tab, and the same row of the same tab read in another domain
// among them; that taking back one the fake does not hold is no failure; and that Err
// is the answer and deletes nothing.
func TestFake_Unregister(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	first := Subscription{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Key: "s1", Domain: "anvil", Expiry: at}
	others := []Subscription{
		{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Key: "s2", Expiry: at},
		{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Domain: "anvil", Expiry: at},
		{Principal: "crew|dispatcher", Tab: "tab-2", Resource: "Ships", Key: "s1", Expiry: at},
		{Principal: "crew|bosun", Tab: "tab-1", Resource: "Ships", Key: "s1", Expiry: at},
		{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Key: "s1", Domain: "bastion", Expiry: at},
	}
	// handed is the first subscription as a read hands it back: with another expiry,
	// which is not part of its id. Its domain is: the row read in bastion stays.
	handed := first
	handed.Expiry = at.Add(time.Hour)

	tests := []struct {
		name    string
		err     error
		times   int
		wantErr error
		want    []Subscription
	}{
		{
			name:  "the one subscription goes and the other five stay, the row read in bastion among them",
			times: 1,
			want:  others,
		},
		{
			name:  "a second take-back of the same one answers nil and changes nothing",
			times: 2,
			want:  others,
		},
		{
			name:    "with Err set it answers Err and deletes nothing",
			err:     errors.New("the record is out of reach"),
			times:   1,
			wantErr: errors.New("the record is out of reach"),
			want:    append([]Subscription{first}, others...),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fake := NewFake()
			if err := fake.Register(t.Context(), append([]Subscription{first}, others...)); err != nil {
				t.Fatalf("Register() error = %v", err)
			}
			fake.Err = tt.err
			for range tt.times {
				err := fake.Unregister(t.Context(), &handed)
				if (tt.wantErr == nil) != (err == nil) || (err != nil && err.Error() != tt.wantErr.Error()) {
					t.Fatalf("Unregister() error = %v, want %v", err, tt.wantErr)
				}
			}

			want := append([]Subscription(nil), tt.want...)
			sortSubscriptions(want)
			if diff := cmp.Diff(want, fake.Subscriptions()); diff != "" {
				t.Errorf("Subscriptions() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// unregisterRecorded is the Fake keeping each subscription Unregister was handed and the
// context it was handed under, and refusing a call whose context has ended, as a
// backend's client refuses one.
type unregisterRecorded struct {
	*Fake

	mu   sync.Mutex
	subs []Subscription
	ctxs []context.Context
}

func (u *unregisterRecorded) Unregister(ctx context.Context, sub *Subscription) error {
	u.mu.Lock()
	u.subs = append(u.subs, *sub)
	u.ctxs = append(u.ctxs, ctx)
	u.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("the call was made under a context that has ended: %w", err)
	}

	return u.Fake.Unregister(ctx, sub)
}

// calls returns each subscription Unregister was handed, in the order of the calls.
func (u *unregisterRecorded) calls() []Subscription {
	u.mu.Lock()
	defer u.mu.Unlock()

	return slices.Clone(u.subs)
}

// contexts returns the context of each Unregister call.
func (u *unregisterRecorded) contexts() []context.Context {
	u.mu.Lock()
	defer u.mu.Unlock()

	return slices.Clone(u.ctxs)
}

// liveRequest makes a permitted live request through Subscribe for the person behind ctx
// in the tab, as a generated handler does before its query, with the names it shows read
// from sources, and answers what Subscribe answered and the answer, which the handler
// has not written yet.
func liveRequest(t *testing.T, ctx context.Context, svc Service, tab string, sub *Subscription, sources ...resource.NameSource) (Registration, *httptest.ResponseRecorder) {
	t.Helper()

	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/ships", http.NoBody)
	req.Header.Set(SubscribeHeader, tab)
	w := httptest.NewRecorder()

	return Subscribe(ctx, w, req, svc, namedQuery{gate: permit, sources: sources}, sub), w
}

// TestSubscribe_registration pins what Subscribe answers: a permitted read with the header
// answers the registration of its row, which NotThere takes back, and every request that
// registered nothing answers a registration whose NotThere asks the record nothing and
// leaves the answer's headers alone. A request whose write the record answered as failed
// is not one of those: the record may hold the row all the same, so its NotThere still
// asks the record to take the row back.
func TestSubscribe_registration(t *testing.T) {
	t.Parallel()

	squadrons := resource.NameSource{Resource: "Squadrons", Field: "name", Domain: "anvil"}
	tests := []struct {
		name      string
		ctx       func(ctx context.Context) context.Context
		header    string
		gate      gateFunc
		recordErr error
		wantTaken bool
		wantAsked bool
	}{
		{
			name:      "a permitted read with the header: its registration takes the row back",
			header:    "tab-1",
			gate:      permit,
			wantTaken: true,
		},
		{
			name: "a request without the header registered nothing",
			gate: permit,
		},
		{
			name:   "a refused request registered nothing",
			header: "tab-1",
			gate:   refuse,
		},
		{
			name:   "a gate that failed registered nothing",
			header: "tab-1",
			gate:   failing,
		},
		{
			name: "a principal id over the uid limit registered nothing",
			ctx: func(ctx context.Context) context.Context {
				return withSession(ctx, crewAuth, longName(MaxPrincipalIDLength+1))
			},
			header: "tab-1",
			gate:   permit,
		},
		{
			name: "a request no auth was bound to registered nothing",
			ctx: func(ctx context.Context) context.Context {
				return withUser(ctx, "dispatcher")
			},
			header: "tab-1",
			gate:   permit,
		},
		{
			name:      "a record that did not take the write is still asked to take the row back: it may hold the row all the same",
			header:    "tab-1",
			gate:      permit,
			recordErr: errors.New("record down"),
			wantAsked: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc := &unregisterRecorded{Fake: NewFake()}
			svc.Err = tt.recordErr
			ctx := withSession(t.Context(), crewAuth, "dispatcher")
			if tt.ctx != nil {
				ctx = tt.ctx(t.Context())
			}
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/ships/s1", http.NoBody)
			if tt.header != "" {
				req.Header.Set(SubscribeHeader, tt.header)
			}
			w := httptest.NewRecorder()

			registration := Subscribe(ctx, w, req, svc, namedQuery{gate: tt.gate, sources: []resource.NameSource{squadrons}}, RowSubscription("Ships", "anvil", "s1"))
			if !tt.wantTaken && !tt.wantAsked {
				// A header the answer carries, to show a registration of nothing leaves it.
				w.Header().Set(NamesHeader, "left alone")
			}
			before := w.Header().Clone()
			registration.NotThere(ctx, w)
			svc.Err = nil

			if tt.wantAsked {
				if calls := svc.calls(); len(calls) != 1 || calls[0].Key != "s1" {
					t.Errorf("Unregister() calls = %+v, want the row alone: the record may hold what it answered as failed", calls)
				}

				return
			}
			if !tt.wantTaken {
				if calls := svc.calls(); len(calls) != 0 {
					t.Errorf("Unregister() calls = %+v, want none: the request registered nothing", calls)
				}
				if diff := cmp.Diff(before, w.Header()); diff != "" {
					t.Errorf("the answer's headers changed (-before +after):\n%s", diff)
				}

				return
			}
			if names := namesOn(t, before); names == nil {
				t.Fatalf("%s was not on the answer before NotThere, want the names the read registered", NamesHeader)
			}
			ignoreExpiry := cmpopts.IgnoreFields(Subscription{}, "Expiry")
			row := Subscription{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Key: "s1", Domain: "anvil"}
			if diff := cmp.Diff([]Subscription{row}, svc.calls(), ignoreExpiry); diff != "" {
				t.Errorf("Unregister() calls mismatch (-want +got):\n%s", diff)
			}
			left := []Subscription{{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Squadrons", Domain: "anvil"}}
			if diff := cmp.Diff(left, svc.Subscriptions(), ignoreExpiry); diff != "" {
				t.Errorf("Subscriptions() mismatch (-want +got):\n%s", diff)
			}
			if names := namesOn(t, w.Header()); names != nil {
				t.Errorf("%s = %+v, want none: the row's registration was taken back", NamesHeader, names)
			}
		})
	}
}

// TestRegistration_NotThere pins what taking back a read's registration deletes: that
// tab's subscription to the row, and nothing else. The same row read in the person's
// other tab and by another person, the list the tab holds for another page, and the
// lists each read registered beside its row stay; the record no longer counts the tab
// among the row's subscribers, which is what decides who is told (a change set is the
// person's, not the tab's); and the answer of that read alone names no lists.
func TestRegistration_NotThere(t *testing.T) {
	t.Parallel()

	fake := NewFake()
	dispatcher := withSession(t.Context(), crewAuth, "dispatcher")
	bosun := withSession(t.Context(), crewAuth, "bosun")
	squadrons := resource.NameSource{Resource: "Squadrons", Field: "name", Domain: "anvil"}

	liveRequest(t, dispatcher, fake, "tab-1", ListSubscription("Ships", "anvil"))
	first, firstAnswer := liveRequest(t, dispatcher, fake, "tab-1", RowSubscription("Ships", "anvil", "s1"), squadrons)
	_, otherTabAnswer := liveRequest(t, dispatcher, fake, "tab-2", RowSubscription("Ships", "anvil", "s1"), squadrons)
	_, bosunAnswer := liveRequest(t, bosun, fake, "tab-1", RowSubscription("Ships", "anvil", "s1"), squadrons)

	first.NotThere(dispatcher, firstAnswer)

	ignoreExpiry := cmpopts.IgnoreFields(Subscription{}, "Expiry")
	want := []Subscription{
		{Principal: "crew|bosun", Tab: "tab-1", Resource: "Ships", Key: "s1", Domain: "anvil"},
		{Principal: "crew|bosun", Tab: "tab-1", Resource: "Squadrons", Domain: "anvil"},
		{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Domain: "anvil"},
		{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Squadrons", Domain: "anvil"},
		{Principal: "crew|dispatcher", Tab: "tab-2", Resource: "Ships", Key: "s1", Domain: "anvil"},
		{Principal: "crew|dispatcher", Tab: "tab-2", Resource: "Squadrons", Domain: "anvil"},
	}
	sortSubscriptions(want)
	if diff := cmp.Diff(want, fake.Subscriptions(), ignoreExpiry); diff != "" {
		t.Errorf("Subscriptions() mismatch (-want +got):\n%s", diff)
	}

	told, err := fake.SubscribersOfRow(t.Context(), "Ships", "s1")
	if err != nil {
		t.Fatalf("SubscribersOfRow() error = %v", err)
	}
	sortSubscriptions(told)
	wantTold := []Subscription{
		{Principal: "crew|bosun", Tab: "tab-1", Resource: "Ships", Key: "s1"},
		{Principal: "crew|dispatcher", Tab: "tab-2", Resource: "Ships", Key: "s1"},
	}
	if diff := cmp.Diff(wantTold, told, ignoreExpiry); diff != "" {
		t.Errorf("SubscribersOfRow() mismatch (-want +got):\n%s", diff)
	}

	if names := namesOn(t, firstAnswer.Header()); names != nil {
		t.Errorf("the first read's %s = %+v, want none", NamesHeader, names)
	}
	wantNames := &Names{
		Of:    SubscriptionRequest{Resource: "Ships", Key: "s1", Domain: "anvil"},
		Names: []SubscriptionRequest{{Resource: "Squadrons", Domain: "anvil", NameField: "name"}},
	}
	for who, answer := range map[string]*httptest.ResponseRecorder{"the other tab's": otherTabAnswer, "the bosun's": bosunAnswer} {
		if diff := cmp.Diff(wantNames, namesOn(t, answer.Header())); diff != "" {
			t.Errorf("%s answer's %s mismatch (-want +got):\n%s", who, NamesHeader, diff)
		}
	}
}

// TestRegistration_NotThere_otherTenant pins that taking back a read's registration
// deletes the row read in that tenant alone: one tab reads the same row through anvil's
// route and through bastion's, and the read that did not answer it takes back its own
// tenant's subscription and leaves the other's, so the record still counts the tab among
// the row's subscribers.
func TestRegistration_NotThere_otherTenant(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		taken accesstypes.Domain
		kept  accesstypes.Domain
	}{
		{name: "bastion's is taken back: the row read in anvil stays", taken: "bastion", kept: "anvil"},
		{name: "anvil's is taken back: the row read in bastion stays", taken: "anvil", kept: "bastion"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fake := NewFake()
			ctx := withSession(t.Context(), crewAuth, "dispatcher")
			reads := map[accesstypes.Domain]Registration{}
			answers := map[accesstypes.Domain]*httptest.ResponseRecorder{}
			for _, domain := range []accesstypes.Domain{"anvil", "bastion"} {
				reads[domain], answers[domain] = liveRequest(t, ctx, fake, "tab-1", RowSubscription("Ships", domain, "s1"))
			}

			reads[tt.taken].NotThere(ctx, answers[tt.taken])

			ignoreExpiry := cmpopts.IgnoreFields(Subscription{}, "Expiry")
			want := []Subscription{{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Key: "s1", Domain: tt.kept}}
			if diff := cmp.Diff(want, fake.Subscriptions(), ignoreExpiry); diff != "" {
				t.Errorf("Subscriptions() mismatch (-want +got):\n%s", diff)
			}
			told, err := fake.SubscribersOfRow(t.Context(), "Ships", "s1")
			if err != nil {
				t.Fatalf("SubscribersOfRow() error = %v", err)
			}
			wantTold := []Subscription{{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Key: "s1"}}
			if diff := cmp.Diff(wantTold, told, ignoreExpiry); diff != "" {
				t.Errorf("SubscribersOfRow() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestRegistration_NotThere_list pins that a list is never "not there": NotThere on a
// list's registration asks the record nothing and leaves the names on its answer.
func TestRegistration_NotThere_list(t *testing.T) {
	t.Parallel()

	svc := &unregisterRecorded{Fake: NewFake()}
	ctx := withSession(t.Context(), crewAuth, "dispatcher")
	registration, answer := liveRequest(t, ctx, svc, "tab-1", ListSubscription("Ships", "anvil"), resource.NameSource{Resource: "Squadrons", Field: "name", Domain: "anvil"})

	registration.NotThere(ctx, answer)

	if calls := svc.calls(); len(calls) != 0 {
		t.Errorf("Unregister() calls = %+v, want none: a list is never not there", calls)
	}
	if names := namesOn(t, answer.Header()); names == nil {
		t.Errorf("%s is gone, want the list's names left on the answer", NamesHeader)
	}
	if subs := svc.Subscriptions(); len(subs) != 2 {
		t.Errorf("Subscriptions() = %+v, want the list and its names' list", subs)
	}
}

// TestRegistration_NotThere_requestEnded pins that the take-back does not end with the
// request: with the request's context canceled before NotThere, as a tab that hangs up
// as it is answered leaves it, the record is still asked, under a context that has not
// ended and that ends no later than RecordTimeout from the call.
func TestRegistration_NotThere_requestEnded(t *testing.T) {
	t.Parallel()

	svc := &unregisterRecorded{Fake: NewFake()}
	request, endRequest := context.WithCancel(withSession(t.Context(), crewAuth, "dispatcher"))
	registration, answer := liveRequest(t, request, svc, "tab-1", RowSubscription("Ships", "anvil", "s1"))
	endRequest()

	asked := time.Now()
	registration.NotThere(request, answer)

	calls := svc.contexts()
	if len(calls) != 1 {
		t.Fatalf("Unregister() calls = %d, want one", len(calls))
	}
	if subs := svc.Subscriptions(); len(subs) != 0 {
		t.Errorf("Subscriptions() = %+v, want none: the record was asked under a context that had ended", subs)
	}
	deadline, ok := calls[0].Deadline()
	if !ok || deadline.Before(asked.Add(RecordTimeout)) || deadline.After(time.Now().Add(RecordTimeout)) {
		t.Errorf("Unregister() ran under a deadline of %v (set: %v), want the handler's own limit of %s from the call", deadline, ok, RecordTimeout)
	}
}

// TestRegistration_NotThere_failureIsLogged pins a record that fails to take the row
// back: NotThere returns, and the failure is logged with the resource, the tab and the
// error.
func TestRegistration_NotThere_failureIsLogged(t *testing.T) { //nolint:paralleltest // it takes the standard log, as a parallel test of the package does: run before the parallel tests, it alone writes there
	logged := takeStandardLog(t)
	fake := NewFake()
	ctx := withSession(t.Context(), crewAuth, "dispatcher")
	registration, answer := liveRequest(t, ctx, fake, "tab-failed", RowSubscription("Ships", "anvil", "s1"))
	fake.Err = errors.New("record down")

	registration.NotThere(ctx, answer)

	want := "live: taking back the Ships subscription of tab tab-failed, whose read did not answer the row, failed; it stays until it expires or the tab leaves: record down"
	if !strings.Contains(logged.String(), want) {
		t.Errorf("the log =\n%s\nwant it to say:\n%s", logged.String(), want)
	}
}

// TestRegistration_ReadFailed pins that every failed read takes the registration back:
// the read did not answer the row, whatever the failure was, so the record keeps no
// subscription to it.
func TestRegistration_ReadFailed(t *testing.T) {
	t.Parallel()

	notFound := httpio.NewNotFoundMessage("This ship does not exist.")
	tests := []struct {
		name string
		err  error
	}{
		{
			name: "a 404 takes it back",
			err:  notFound,
		},
		{
			name: "a 404 wrapped twice takes it back",
			err:  perrors.Wrap(perrors.Wrap(notFound, "Reader[Ships].Read()"), "QuerySet.Read()"),
		},
		{
			name: "a 403 takes it back",
			err:  httpio.NewForbiddenMessage("You may not see this ship."),
		},
		{
			name: "a 400 takes it back",
			err:  httpio.NewBadRequestMessage("The ship's id is not one."),
		},
		{
			name: "a plain failure takes it back",
			err:  errors.New("the database is down"),
		},
		{
			name: "a canceled context's error takes it back",
			err:  perrors.Wrap(context.Canceled, "Reader[Ships].Read()"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc := &unregisterRecorded{Fake: NewFake()}
			ctx := withSession(t.Context(), crewAuth, "dispatcher")
			registration, answer := liveRequest(t, ctx, svc, "tab-1", RowSubscription("Ships", "anvil", "s1"))

			registration.ReadFailed(ctx, answer, tt.err)

			if subs := svc.Subscriptions(); len(subs) != 0 {
				t.Errorf("the record holds %+v, want nothing: the read did not answer the row", subs)
			}
		})
	}
}

// TestFake_Renew_rows pins that a renewal extends a row's subscription and never makes
// one: a held row is extended, an expired one still in the record among them; a row never
// registered, and one registered and then taken back, are refused with ErrNotRegistered
// and written nowhere; a list is written whether or not the record held it.
func TestFake_Renew_rows(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	held := Subscription{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Key: "s1", Expiry: at}
	expired := Subscription{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Key: "s2", Expiry: at.Add(-time.Hour)}
	taken := Subscription{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Key: "s3", Expiry: at}
	never := Subscription{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Key: "s4", Expiry: at}
	list := Subscription{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Domain: "anvil", Expiry: at}

	fake := NewFake()
	if err := fake.Register(t.Context(), []Subscription{held, expired, taken}); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if err := fake.Unregister(t.Context(), &taken); err != nil {
		t.Fatalf("Unregister() error = %v", err)
	}
	renewed := at.Add(SubscriptionTTL)
	subs := []Subscription{held, never, taken, list, expired}
	for i := range subs {
		subs[i].Expiry = renewed
	}

	refused, err := fake.Renew(t.Context(), subs)
	if err != nil {
		t.Fatalf("Renew() error = %v", err)
	}
	refusedKeys := make([]string, 0, len(refused))
	for i := range refused {
		if !errors.Is(refused[i].Err, ErrNotRegistered) {
			t.Errorf("Renew() refused %s with %v, want ErrNotRegistered", refused[i].Subscription.Key, refused[i].Err)
		}
		refusedKeys = append(refusedKeys, refused[i].Subscription.Key)
	}
	if diff := cmp.Diff([]string{"s4", "s3"}, refusedKeys); diff != "" {
		t.Errorf("Renew() refused mismatch (-want +got):\n%s", diff)
	}
	want := []Subscription{
		{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Key: "s1", Expiry: renewed},
		{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Key: "s2", Expiry: renewed},
		{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Domain: "anvil", Expiry: renewed},
	}
	sortSubscriptions(want)
	if diff := cmp.Diff(want, fake.Subscriptions()); diff != "" {
		t.Errorf("Subscriptions() mismatch (-want +got):\n%s", diff)
	}
}

// TestFake_Renew_rowUnderAnotherTenant pins that the fake extends a row only under the
// domain it was read in: a renewal of the row under another domain, or under none, is
// refused with ErrNotRegistered and leaves the row as it was, and a renewal under the
// domain it was read in extends it.
func TestFake_Renew_rowUnderAnotherTenant(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	renewed := at.Add(SubscriptionTTL)
	held := Subscription{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Key: "s1", Domain: "anvil", Expiry: at}

	fake := NewFake()
	if err := fake.Register(t.Context(), []Subscription{held}); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	steps := []struct {
		name        string
		domain      accesstypes.Domain
		wantRefused bool
		wantExpiry  time.Time
	}{
		{name: "under bastion", domain: "bastion", wantRefused: true, wantExpiry: at},
		{name: "under no domain", domain: "", wantRefused: true, wantExpiry: at},
		{name: "under anvil, where it was read", domain: "anvil", wantExpiry: renewed},
	}
	for _, step := range steps {
		renewal := held
		renewal.Domain = step.domain
		renewal.Expiry = renewed

		refused, err := fake.Renew(t.Context(), []Subscription{renewal})
		if err != nil {
			t.Fatalf("Renew() %s error = %v", step.name, err)
		}
		var wantRefused []Refusal
		if step.wantRefused {
			wantRefused = []Refusal{{Subscription: renewal, Err: ErrNotRegistered}}
		}
		if diff := cmp.Diff(wantRefused, refused, cmpopts.EquateErrors()); diff != "" {
			t.Errorf("Renew() %s refused mismatch (-want +got):\n%s", step.name, diff)
		}
		want := held
		want.Expiry = step.wantExpiry
		if diff := cmp.Diff([]Subscription{want}, fake.Subscriptions()); diff != "" {
			t.Errorf("Subscriptions() after the renewal %s mismatch (-want +got):\n%s", step.name, diff)
		}
	}
}

// TestRenewHandler_notRegisteredLogsNothing pins that a row the record does not hold is
// dropped from a renewal with nothing logged: it is the ordinary answer for a row whose
// read was answered that it is not there, whose tab left, or whose subscription ran out.
func TestRenewHandler_notRegisteredLogsNothing(t *testing.T) { //nolint:paralleltest // it takes the standard log, as a parallel test of the package does: run before the parallel tests, it alone writes there
	logged := takeStandardLog(t)
	fake := NewFake()
	handler := RenewHandler(fake, permissionsFor(&grantTable{decisions: digest}))
	body := `{"tab":"tab-quiet","subscriptions":[{"resource":"Ships","domain":"anvil"},{"resource":"Ships","key":"s1","domain":"anvil"}]}`
	req := httptest.NewRequestWithContext(withSession(t.Context(), crewAuth, "dispatcher"), http.MethodPost, "/api/live/renew", strings.NewReader(body))
	rr := httptest.NewRecorder()

	handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rr.Code, rr.Body.String())
	}
	if strings.Contains(logged.String(), "tab-quiet") {
		t.Errorf("the log =\n%s\nwant no line for tab-quiet: a row the record does not hold is dropped quietly", logged.String())
	}
}
