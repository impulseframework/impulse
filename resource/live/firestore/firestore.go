// Package firestore is the Firestore implementation of the live service: the
// subscription record in one server-owned collection, the change sets under each
// user's document, the browser's identity as a Firebase custom token, and the
// application's signals in one server-owned document with a field per kind, which
// this instance's one snapshot listener watches. Against the Firestore emulator
// (EmulatorHost set) the service connects as the emulator's owner, mints no token and
// revokes nothing; the browser then connects with the emulator's mock user token.
//
// The layout, the indexes it needs and the time-to-live policies it relies on are in
// the README beside this file, with firestore.rules and firestore.indexes.json.
package firestore

import (
	"context"
	"os"
	"strconv"
	"time"

	cloudfirestore "cloud.google.com/go/firestore"
	firebase "firebase.google.com/go/v4"
	fbauth "firebase.google.com/go/v4/auth"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/resource/live"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

// The layout.
const (
	// DefaultDatabase is the database id a Config without one names.
	DefaultDatabase = "(default)"
	// SubscriptionsCollection is the server-owned record: one document per subscription,
	// id live.Subscription.ID, no client access.
	SubscriptionsCollection = "subscriptions"
	// UsersCollection and ChangesCollection are the change sets: users/{uid}/changes/{id},
	// which a user reads for their own uid and nobody writes but the server.
	UsersCollection   = "users"
	ChangesCollection = "changes"
	// ApplicationCollection and SignalsDocument are the application's signals:
	// application/signals, one server-owned document per application with a field per
	// kind, each {at: <server timestamp>, by: <the signaling instance: its Cloud Run revision
	// or job execution, else its host, and its process id>}. A
	// signal writes its kind's field alone, and every instance's one listener watches
	// the document. No client reads it.
	ApplicationCollection = "application"
	SignalsDocument       = "signals"
)

// Config says which database the service uses and how the browser reaches it.
type Config struct {
	// ProjectID is the Google Cloud project the database belongs to. Against the
	// emulator any id serves, and the browser connects with the same one.
	ProjectID string
	// DatabaseID is the Firestore database, by id (APP_FIRESTORE_DATABASE as bedrock
	// hands it to an application); empty is the default database.
	DatabaseID string
	// APIKey is the Firebase web API key the browser initializes the SDK with in
	// production; optional, and unused against the emulator.
	APIKey string
	// EmulatorHost is the Firestore emulator's host:port (FIRESTORE_EMULATOR_HOST).
	// Set, the service talks to the emulator with its owner credential, answers the
	// token route with the host and no token, and revokes nothing.
	EmulatorHost string
}

// database returns the database id, the default when none is configured.
func (c Config) database() string {
	if c.DatabaseID == "" {
		return DefaultDatabase
	}

	return c.DatabaseID
}

// Service is the live service over one Firestore database.
type Service struct {
	client *cloudfirestore.Client
	// auth mints and revokes the browser's identity; nil against the emulator.
	auth *fbauth.Client
	cfg  Config
	now  func() time.Time
	// dial are gRPC dial options added to the emulator connection; the tests count the
	// store's operations through one.
	dial []grpc.DialOption
	// instance identifies this process in the signals it writes: the Cloud Run revision
	// or job execution when the platform names one, else the host, and the process id,
	// so a reader of the document can say who signaled.
	instance string
	// lifetime is the service's own context, carrying New's values without its
	// cancelation: the signals listener and the reconcile reads run under it, and
	// Close ends it.
	lifetime context.Context
	end      context.CancelFunc
	// signals is the signaler's and the subscriber's state.
	signals signalsState
}

var _ live.Service = (*Service)(nil)

// Option configures a Service at construction.
type Option func(*Service)

// WithClock sets the clock the service stamps subscriptions, change document ids and
// expiries with; the wall clock by default. Tests pin it.
func WithClock(now func() time.Time) Option {
	return func(s *Service) {
		s.now = now
	}
}

// withDialOptions adds gRPC dial options to the connection the service opens to the
// emulator. The tests count what a subscription costs the store through an interceptor.
func withDialOptions(opts ...grpc.DialOption) Option {
	return func(s *Service) {
		s.dial = append(s.dial, opts...)
	}
}

// withSignalLimit sets the service's own limit on one Signal, live.SignalTimeout by
// default. The tests that hold a write in flight lengthen it, so the limit ends none of
// the signals they are watching.
func withSignalLimit(limit time.Duration) Option {
	return func(s *Service) {
		s.signals.limit = limit
	}
}

// WithReopenBackoff sets how long the subscriber waits before reopening a signals
// listener Firestore ended, first and at most, the wait doubling from first to most
// while reopening keeps failing; ReopenFirst and ReopenMost by default. Tests shorten
// them.
func WithReopenBackoff(first, most time.Duration) Option {
	return func(s *Service) {
		s.signals.reopenFirst = first
		s.signals.reopenMost = most
	}
}

// WithFirstSnapshotWithin sets how long a signals listener may go without its first
// snapshot before it is taken as never established and reopened; FirstSnapshotWithin by
// default. Tests shorten it.
func WithFirstSnapshotWithin(d time.Duration) Option {
	return func(s *Service) {
		s.signals.firstWithin = d
	}
}

// WithReconcileEvery sets how often the subscriber reads the signals document itself,
// firing the kinds that advanced whatever its listener delivered; ReconcileEvery by
// default. Tests shorten it.
func WithReconcileEvery(d time.Duration) Option {
	return func(s *Service) {
		s.signals.reconcileEvery = d
	}
}

// New opens the service on the configured database. In production the Firestore
// client and the Firebase Admin SDK authenticate with the application's default
// credentials; the custom tokens are signed through the IAM credentials API with the
// service account the metadata server names, so no key file is configured anywhere.
func New(ctx context.Context, cfg Config, opts ...Option) (*Service, error) {
	if cfg.ProjectID == "" {
		return nil, errors.New("live/firestore: a project id is required")
	}
	s := &Service{cfg: cfg, now: time.Now, instance: instanceID(), signals: newSignalsState()}
	s.lifetime, s.end = context.WithCancel(context.WithoutCancel(ctx))
	for _, opt := range opts {
		opt(s)
	}

	if cfg.EmulatorHost != "" {
		dial := append([]grpc.DialOption{
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithPerRPCCredentials(emulatorCredentials{}),
		}, s.dial...)
		conn, err := grpc.NewClient(cfg.EmulatorHost, dial...)
		if err != nil {
			return nil, errors.Wrap(err, "grpc.NewClient()")
		}
		client, err := cloudfirestore.NewClientWithDatabase(ctx, cfg.ProjectID, cfg.database(), option.WithGRPCConn(conn))
		if err != nil {
			return nil, errors.Wrap(err, "firestore.NewClientWithDatabase()")
		}
		s.client = client

		return s, nil
	}

	client, err := cloudfirestore.NewClientWithDatabase(ctx, cfg.ProjectID, cfg.database())
	if err != nil {
		return nil, errors.Wrap(err, "firestore.NewClientWithDatabase()")
	}
	app, err := firebase.NewApp(ctx, &firebase.Config{ProjectID: cfg.ProjectID})
	if err != nil {
		return nil, errors.Wrap(err, "firebase.NewApp()")
	}
	auth, err := app.Auth(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "firebase.App.Auth()")
	}
	s.client = client
	s.auth = auth

	return s, nil
}

