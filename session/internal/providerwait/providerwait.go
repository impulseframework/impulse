// Package providerwait holds how long the OpenID Connect machinery waits for
// one answer from an identity provider: its discovery document, a code exchange, its key
// set. It is internal to the session library, so no application changes the limit.
package providerwait

import (
	"sync/atomic"
	"time"
)

// Default is the limit a real provider is held to.
const Default = 5 * time.Second

// raised is the longest limit Raise was given, zero until Raise is first called.
var raised atomic.Int64 //nolint:gochecknoglobals // one limit for the process: the waits it bounds are made where no test can hand a value in, so a test's own provider raises it here

// Limit is the limit in force: Default, unless a test raised it.
func Limit() time.Duration {
	return max(Default, time.Duration(raised.Load()))
}

// Raise makes limit the limit in force for the rest of the process's run, when it
// is longer than the one in force. It is for a test that serves its own provider in the
// test's process: a busy machine can keep that provider from answering within Default, and
// the test is then refused for the machine's speed, not for what it tests.
func Raise(limit time.Duration) {
	for {
		current := raised.Load()
		if limit <= max(Default, time.Duration(current)) {
			return
		}
		if raised.CompareAndSwap(current, int64(limit)) {
			return
		}
	}
}
