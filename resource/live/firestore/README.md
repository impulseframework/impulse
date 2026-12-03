# live/firestore

The Firestore implementation of the live service (`resource/live`): the subscription
record, the change sets, the browser's identity, and the application's signals.

## Layout

Two collections and one document: the record and the signals server-owned, the change
sets read by the browser.

`subscriptions/{id}` is the record. One document per subscription; the id is the
first 32 hex characters of `sha256("principal|tab|resource|key|domain")`, so the same
interest of the same tab is one document however often it is registered or renewed.
A row's `domain` is the tenant it was read in, empty for a global resource: the same
row read in two tenants is two documents. Fields: `principal`, `tab`, `resource`, `key` (empty for a list), `domains` (an array,
the set of tenants the subscription is held over), `expiry` (timestamp). No client
reads it; the rules deny everything outside the change sets.

A list is held over a set of tenants, and `domains` is the set. One tenant's list is
the set of that one tenant, `["<tenant>"]`; a global resource's list and a row are
the empty domain alone, `[""]`. A row's tenant is in its id alone: the publisher finds
a row by `resource` and `key` whatever tenant it was read in, and a row's document is
never among the ones a list's lookup in a tenant reads. A list across tenants (`@listAcrossTenants`, when its
page asks for live) is one document whose `domains` holds every tenant the server
worked out for the person: the tenants the session reaches in which the person may
list the resource, narrowed by the page's filter on the tenant. Its id names the
resource and that filter, never the set, so the renewal that works the set out again
writes the same document with the new set. The publisher's question after a write,
who is subscribed to this list in this tenant, is `domains array-contains <tenant>`:
one tenant's list is found as a set of one, and a list across tenants by every tenant
of its set, from its one document. Firestore indexes an array field once per element,
so a subscription over n tenants adds n entries to each index that carries `domains`.
Two indexes carry it: the automatic array-contains index of the field, and the
`(resource, domains array-contains, expiry)` composite the lookup reads. A subscription
over n tenants therefore costs 2n index entries, beside a dozen for its other fields,
and Firestore allows a document 40,000: the write of a subscription's document fails
near 20,000 tenants. The library never comes near it. One subscription holds at most
10,000 tenants (`live.MaxSubscriptionTenants`), half of what the document can carry: a
list across more tenants registers nothing and is answered as a plain list, and a
subscription whose set has grown past the ceiling is dropped at its renewal, the tab's
others kept. A document at the ceiling, 10,000 tenant ids of 36 characters, is about
400 KB of the 1 MiB a document may be.

The batch a renewal writes is judged document by document. A document the store
refuses as invalid (`InvalidArgument`) is answered to the renewal as refused, which
drops that one subscription and keeps the rest. A batch travels in requests of several
documents, and the store may answer a whole request as invalid for one document's sake
and write none of it (the emulator does, for a value over the size it allows), so every
document that came back invalid is written again alone: the refusal that remains is
that document's own, and a document that was only sent beside it is written. A document
that failed for any other reason, the database out of reach among them, fails the write
as a whole, and the tab renews again.

A renewal sets a list's document, there or not, and updates a row's: the `expiry` field
alone, which the store refuses for a document that is not there. The renewal drops that
row (`live.ErrNotRegistered`). So only a read that answered the row writes a row's
document, and a renewal keeps it alive. The update goes to the document named by the
tenant the renewal names, so a renewal that names another tenant than the row was read
in updates nothing and drops the row: a row's subscription cannot be kept alive through
a tenant it was not read in.

`users/{uid}/changes/{id}` is a user's change set; `uid` is the principal id
(`live.PrincipalID`), the auth's name and the id of the person's account joined by `|`,
such as `staff|0b5e…`. The id is
`row|<resource>|<key>|<unix second>`, `list|<resource>|<domain>|<unix second>` or
`resource|<resource>|<unix second>` (a compound key's `/` is written `%2F`), set with
merge, so writes to one target within one second coalesce into one document. Fields:
`kind` (`row`, `list` or `resource`), `resource`, `key` and `deleted` on a row
document, `domain` on a list document, `at` (the server timestamp), `expires`
(timestamp, ten minutes after the write), `write` (the id of the write that published
the document, the last one's when several became one document: the tab whose write it
was learned the id from the write's answer and fetches nothing for the document). The
browser queries `where at > lastSeen order by at` and may read only its own set.

`application/signals` is the application's signals document: the one document the
server's instances signal each other through. It has a field per kind (`features`,
`tenants`, `policy`), each a map `{at: <server timestamp>, by: <the writing instance:
its Cloud Run revision or job execution, else its host, and its process id>}`; a `Signal` of a kind sets that kind's field alone (a merge write
on the field path), so two kinds never clobber each other, and one snapshot after
quick signals of different kinds carries both. Every instance holds one snapshot
listener on the document (`Subscribe`, which opens it and waits on nothing): each
snapshot wakes the subscriptions of every kind whose `at` advanced past the last seen,
the first snapshot against no time seen, so a subscription made before it is woken
once for the kinds the document already holds and misses nothing written after it was
made, and a subscription made after it hears only the signals after it. A listener Firestore ends is reopened with backoff, and the
reopened listener's first snapshot is compared the same way, so a kind that advanced
while the listener was down wakes once. Two bounds hold the listener to its word: a
listener without its first snapshot within thirty seconds is taken as never established
and reopened (Firestore sends the first snapshot as soon as the listen is established),
and every five minutes the subscriber reads the document itself and fires the kinds that
advanced, so a stream that has gone silent without ending, which the emulator did under
load while a fresh listener saw the write within seconds, costs at most five minutes of
staleness (`WithFirstSnapshotWithin`, `WithReconcileEvery`). The features kind carries the feature flag
flips. No client reads it; the rules deny everything outside the change sets, and the
document needs no index and no time-to-live.

