package spanner

import (
	"testing"
	"time"

	"github.com/impulseframework/impulse/session/internal/dbtype"
	"github.com/impulseframework/impulse/session/sessionstorage/internal/drivertest"
)

// TestAuth_mailLinksByAddressNameTheirIndex holds that the read of an address's live links
// goes through the index it names, and through no other: on a database whose mail links
// table lacks that index, the read answers an error.
func TestAuth_mailLinksByAddressNameTheirIndex(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	conn, err := prepareDatabase(ctx, t, append(authSources(drivertest.Auth), "file://testdata/auth_test/no_mail_links_by_address")...)
	if err != nil {
		t.Fatalf("prepareDatabase() error = %v", err)
	}
	d := NewSessionStorageDriver(conn.Client)
	d.EnableAuth()

	if links, err := d.LiveMailLinksByEmail(ctx, dbtype.MailLinkInvitation, "dana@example.com", time.Now()); err == nil {
		t.Errorf("LiveMailLinksByEmail() on a table without the index = %v, nil; want the database's refusal of the index the statement names", links)
	}
}
