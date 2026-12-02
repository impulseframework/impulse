package firestore_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The allowance's numbers: a call the emulator answers as already canceled is sent five
// times in all, 200 ms apart.
const (
	allowanceTries = 5
	allowancePause = 200 * time.Millisecond
)

// errEmulatorCanceled is the emulator's answer, for the tests that stage it.
var errEmulatorCanceled = status.Error(codes.Canceled, "call already cancelled. Use ServerCallStreamObserver.setOnCancelHandler() to disable this exception")

// emulatorAllowance is the tests' allowance for one answer of the Firestore emulator, and
// nothing the service does. The emulator has answered a call whose context was alive with
// the status Canceled and the words "call already cancelled. Use
// ServerCallStreamObserver.setOnCancelHandler() to disable this exception". The words are
// the emulator's own: the Go client answers a context that ended with "context canceled",
// so a call answered in those words was alive on the client, and it was the emulator that
// took it for canceled. It has been seen on a write sent a moment after a listener on the
// same connection was dropped; on the write of a caller that took a write over from one
// whose context had ended, where the client had not begun that caller's own write, so the
// emulator had seen no canceled call on the connection; and on the first write of a
// connection, in the second in which the emulator ended a listener's stream. What brings it
// on is not known: canceling the call before a write on the same connection, before that
// call was sent or within a millisecond of sending it, did not bring it on in thousands of
// tries. It has not been seen on Firestore itself.
//
// The allowance sits on every connection the tests open to the emulator, beneath the
// interceptors a test adds itself, so a test that counts its calls still counts one. It
// sends a call answered so again after a pause, a few times, while the call's context is
// alive. A call whose own context has ended is its caller's and is answered as it was, and
// so is every other answer. The emulator may have made the write it answered so, and the
// second sending is then a second write: a test that bounds the wakes by the writes adds
// sentAgain to its bound.
type emulatorAllowance struct {
	tries int           // how many times a call is sent in all
	pause time.Duration // the wait before each sending after the first
	again atomic.Int64  // how many times a call was sent again
}

// newEmulatorAllowance returns the allowance with the package's numbers.
func newEmulatorAllowance() *emulatorAllowance {
	return &emulatorAllowance{tries: allowanceTries, pause: allowancePause}
}

// unary sends the call, and sends it again, after the pause, while the emulator answers it
// as already canceled, its context is alive and it has been sent fewer than tries times. A
// context that ends during the pause ends the wait. The last answer is returned as it is.
func (a *emulatorAllowance) unary(ctx context.Context, method string, req, reply any, conn *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	err := invoker(ctx, method, req, reply, conn, opts...)
	for sent := 1; sent < a.tries && emulatorCanceled(err) && ctx.Err() == nil; sent++ {
		select {
		case <-ctx.Done():
			return err
		case <-time.After(a.pause):
		}
		a.again.Add(1)
		err = invoker(ctx, method, req, reply, conn, opts...)
	}

	return err
}

// sentAgain is how many times the allowance has sent a call again.
func (a *emulatorAllowance) sentAgain() int {
	return int(a.again.Load())
}

// emulatorCanceled reports whether the answer is the emulator's "already canceled": the
// status Canceled in the emulator's own words, which the Go client never uses.
func emulatorCanceled(err error) bool {
	return status.Code(err) == codes.Canceled && strings.Contains(status.Convert(err).Message(), "call already cancelled")
}

// TestEmulatorAllowance pins the allowance for the emulator: it sends a call again only
// while the emulator answers it as already canceled and its context is alive, at most its
// tries in all, and passes every other answer on as it is.
func TestEmulatorAllowance(t *testing.T) {
	t.Parallel()

	canceledByClient := status.Error(codes.Canceled, "context canceled")
	refused := status.Error(codes.PermissionDenied, errCommitRefused)

	tests := []struct {
		name  string
		pause time.Duration
		// answers are the invoker's answers to the sendings of the call in turn; the last
		// answers every sending after it.
		answers []error
		// beforeAnswer is what the invoker does to the call's context before it answers;
		// nil does nothing.
		beforeAnswer func(end context.CancelFunc)
		want         error
		wantSent     int
		wantAgain    int
	}{
		{
			name:     "an answer of nil is passed on",
			pause:    time.Millisecond,
			answers:  []error{nil},
			want:     nil,
			wantSent: 1,
		},
		{
			name:      "the emulator's answer under a live context is sent again until it is answered",
			pause:     time.Millisecond,
			answers:   []error{errEmulatorCanceled, errEmulatorCanceled, nil},
			want:      nil,
			wantSent:  3,
			wantAgain: 2,
		},
		{
			name:      "after its tries the emulator's answer stands",
			pause:     time.Millisecond,
			answers:   []error{errEmulatorCanceled},
			want:      errEmulatorCanceled,
			wantSent:  5,
			wantAgain: 4,
		},
		{
			name:     "the client's own cancellation is not the emulator's",
			pause:    time.Millisecond,
			answers:  []error{canceledByClient},
			want:     canceledByClient,
			wantSent: 1,
		},
		{
			name:     "another refusal is passed on",
			pause:    time.Millisecond,
			answers:  []error{refused},
			want:     refused,
			wantSent: 1,
		},
		{
			name:    "a call whose context ended under it is not sent again",
			pause:   time.Millisecond,
			answers: []error{errEmulatorCanceled},
			beforeAnswer: func(end context.CancelFunc) {
				end()
			},
			want:     errEmulatorCanceled,
			wantSent: 1,
		},
		{
			name:    "a context that ends during the pause ends the wait",
			pause:   time.Minute,
			answers: []error{errEmulatorCanceled},
			beforeAnswer: func(end context.CancelFunc) {
				time.AfterFunc(20*time.Millisecond, end)
			},
			want:     errEmulatorCanceled,
			wantSent: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			allowance := &emulatorAllowance{tries: allowanceTries, pause: tt.pause}
			ctx, end := context.WithCancel(t.Context())
			defer end()
			var sent atomic.Int64
			invoker := func(context.Context, string, any, any, *grpc.ClientConn, ...grpc.CallOption) error {
				n := int(sent.Add(1))
				if tt.beforeAnswer != nil {
					tt.beforeAnswer(end)
				}

				return tt.answers[min(n, len(tt.answers))-1]
			}

			answer := make(chan error, 1)
			go func() {
				answer <- allowance.unary(ctx, "/google.firestore.v1.Firestore/Commit", nil, nil, nil, invoker)
			}()
			var err error
			select {
			case err = <-answer:
			case <-time.After(10 * time.Second):
				t.Fatalf("unary() did not return within ten seconds")
			}

			if !errors.Is(err, tt.want) {
				t.Errorf("unary() error = %v, want %v", err, tt.want)
			}
			if got := int(sent.Load()); got != tt.wantSent {
				t.Errorf("the call was sent %d times, want %d", got, tt.wantSent)
			}
			if got := allowance.sentAgain(); got != tt.wantAgain {
				t.Errorf("sentAgain() = %d, want %d", got, tt.wantAgain)
			}
		})
	}
}
