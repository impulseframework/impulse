package deployment

import (
	"bytes"
	"context"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/resource"
	database "github.com/impulseframework/impulse/resource/database/spanner"
	"github.com/impulseframework/impulse/session"
)

// fakeData stands in for an application's data level: the command hands it to the
// fields it was given, and touches nothing of it itself.
type fakeData struct{}

// recordedCommand is a Command over fakeData whose fields record each call, in order,
// with two auths: staff, which invites a first administrator, and members, which
// invites none. Nothing in it reaches a database.
type recordedCommand struct {
	*Command[*fakeData]
	calls []string
	// open is what Open does once it has recorded its call; nil opens at once.
	open func(ctx context.Context) error
	// invited is what the staff auth's invitations answer with.
	invited    *session.FirstAdministrator
	inviteErr  error
	seededErr  error
	settingsDB string
}

func newRecordedCommand() *recordedCommand {
	r := &recordedCommand{
		invited:    &session.FirstAdministrator{Outcome: session.FirstAdministratorRoleHeld},
		settingsDB: "harbor",
	}
	staff := &Administrator{
		Email: "ada@lakeside.example",
		Invite: func(context.Context, string) (*session.FirstAdministrator, error) {
			r.calls = append(r.calls, "invite staff")

			return r.invited, r.inviteErr
		},
		Reinvite: func(context.Context, string) (*session.FirstAdministrator, error) {
			r.calls = append(r.calls, "reinvite staff")

			return r.invited, r.inviteErr
		},
	}
	r.Command = &Command[*fakeData]{
		Database: func(context.Context) (database.Settings, error) {
			r.calls = append(r.calls, "database")

			return database.Settings{ProjectID: "fleet", InstanceID: "harbor-instance", DatabaseName: r.settingsDB}, nil
		},
		Open: func(ctx context.Context) (*fakeData, error) {
			r.calls = append(r.calls, "open")
			if r.open != nil {
				if err := r.open(ctx); err != nil {
					return nil, err
				}
			}

			return &fakeData{}, nil
		},
		Close: func(*fakeData) {
			r.calls = append(r.calls, "close")
		},
		Resource: func(*fakeData) resource.Client {
			return nil
		},
		Auths: []Auth[*fakeData]{
			{
				Name:          "staff",
				Engine:        func(*fakeData) *access.Client { return nil },
				Administrator: func(*fakeData) *Administrator { return staff },
			},
			{Name: "members", Engine: func(*fakeData) *access.Client { return nil }},
		},
		Seeded: func(_ context.Context, _ *fakeData, out io.Writer) error {
			r.calls = append(r.calls, "seeded")
			_, _ = io.WriteString(out, "seeded the cast\n")

			return r.seededErr
		},
	}

	return r
}

// recordSteps gives r's command steps on the database that record their calls on r,
// and a deadline armed with arm (time.AfterFunc where nil).
func recordSteps(r *recordedCommand, arm func(d time.Duration, f func()) *time.Timer) {
	if arm == nil {
		arm = time.AfterFunc
	}
	r.steps = &steps{
		migrateSchema: func(context.Context, database.Settings) error {
			r.calls = append(r.calls, "migrate schema")

			return nil
		},
		seedDevelopmentData: func(context.Context, database.Settings) error {
			r.calls = append(r.calls, "seed development data")

			return nil
		},
		checkRoles: func(_ context.Context, _ *access.Client, name string) error {
			r.calls = append(r.calls, "check roles "+name)

			return nil
		},
		migrateFeatures: func(context.Context, resource.Client, []resource.FeatureDeclaration) error {
			r.calls = append(r.calls, "migrate features")

			return nil
		},
		afterFunc: arm,
	}
}

