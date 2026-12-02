package postgres

import (
	"testing"

	"github.com/go-playground/errors/v5"
	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestUsernameIndexFollowsUserTable(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		table string
		want  string
	}{
		{name: "the default table", table: "SessionUsers", want: "SessionUsers_NormalizedUsername_idx"},
		{name: "a group's own table", table: "PartnerSessionUsers", want: "PartnerSessionUsers_NormalizedUsername_idx"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := &SessionStorageDriver{}
			if err := s.SetUserTableName(tt.table); err != nil {
				t.Fatalf("SetUserTableName() error = %v", err)
			}
			if got := s.usernameIndex(); got != tt.want {
				t.Errorf("usernameIndex() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestUsernameConflict holds a username conflict to both of the user table's unique
// indexes on the name: a name that repeats as written repeats normalized too, and the
// database names either index in its refusal.
func TestUsernameConflict(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "the normalized name's index", err: &pgconn.PgError{Code: pgerrcode.UniqueViolation, ConstraintName: "PartnerSessionUsers_NormalizedUsername_idx"}, want: true},
		{name: "the exact name's index", err: &pgconn.PgError{Code: pgerrcode.UniqueViolation, ConstraintName: "PartnerSessionUsers_Username_idx"}, want: true},
		{name: "the exact name's index, wrapped", err: errors.Wrap(&pgconn.PgError{Code: pgerrcode.UniqueViolation, ConstraintName: "PartnerSessionUsers_Username_idx"}, "pgx.Tx.Exec()"), want: true},
		{name: "the address index is no username conflict", err: &pgconn.PgError{Code: pgerrcode.UniqueViolation, ConstraintName: "PartnerSessionUsers_NormalizedEmail_idx"}, want: false},
		{name: "another table's index of the same suffix", err: &pgconn.PgError{Code: pgerrcode.UniqueViolation, ConstraintName: "StaffSessionUsers_Username_idx"}, want: false},
		{name: "another code naming the index", err: &pgconn.PgError{Code: pgerrcode.ForeignKeyViolation, ConstraintName: "PartnerSessionUsers_Username_idx"}, want: false},
		{name: "an error that is not PostgreSQL's", err: errors.New("context canceled"), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := &SessionStorageDriver{}
			if err := s.SetUserTableName("PartnerSessionUsers"); err != nil {
				t.Fatalf("SetUserTableName() error = %v", err)
			}
			if got := s.isUsernameConflict(tt.err); got != tt.want {
				t.Errorf("isUsernameConflict() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTableNameSettersValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		set  func(s *SessionStorageDriver, name string) error
		get  func(s *SessionStorageDriver) string
	}{
		{name: "SetSessionTableName", set: (*SessionStorageDriver).SetSessionTableName, get: func(s *SessionStorageDriver) string { return s.sessionTableName }},
		{name: "SetUserTableName", set: (*SessionStorageDriver).SetUserTableName, get: func(s *SessionStorageDriver) string { return s.userTableName }},
		{name: "SetIdentitiesTableName", set: (*SessionStorageDriver).SetIdentitiesTableName, get: func(s *SessionStorageDriver) string { return s.identitiesTableName }},
		{name: "SetPendingSignInsTableName", set: (*SessionStorageDriver).SetPendingSignInsTableName, get: func(s *SessionStorageDriver) string { return s.pendingTableName }},
		{name: "SetTokensTableName", set: (*SessionStorageDriver).SetTokensTableName, get: func(s *SessionStorageDriver) string { return s.tokensTableName }},
		{name: "SetDeviceCodesTableName", set: (*SessionStorageDriver).SetDeviceCodesTableName, get: func(s *SessionStorageDriver) string { return s.deviceCodesTableName }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := NewSessionStorageDriver(nil)
			before := tt.get(s)
			if err := tt.set(s, `Staff"; DROP TABLE`); err == nil {
				t.Errorf("%s() with a name that is not an identifier error = nil, want a refusal", tt.name)
			}
			if got := tt.get(s); got != before {
				t.Errorf("%s() changed the name to %q on a refusal, want %q kept", tt.name, got, before)
			}
			if err := tt.set(s, "Group_Table2"); err != nil {
				t.Errorf("%s() with an identifier error = %v", tt.name, err)
			}
		})
	}
}