// Close ends the signals listener and releases the Firestore client.
func (s *Service) Close() error {
	s.end()
	if err := s.client.Close(); err != nil {
		return errors.Wrap(err, "firestore.Client.Close()")
	}

	return nil
}

// emulatorCredentials is the emulator's owner credential, which every request to it
// carries as the Firestore client itself does when FIRESTORE_EMULATOR_HOST is set.
type emulatorCredentials struct{}

func (emulatorCredentials) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return map[string]string{"authorization": "Bearer owner"}, nil
}

func (emulatorCredentials) RequireTransportSecurity() bool {
	return false
}

// subscriptionDoc is a subscription as the record stores it. Domains is the set of
// tenants it is held over (live.Subscription.Tenants): the one tenant of a tenant's
// list, the tenants of a list across tenants, and the empty domain alone for a global
// resource's list and for a row. The publisher's lookup of a list in a tenant is the
// documents whose set holds the tenant. A row's own domain, the tenant it was read in, is
// in the document's id alone (live.Subscription.ID): the publisher finds a row by its
// key, and a renewal finds its document only under the domain the row was read in.
type subscriptionDoc struct {
	Principal string    `firestore:"principal"`
	Tab       string    `firestore:"tab"`
	Resource  string    `firestore:"resource"`
	Key       string    `firestore:"key"`
	Domains   []string  `firestore:"domains"`
	Expiry    time.Time `firestore:"expiry"`
}