// TestCommand_refusals holds what the command refuses before it reads the database's
// settings, each answered 2 with its sentence on stderr, and the help, answered 0.
func TestCommand_refusals(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		args []string
		// noAdministrators gives the command auths that invite no first administrator.
		noAdministrators bool
		wantCode         int
		wantErr          string
	}{
		{name: "a force with the seed", args: []string{"-force", "1", "-seed"}, wantCode: exitRefused, wantErr: "-force and -force-data apply no migration: -seed cannot go with them"},
		{name: "a data force with the seed", args: []string{"-force-data", "1", "-seed"}, wantCode: exitRefused, wantErr: "-force and -force-data apply no migration: -seed cannot go with them"},
		{name: "a force with the report", args: []string{"-force", "1", "-version"}, wantCode: exitRefused, wantErr: "-version reports and -force changes: give one or the other"},
		{name: "the report with the seed", args: []string{"-version", "-seed"}, wantCode: exitRefused, wantErr: "-version applies no migration: -seed cannot go with it"},
		{name: "a force without a value", args: []string{"-force"}, wantCode: exitRefused, wantErr: "flag needs an argument: -force"},
		{name: "a force with a non-integer", args: []string{"-force", "two"}, wantCode: exitRefused, wantErr: `"two" is not a version: an integer 0 or above, or -1 for no version`},
		{name: "a force below -1", args: []string{"-force", "-2"}, wantCode: exitRefused, wantErr: `"-2" is not a version: an integer 0 or above, or -1 for no version`},
		{name: "a retirement with another flag", args: []string{"-retire-secret", "APP_SECRET_KEY_1", "-seed"}, wantCode: exitRefused, wantErr: "-retire-secret applies no migration and reports no version: it goes with no other flag"},
		{name: "a retirement without its variable", args: []string{"-retire-secret"}, wantCode: exitRefused, wantErr: "flag needs an argument: -retire-secret"},
		{name: "a fresh invitation with another flag", args: []string{"-reinvite-administrator", "staff", "-version"}, wantCode: exitRefused, wantErr: "-reinvite-administrator applies no migration and reports no version: it goes with no other flag"},
		{name: "a fresh invitation with a retirement", args: []string{"-reinvite-administrator", "staff", "-retire-secret", "APP_SECRET_KEY_1"}, wantCode: exitRefused, wantErr: "-reinvite-administrator applies no migration and reports no version: it goes with no other flag"},
		{name: "a fresh invitation for an auth that invites none", args: []string{"-reinvite-administrator", "members"}, wantCode: exitRefused, wantErr: "-reinvite-administrator members: no auth of that name invites a first administrator; name one of staff"},
		{name: "a fresh invitation for an auth that does not exist", args: []string{"-reinvite-administrator", "partners"}, wantCode: exitRefused, wantErr: "-reinvite-administrator partners: no auth of that name invites a first administrator; name one of staff"},
		{name: "a fresh invitation without its auth", args: []string{"-reinvite-administrator"}, wantCode: exitRefused, wantErr: "flag needs an argument: -reinvite-administrator"},
		{name: "no fresh invitation where no auth invites a first administrator", args: []string{"-reinvite-administrator", "staff"}, noAdministrators: true, wantCode: exitRefused, wantErr: "flag provided but not defined: -reinvite-administrator"},
		{name: "a stray argument", args: []string{"now"}, wantCode: exitRefused, wantErr: `the command takes no argument: "now"`},
		{name: "the help gives the time a run gives the database to answer", args: []string{"-h"}, wantCode: 0, wantErr: "Every run but -version and a force opens the application's data and gives the database one minute to answer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newRecordedCommand()
			if tt.noAdministrators {
				r.Auths[0].Administrator = nil
			}

			var stdout, stderr bytes.Buffer
			if code := r.Execute(t.Context(), tt.args, &stdout, &stderr); code != tt.wantCode {
				t.Errorf("Execute(%v) = %d, want %d; stderr:\n%s", tt.args, code, tt.wantCode, stderr.String())
			}
			if !strings.Contains(stderr.String(), tt.wantErr) {
				t.Errorf("Execute(%v) stderr = %q, want it to say %q", tt.args, stderr.String(), tt.wantErr)
			}
			if stdout.Len() != 0 || len(r.calls) != 0 {
				t.Errorf("Execute(%v) wrote %q and called %v, want nothing: the arguments are read before anything else", tt.args, stdout.String(), r.calls)
			}
		})
	}
}

// TestCommand_missingField holds a command missing what every run opens the database and
// the data level with to a refusal that names the field, before anything is read.
func TestCommand_missingField(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		field string
		unset func(c *Command[*fakeData])
	}{
		{field: "Database", unset: func(c *Command[*fakeData]) { c.Database = nil }},
		{field: "Open", unset: func(c *Command[*fakeData]) { c.Open = nil }},
		{field: "Close", unset: func(c *Command[*fakeData]) { c.Close = nil }},
		{field: "Resource", unset: func(c *Command[*fakeData]) { c.Resource = nil }},
	} {
		t.Run(tt.field, func(t *testing.T) {
			t.Parallel()
			r := newRecordedCommand()
			tt.unset(r.Command)

			var stdout, stderr bytes.Buffer
			if code := r.Execute(t.Context(), []string{"-version"}, &stdout, &stderr); code != exitRefused {
				t.Errorf("Execute() = %d, want %d", code, exitRefused)
			}
			if want := "the migrate command was given no " + tt.field + ": set deployment.Command." + tt.field + "\n"; stderr.String() != want {
				t.Errorf("stderr = %q, want %q", stderr.String(), want)
			}
			if len(r.calls) != 0 {
				t.Errorf("Execute() called %v, want nothing", r.calls)
			}
		})
	}
}