## Indexes

`firestore.indexes.json` holds the three composite indexes the record's lookups use,
all on `subscriptions`: `(resource, key, expiry)` for a row's subscribers,
`(resource, domains array-contains, expiry)` for a list's, and `(resource, expiry)` for
every subscriber of a resource, the bulk path's one lookup. The unsubscribe queries are
equality-only (`principal`, `principal` and `tab`) and need no composite index. Taking one
subscription back (`Unregister`: a read did not answer the row) is a delete of
the one document by its id, with no query at all. The change sets query one field, `at`,
which the default single-field index serves.

An application carries its own copy of this file and of `firestore.rules` under
`schema/firestore`, and its deployment applies that copy. A new application starts with
the copies of the skeleton it was made from, which a test of the skeleton holds to the
files here, so a lookup that changes its index changes them in the same change.

## Time-to-live policies

Two, named in `firestore.indexes.json` as `fieldOverrides` with `ttl: true`:

- `subscriptions.expiry`: a subscription that was not renewed is deleted after it
  expires. Every lookup also filters `expiry > now`, since a policy deletes within a
  day, not at the instant. Until it is deleted an expired document is still there for
  a renewal to extend, a row's by its update and a list's by its set, so a renewal
  does not tell a subscription that ran out from one that did not. The client knows
  how long it has been since it last renewed, and reads again what it holds when that
  is longer than a subscription lives.
- `changes.expires` (the `changes` collection group): a change document is deleted
  ten minutes after it was written. The browser only reads what is newer than what it
  saw, so an expired document was already consumed or never needed.

The infrastructure applies the indexes and the policies (bedrock, a separate item);
nothing here creates them. Against the emulator no index is needed, and nothing
expires.

## Rules

`firestore.rules`: `match /users/{uid}/changes/{doc}` allows `read` when
`request.auth.uid == uid` and no `write`; everything else is denied. The server never
goes through the rules.

## Identity

In production the token route answers a Firebase custom token for the session
principal's id (`crew|alice`), minted by the Admin SDK and signed through the IAM
credentials API with the service account the metadata server names (no key file); the
browser signs in with `signInWithCustomToken`. A logout revokes the uid's refresh
tokens. Against the emulator (`EmulatorHost` set) the token is empty and the payload
carries the emulator host; the browser connects with the SDK's
`mockUserToken: {sub: uid, user_id: uid}`.

## Configuration

The package is the live driver, in the shape the cloud driver set: an application embeds
`Settings` in its configuration and calls `Open`. `Settings` declares the variables
(`GOOGLE_CLOUD_FIRESTORE_PROJECT`, `APP_FIRESTORE_DATABASE`, `APP_FIREBASE_API_KEY`,
`FIRESTORE_EMULATOR_HOST`), and `declaration.Settings()` in the package beside it
publishes that declaration for impulse's checks and bedrock's stack. `Open(ctx, settings,
opts...)` refuses a database named without its project, and a configuration naming
neither a database nor the emulator, since the live service is required; against the
emulator with no project named, the database opens under `EmulatorProject`
(`live-emulator`), a fixed id of the driver's own, so every process of the application
and the browser, which the token route hands the id to, open one database, since the
emulator takes any project id. `Settings.BrowserOrigins` names the origins the content
security policy admits for the change feed.

The application binds the driver under the neutral alias `liveservice` (`liveservice
"github.com/impulseframework/impulse/resource/live/firestore"`; `live` is the seam package,
`resource/live`, which the same file imports), embeds `liveservice.Settings` and calls
`liveservice.Open`, so moving the live service to another provider's driver is the import
line alone.

Under `Open` sits `New` with `Config{ProjectID, DatabaseID, APIKey, EmulatorHost}`: the
project and the database id (empty is `(default)`), the optional Firebase web API key the
browser initializes the SDK with, and the emulator host.

## Tests

The package's tests run against the Firestore emulator from the Cloud SDK emulators
image, which db-initiator starts in a container with the package's rules
(`NewFirestoreContainer` with `WithFirestoreRules`), as it starts the Spanner emulator
the resource package's tests use; they skip under `-short`. They prove the record's
lookups and expiry, the publisher's documents and the write's id on them, coalescing and the bulk threshold, the
emulator token, and, through the emulator's REST API with an unsigned token for a uid,
that a user reads their own change set and nothing else. The signals tests run two
instances on one document in a database of their own per test: a signal of a kind
wakes that kind's subscriptions on both and no other kind's, the state at the start is
not a signal, a listener ended from the test is reopened and every kind that advanced
meanwhile wakes once, a burst of signals of one kind is one covering write that every
one of them waits for and that leaves nothing sending once they have returned, a
covering write that fails is every waiting caller's failure, a caller that loses its
context under the covering write fails alone and another makes it, as does a caller
whose write the client refuses for its deadline before its context has ended (a context
whose deadline has passed and which has not ended stands for a timer that runs late on
a busy machine), a caller with no deadline on a channel that does not answer returns at
the service's own limit of two seconds with the limit's error while a caller's shorter
deadline still wins, and a
closed client's failure is returned while a fresh client signals again. An unsubscribe
whose connection ended right after the request arrived deletes its subscriptions all
the same and logs nothing.