// newSubscriptionDoc returns the subscription as the record stores it.
func newSubscriptionDoc(sub *live.Subscription) subscriptionDoc {
	tenants := sub.Tenants()
	domains := make([]string, 0, len(tenants))
	for _, domain := range tenants {
		domains = append(domains, string(domain))
	}

	return subscriptionDoc{
		Principal: sub.Principal,
		Tab:       sub.Tab,
		Resource:  string(sub.Resource),
		Key:       sub.Key,
		Domains:   domains,
		Expiry:    sub.Expiry,
	}
}

// in returns the stored document as the publisher is answered for one tenant of its
// set: that tenant's list, or the row.
func (d *subscriptionDoc) in(domain string) live.Subscription {
	return live.Subscription{
		Principal: d.Principal,
		Tab:       d.Tab,
		Resource:  accesstypes.Resource(d.Resource),
		Key:       d.Key,
		Domain:    accesstypes.Domain(domain),
		Expiry:    d.Expiry,
	}
}

// subscriptions returns the record's collection.
func (s *Service) subscriptions() *cloudfirestore.CollectionRef {
	return s.client.Collection(SubscriptionsCollection)
}

// changes returns the principal's change set.
func (s *Service) changes(principal string) *cloudfirestore.CollectionRef {
	return s.client.Collection(UsersCollection).Doc(principal).Collection(ChangesCollection)
}

// Register writes the subscriptions in one batch, each under its id with its expiry;
// the same subscription handed twice is written once, with the later expiry. The first
// document the store did not take is the error.
func (s *Service) Register(ctx context.Context, subs []live.Subscription) error {
	refused, err := s.write(ctx, subs)
	if err != nil {
		return err
	}
	if len(refused) > 0 {
		return refused[0].Err
	}

	return nil
}

// Renew writes the renewed lists with their fresh expiry, as Register does, and extends
// each row's document (extend): a renewal extends a row's subscription and never makes
// one. It answers the ones the store refused: a row whose document is not there
// (live.ErrNotRegistered), and a list document Firestore judged invalid, each of which a
// renewal that keeps the others drops. No read is made.
func (s *Service) Renew(ctx context.Context, subs []live.Subscription) ([]live.Refusal, error) {
	rows := make([]live.Subscription, 0, len(subs))
	lists := make([]live.Subscription, 0, len(subs))
	for i := range subs {
		if subs[i].IsRow() {
			rows = append(rows, subs[i])

			continue
		}
		lists = append(lists, subs[i])
	}
	refused, err := s.extend(ctx, rows)
	if err != nil {
		return nil, err
	}
	invalid, err := s.write(ctx, lists)
	if err != nil {
		return nil, err
	}

	return append(refused, invalid...), nil
}

// extend updates each row's document in one batch, its expiry alone, with no read before
// it; the same row handed twice is updated once, as write writes it. The store refuses the
// update of a document that is not there (codes.NotFound): that row is answered in refused
// with live.ErrNotRegistered and written nowhere, and stops none of the others. A row
// the record holds under another domain than the renewal names is answered the same
// way: the domain is part of the document's id, so the update finds no document. A row
// that failed for any other reason is the error of the whole renewal.
func (s *Service) extend(ctx context.Context, rows []live.Subscription) ([]live.Refusal, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	byID := make(map[string]live.Subscription, len(rows))
	order := make([]string, 0, len(rows))
	for i := range rows {
		row := rows[i].Normalized()
		id := row.ID()
		if _, seen := byID[id]; !seen {
			order = append(order, id)
		}
		byID[id] = row
	}
	writer := s.client.BulkWriter(ctx)
	jobs := make([]*cloudfirestore.BulkWriterJob, 0, len(order))
	for _, id := range order {
		job, err := writer.Update(s.subscriptions().Doc(id), []cloudfirestore.Update{{Path: "expiry", Value: byID[id].Expiry}})
		if err != nil {
			return nil, errors.Wrap(err, "firestore.BulkWriter.Update()")
		}
		jobs = append(jobs, job)
	}
	writer.End()

	var refused []live.Refusal
	for i, job := range jobs {
		_, err := job.Results()
		switch {
		case err == nil:
		case status.Code(err) == codes.NotFound:
			refused = append(refused, live.Refusal{Subscription: byID[order[i]], Err: live.ErrNotRegistered})
		default:
			return nil, errors.Wrap(err, "firestore.BulkWriterJob.Results()")
		}
	}

	return refused, nil
}

