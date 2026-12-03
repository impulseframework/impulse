package live

import (
	"context"
	"net/http"

	"github.com/impulseframework/impulse/logger"
)

// Registration is what Subscribe answers: the request's own subscription as the record
// was handed it, so the handler can take it back. The zero Registration is a request
// that registered nothing, whose methods do nothing. The generated read handlers keep
// it: a live row is registered before the read runs, and a read that does not answer
// the row, because the row is not there for the caller (no such row exists, or the
// caller may not see it) or because the read was refused or failed, takes the
// registration back, so the tab is not told of a row it was never shown.
type Registration struct {
	svc        Service
	registered *Subscription
}

// NotThere takes a row's registration back: the read answered that the row is not there
// for the caller. The row's subscription is deleted from the record
// (SubscriptionRecord.Unregister), one delete that leaves the tab's other subscriptions
// as they are, the same row read in another domain among them, and NamesHeader is taken
// off the answer, which the handler has not written yet. The lists registered beside the
// row stay until they expire: the tab may hold them for another page. The delete is
// bounded by RecordTimeout and does not end with the request, so a tab that hangs up as
// it is answered keeps nothing; a failure is logged and the request is answered either
// way. A request that registered nothing, and a list's registration, are left alone.
func (g Registration) NotThere(ctx context.Context, w http.ResponseWriter) {
	if g.registered == nil || !g.registered.IsRow() {
		return
	}
	w.Header().Del(NamesHeader)
	// The request's values stay (its log, its trace, its session); its end does not
	// reach the record.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), RecordTimeout)
	defer cancel()
	if err := g.svc.Unregister(ctx, g.registered); err != nil {
		logger.FromCtx(ctx).Errorf("live: taking back the %s subscription of tab %s, whose read did not answer the row, failed; it stays until it expires or the tab leaves: %v", g.registered.Resource, g.registered.Tab, err)
	}
}

// ReadFailed is what a read handler calls with the error its read failed with: the read
// did not answer the row, so the registration is taken back (NotThere), whatever the
// failure was. A read that is refused past the gate (a field the caller may not read),
// one whose request ended, and one the database failed all leave the tab listening to
// nothing it was not shown.
func (g Registration) ReadFailed(ctx context.Context, w http.ResponseWriter, _ error) {
	g.NotThere(ctx, w)
}
