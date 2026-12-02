package live

import (
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// TestFake_Unregister pins that the fake takes back one subscription, found by its id
// whatever domain and expiry it is handed with, and leaves every other one, the same
// tab's and the same row's in another tab among them; that taking back one the fake
// does not hold is no failure; and that Err is the answer and deletes nothing.
func TestFake_Unregister(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	first := Subscription{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Key: "s1", Expiry: at}
	others := []Subscription{
		{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Key: "s2", Expiry: at},
		{Principal: "crew|dispatcher", Tab: "tab-1", Resource: "Ships", Domain: "anvil", Expiry: at},
		{Principal: "crew|dispatcher", Tab: "tab-2", Resource: "Ships", Key: "s1", Expiry: at},
		{Principal: "crew|bosun", Tab: "tab-1", Resource: "Ships", Key: "s1", Expiry: at},
	}
	// handed is the first subscription as a read hands it back: with the request's
	// domain and another expiry, neither of which is part of its id.
	handed := first
	handed.Domain = "anvil"
	handed.Expiry = at.Add(time.Hour)

	tests := []struct {
		name    string
		err     error
		times   int
		wantErr error
		want    []Subscription
	}{
		{
			name:  "the one subscription goes and the other four stay",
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
				err := fake.Unregister(t.Context(), handed)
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