// write writes the subscriptions in one batch, each under its id with its expiry; the
// same subscription handed twice is written once, with the later expiry. A document the
// store refuses as invalid (codes.InvalidArgument: a document over its size, or over
// the index entries one document may have) is answered in refused and stops nothing
// else. The batch travels in requests of several documents, and the store may answer a
// request as invalid for one document's sake, writing none of it (the emulator does,
// for a value over its size), so every document that came back invalid is written
// again alone: the refusal that remains is that document's own, and a document that
// was only sent beside it is written. A document that failed for any other reason says
// nothing certain about the batch, the store out of reach among them, so it is the
// error of the whole write.
func (s *Service) write(ctx context.Context, subs []live.Subscription) (refused []live.Refusal, err error) {
	if len(subs) == 0 {
		return nil, nil
	}
	byID := make(map[string]live.Subscription, len(subs))
	order := make([]string, 0, len(subs))
	for i := range subs {
		sub := subs[i].Normalized()
		id := sub.ID()
		if _, seen := byID[id]; !seen {
			order = append(order, id)
		}
		byID[id] = sub
	}
	writer := s.client.BulkWriter(ctx)
	jobs := make([]*cloudfirestore.BulkWriterJob, 0, len(order))
	for _, id := range order {
		sub := byID[id]
		job, err := writer.Set(s.subscriptions().Doc(id), newSubscriptionDoc(&sub))
		if err != nil {
			return nil, errors.Wrap(err, "firestore.BulkWriter.Set()")
		}
		jobs = append(jobs, job)
	}
	writer.End()

	alone := make([]string, 0)
	for i, job := range jobs {
		_, err := job.Results()
		switch {
		case err == nil:
		case status.Code(err) == codes.InvalidArgument:
			alone = append(alone, order[i])
		default:
			return nil, errors.Wrap(err, "firestore.BulkWriterJob.Results()")
		}
	}
	for _, id := range alone {
		sub := byID[id]
		_, err := s.subscriptions().Doc(id).Set(ctx, newSubscriptionDoc(&sub))
		switch {
		case err == nil:
		case status.Code(err) == codes.InvalidArgument:
			refused = append(refused, live.Refusal{Subscription: sub, Err: errors.Wrap(err, "firestore.DocumentRef.Set()")})
		default:
			return nil, errors.Wrap(err, "firestore.DocumentRef.Set()")
		}
	}

	return refused, nil
}

// Unsubscribe deletes the tab's subscriptions.
func (s *Service) Unsubscribe(ctx context.Context, principal, tab string) error {
	query := s.subscriptions().Where("principal", "==", principal).Where("tab", "==", tab)

	return s.deleteMatching(ctx, &query)
}

// UnsubscribeAll deletes every subscription of the principal.
func (s *Service) UnsubscribeAll(ctx context.Context, principal string) error {
	query := s.subscriptions().Where("principal", "==", principal)

	return s.deleteMatching(ctx, &query)
}

// Unregister deletes the one subscription's document, by its id: one delete, with no
// query and no read before it. A document that is not there is no failure.
func (s *Service) Unregister(ctx context.Context, sub *live.Subscription) error {
	if _, err := s.subscriptions().Doc(sub.ID()).Delete(ctx); err != nil {
		return errors.Wrap(err, "firestore.DocumentRef.Delete()")
	}

	return nil
}

// deleteMatching deletes every document the query names, in one batch.
func (s *Service) deleteMatching(ctx context.Context, query *cloudfirestore.Query) error {
	refs, err := query.Documents(ctx).GetAll()
	if err != nil {
		return errors.Wrap(err, "firestore.DocumentIterator.GetAll()")
	}
	if len(refs) == 0 {
		return nil
	}
	writer := s.client.BulkWriter(ctx)
	jobs := make([]*cloudfirestore.BulkWriterJob, 0, len(refs))
	for _, ref := range refs {
		job, err := writer.Delete(ref.Ref)
		if err != nil {
			return errors.Wrap(err, "firestore.BulkWriter.Delete()")
		}
		jobs = append(jobs, job)
	}

	return await(writer, jobs)
}

// SubscribersOfRow lists the live subscriptions to the row: the (resource, key, expiry)
// index.
func (s *Service) SubscribersOfRow(ctx context.Context, res accesstypes.Resource, key string) ([]live.Subscription, error) {
	query := s.subscriptions().
		Where("resource", "==", string(res)).
		Where("key", "==", key).
		Where("expiry", ">", s.now())

	return s.lookup(ctx, &query, func(doc *subscriptionDoc) []live.Subscription {
		return []live.Subscription{doc.in("")}
	})
}

