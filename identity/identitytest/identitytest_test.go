package identitytest_test

import (
	"strings"
	"testing"

	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/identity"
	"github.com/impulseframework/impulse/identity/identitytest"
	"github.com/impulseframework/impulse/session"
)

// The stand-in is a session API wherever the identity client takes one.
var _ identity.SessionAPI = identitytest.NoSessions{}

// TestNoSessions_refusesWhatNeedsASessionManager holds the stand-in to its answers: what
// would mail a person is refused, saying no session manager is served, and the questions
// a generated handler asks while it builds its answer are answered with nothing.
func TestNoSessions_refusesWhatNeedsASessionManager(t *testing.T) {
	t.Parallel()

	var api identity.SessionAPI = identitytest.NoSessions{}
	ctx := t.Context()
	_, prepareErr := api.PrepareInvitation(ctx, &session.InvitationRequest{})
	for name, err := range map[string]error{
		"PrepareInvitation":    prepareErr,
		"RequestAddressChange": api.RequestAddressChange(ctx, impulse.UUID{}, "ada@example.com", session.AskedBy{}),
		"SendPasswordReset":    api.SendPasswordReset(ctx, impulse.UUID{}, session.AskedBy{}),
	} {
		if err == nil || !strings.Contains(err.Error(), "serves no session manager") {
			t.Errorf("%s() error = %v, want the refusal that no session manager is served", name, err)
		}
	}
	if methods := api.SignInMethods(); len(methods) != 0 {
		t.Errorf("SignInMethods() = %v, want none", methods)
	}
	if api.SessionTimeout() <= 0 || api.SignInFailureLimit() <= 0 {
		t.Errorf("SessionTimeout() = %v, SignInFailureLimit() = %d, want the settings a list of sessions reads", api.SessionTimeout(), api.SignInFailureLimit())
	}
}