// TestCommand_migrate holds the release's steps to their order: the schema, the
// development seed under -seed, the data level, every auth's role check in the order the
// command lists them, the application's own seed under -seed, the first administrator of
// each auth that invites one, the feature flags, and the data level closed. Without
// -seed neither seed runs; a release that cannot invite for want of a mailbox says the
// hand step and stops before the feature flags.
func TestCommand_migrate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		args      []string
		inviteErr error
		wantCode  int
		wantCalls []string
		wantOut   string
		wantErr   string
	}{
		{
			name:     "with the seed",
			args:     []string{"-seed"},
			wantCode: 0,
			wantCalls: []string{
				"database", "migrate schema", "seed development data", "open", "check roles staff", "check roles members",
				"seeded", "invite staff", "migrate features", "close",
			},
			wantOut: "seeded the cast\nSomebody holds the Super Administrator role in the staff auth: no first administrator invited\n",
		},
		{
			name:     "without the seed",
			wantCode: 0,
			wantCalls: []string{
				"database", "migrate schema", "open", "check roles staff", "check roles members", "invite staff", "migrate features", "close",
			},
			wantOut: "Somebody holds the Super Administrator role in the staff auth: no first administrator invited\n",
		},
		{
			name:      "an invitation refused for want of a mailbox",
			inviteErr: errors.Wrap(session.ErrFirstAdministratorNoMailbox, "the staff auth's first administrator (APP_STAFF_ADMINISTRATOR)"),
			wantCode:  exitFailed,
			wantCalls: []string{"database", "migrate schema", "open", "check roles staff", "check roles members", "invite staff", "close"},
			wantErr:   "staff.Auth.InviteAdministrator(): give the environment its mailbox before this release, the deployment's hand step for the mailbox: name the mailbox (APP_MAIL_MAILBOX) and add its app password (the secret APP_MAIL_APP_PASSWORD), then run the release again",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newRecordedCommand()
			r.inviteErr = tt.inviteErr
			recordSteps(r, nil)

			var stdout, stderr bytes.Buffer
			if code := r.Execute(t.Context(), tt.args, &stdout, &stderr); code != tt.wantCode {
				t.Errorf("Execute(%v) = %d, want %d; stderr:\n%s", tt.args, code, tt.wantCode, stderr.String())
			}
			if !slices.Equal(r.calls, tt.wantCalls) {
				t.Errorf("Execute(%v) ran %v, want %v", tt.args, r.calls, tt.wantCalls)
			}
			if stdout.String() != tt.wantOut {
				t.Errorf("stdout = %q, want %q", stdout.String(), tt.wantOut)
			}
			if !strings.Contains(stderr.String(), tt.wantErr) {
				t.Errorf("stderr = %q, want it to say %q", stderr.String(), tt.wantErr)
			}
		})
	}
}

// TestCommand_reinvite holds -reinvite-administrator to the named auth's fresh invitation
// over the data level, and nothing migrated.
func TestCommand_reinvite(t *testing.T) {
	t.Parallel()
	r := newRecordedCommand()
	r.invited = &session.FirstAdministrator{Outcome: session.FirstAdministratorInvited, Email: "ada@lakeside.example", ExpiresAt: time.Date(2026, time.December, 14, 9, 0, 0, 0, time.UTC)}
	recordSteps(r, nil)

	var stdout, stderr bytes.Buffer
	if code := r.Execute(t.Context(), []string{"-reinvite-administrator", "staff"}, &stdout, &stderr); code != 0 {
		t.Fatalf("Execute() = %d; stderr:\n%s", code, stderr.String())
	}
	if want := []string{"database", "open", "reinvite staff", "close"}; !slices.Equal(r.calls, want) {
		t.Errorf("Execute() ran %v, want %v", r.calls, want)
	}
	if want := "Invited the staff auth's first administrator: the invitation was mailed to ada@lakeside.example and runs out 2026-12-14T09:00:00Z\n"; stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
}

// TestCommand_reachDeadline holds every run that opens the data level to the minute its
// help gives the database to answer: a data level that does not open by then stops the
// run with the sentence that names the database and its instance. The deadline is held
// to its length and armed at once, so the case does not wait the minute out.
func TestCommand_reachDeadline(t *testing.T) {
	t.Parallel()
	arm := func(d time.Duration, f func()) *time.Timer {
		if d != time.Minute {
			t.Errorf("the command armed its deadline at %s, want %s", d, time.Minute)
		}

		return time.AfterFunc(10*time.Millisecond, f)
	}
	for _, args := range [][]string{nil, {"-reinvite-administrator", "staff"}, {"-retire-secret", "APP_SECRET_KEY_1"}} {
		r := newRecordedCommand()
		recordSteps(r, arm)
		r.settingsDB = "nothing-here"
		r.open = func(ctx context.Context) error {
			<-ctx.Done()

			return errors.Wrap(ctx.Err(), "the data level waited on the database")
		}

		var stdout, stderr bytes.Buffer
		done := make(chan int, 1)
		go func() {
			done <- r.Execute(t.Context(), args, &stdout, &stderr)
		}()
		select {
		case code := <-done:
			if code != exitFailed {
				t.Errorf("Execute(%v) = %d, want %d", args, code, exitFailed)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("Execute(%v) was still running after ten seconds: the command has no deadline of its own for a database that does not answer", args)
		}
		if want := "the database nothing-here on the instance harbor-instance could not be opened within one minute, so the run stopped: check that both exist and that the environment names them"; !strings.Contains(stderr.String(), want) {
			t.Errorf("Execute(%v) stderr = %q, want it to say %q", args, stderr.String(), want)
		}
	}
}