// SubscribersOfList lists the live subscriptions to the resource's list in the domain:
// the documents whose set of tenants holds it, each as that tenant's list. It is the
// (resource, domains, expiry) index, the rows it also matches in the empty domain left
// out. One tenant's list is a set of one, so it is found as it always was; a list
// across tenants is found by every tenant of its set, from its one document.
func (s *Service) SubscribersOfList(ctx context.Context, res accesstypes.Resource, domain accesstypes.Domain) ([]live.Subscription, error) {
	query := s.subscriptions().
		Where("resource", "==", string(res)).
		Where("domains", "array-contains", string(domain)).
		Where("expiry", ">", s.now())

	return s.lookup(ctx, &query, func(doc *subscriptionDoc) []live.Subscription {
		sub := doc.in(string(domain))
		if sub.IsRow() {
			return nil
		}

		return []live.Subscription{sub}
	})
}

// SubscribersOfResource lists every live subscription to the resource, a list once for
// each tenant of its set: the (resource, expiry) index.
func (s *Service) SubscribersOfResource(ctx context.Context, res accesstypes.Resource) ([]live.Subscription, error) {
	query := s.subscriptions().
		Where("resource", "==", string(res)).
		Where("expiry", ">", s.now())

	return s.lookup(ctx, &query, func(doc *subscriptionDoc) []live.Subscription {
		subs := make([]live.Subscription, 0, len(doc.Domains))
		for _, domain := range doc.Domains {
			subs = append(subs, doc.in(domain))
		}

		return subs
	})
}

// lookup runs one record query and decodes its documents, each into the subscriptions
// answer makes of it.
func (s *Service) lookup(ctx context.Context, query *cloudfirestore.Query, answer func(*subscriptionDoc) []live.Subscription) ([]live.Subscription, error) {
	it := query.Documents(ctx)
	defer it.Stop()

	subs := make([]live.Subscription, 0)
	for {
		snapshot, err := it.Next()
		if errors.Is(err, iterator.Done) {
			return subs, nil
		}
		if err != nil {
			return nil, errors.Wrap(err, "firestore.DocumentIterator.Next()")
		}
		var doc subscriptionDoc
		if err := snapshot.DataTo(&doc); err != nil {
			return nil, errors.Wrap(err, "firestore.DocumentSnapshot.DataTo()")
		}
		subs = append(subs, answer(&doc)...)
	}
}

// Publish fans the committed changes out through the record (live.Fanout) and writes
// one document per subscriber into their change set, set with merge under an id that
// carries the current second, so writes to one target within a second coalesce. Every
// document carries the server timestamp, an expiry the time-to-live policy acts on,
// and the id of the write (writes.ID), which the merge replaces with the later
// write's as it replaces the timestamp. It answers the documents it wrote, per
// principal.
func (s *Service) Publish(ctx context.Context, domain accesstypes.Domain, writes live.Writes) (live.Changes, error) {
	changes, err := live.Fanout(ctx, s, domain, writes)
	if err != nil {
		return nil, errors.Wrap(err, "live.Fanout()")
	}
	if len(changes) == 0 {
		return changes, nil
	}

	now := s.now()
	second := now.Unix()
	expires := now.Add(live.ChangeTTL)
	writer := s.client.BulkWriter(ctx)
	var jobs []*cloudfirestore.BulkWriterJob
	for principal, docs := range changes {
		for _, doc := range docs {
			job, err := writer.Set(s.changes(principal).Doc(doc.ID(second)), changeData(doc, expires, writes.ID), cloudfirestore.MergeAll)
			if err != nil {
				return nil, errors.Wrap(err, "firestore.BulkWriter.Set()")
			}
			jobs = append(jobs, job)
		}
	}
	if err := await(writer, jobs); err != nil {
		return nil, err
	}

	return changes, nil
}

// changeData renders a change document's fields: kind, resource, the two timestamps
// and the id of the write that published it on every document, key and deleted on a
// row document, domain on a list document.
func changeData(doc live.ChangeDocument, expires time.Time, write string) map[string]any {
	data := map[string]any{
		"kind":     string(doc.Kind),
		"resource": string(doc.Resource),
		"at":       cloudfirestore.ServerTimestamp,
		"expires":  expires,
		"write":    write,
	}
	switch doc.Kind {
	case live.RowChange:
		data["key"] = doc.Key
		data["deleted"] = doc.Deleted
	case live.ListChange:
		data["domain"] = string(doc.Domain)
	case live.ResourceChange:
	}

	return data
}

// Change is one document of a user's change set as the server reads it back.
type Change struct {
	ID string
	live.ChangeDocument
	At      time.Time
	Expires time.Time
	// Write is the id of the write that published the document last.
	Write string
}

// Changes reads the principal's change set the way the browser does: the documents
// whose timestamp is after the given instant, oldest first.
func (s *Service) Changes(ctx context.Context, principal string, after time.Time) ([]Change, error) {
	it := s.changes(principal).Where("at", ">", after).OrderBy("at", cloudfirestore.Asc).Documents(ctx)
	defer it.Stop()

	changes := make([]Change, 0)
	for {
		snapshot, err := it.Next()
		if errors.Is(err, iterator.Done) {
			return changes, nil
		}
		if err != nil {
			return nil, errors.Wrap(err, "firestore.DocumentIterator.Next()")
		}
		var doc struct {
			Kind     string    `firestore:"kind"`
			Resource string    `firestore:"resource"`
			Key      string    `firestore:"key"`
			Domain   string    `firestore:"domain"`
			Deleted  bool      `firestore:"deleted"`
			At       time.Time `firestore:"at"`
			Expires  time.Time `firestore:"expires"`
			Write    string    `firestore:"write"`
		}
		if err := snapshot.DataTo(&doc); err != nil {
			return nil, errors.Wrap(err, "firestore.DocumentSnapshot.DataTo()")
		}
		changes = append(changes, Change{
			ID: snapshot.Ref.ID,
			ChangeDocument: live.ChangeDocument{
				Kind:     live.ChangeKind(doc.Kind),
				Resource: accesstypes.Resource(doc.Resource),
				Key:      doc.Key,
				Domain:   accesstypes.Domain(doc.Domain),
				Deleted:  doc.Deleted,
			},
			At:      doc.At,
			Expires: doc.Expires,
			Write:   doc.Write,
		})
	}
}

// Token answers how the browser connects as uid: against the emulator the host and no
// token; in production a Firebase custom token for uid, which the browser signs in with.
func (s *Service) Token(ctx context.Context, uid string) (*live.TokenPayload, error) {
	payload := &live.TokenPayload{
		UID:      uid,
		Project:  s.cfg.ProjectID,
		Database: s.cfg.database(),
		APIKey:   s.cfg.APIKey,
		Emulator: s.cfg.EmulatorHost,
	}
	if s.auth == nil {
		return payload, nil
	}
	token, err := s.auth.CustomToken(ctx, uid)
	if err != nil {
		return nil, errors.Wrap(err, "auth.Client.CustomToken()")
	}
	payload.Token = token

	return payload, nil
}

// Revoke ends the browser's identity: in production the refresh tokens of uid are
// revoked (a uid that never signed in has none, which is the same end); against the
// emulator nothing is held.
func (s *Service) Revoke(ctx context.Context, uid string) error {
	if s.auth == nil {
		return nil
	}
	if err := s.auth.RevokeRefreshTokens(ctx, uid); err != nil && !fbauth.IsUserNotFound(err) {
		return errors.Wrap(err, "auth.Client.RevokeRefreshTokens()")
	}

	return nil
}

// instanceID names this process in the signals it writes: the Cloud Run revision or job
// execution when the platform names one (a container's hostname there is localhost),
// else the host, and the process id.
func instanceID() string {
	host, err := os.Hostname()
	if err != nil {
		host = "unknown"
	}

	return instanceName(os.LookupEnv, host, os.Getpid())
}

// The platform's variables naming the writer: a Cloud Run service's revision and a Cloud
// Run job's execution.
const (
	revisionEnv  = "K_REVISION"
	executionEnv = "CLOUD_RUN_EXECUTION"
)

// instanceName composes the writer's name from what the platform tells: the revision,
// else the job execution, else the host; then the process id.
func instanceName(lookup func(string) (string, bool), host string, pid int) string {
	name := host
	for _, env := range []string{revisionEnv, executionEnv} {
		if v, ok := lookup(env); ok && v != "" {
			name = v

			break
		}
	}

	return name + "/" + strconv.Itoa(pid)
}

// await ends the batch and reports the first write that failed.
func await(writer *cloudfirestore.BulkWriter, jobs []*cloudfirestore.BulkWriterJob) error {
	writer.End()
	for _, job := range jobs {
		if _, err := job.Results(); err != nil {
			return errors.Wrap(err, "firestore.BulkWriterJob.Results()")
		}
	}

	return nil
}
