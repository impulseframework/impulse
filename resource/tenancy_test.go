package resource

// These tests pin the create-path half of structural row tenancy (design plan
// §06): the bare-column tenant key is stamped from the request's domain
// partition at decode, and only there — global requests, join-path bindings,
// and hand-built patch sets are untouched.

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/accesstypes"
)

const tenancyTestResource = accesstypes.Resource("tenancyResources")

type tenancyResource struct {
	ID        impulse.UUID `spanner:"Id"`
	StationID string       `spanner:"StationId"`
	Name      string       `spanner:"Name"`
}

func (tenancyResource) Resource() accesstypes.Resource { return tenancyTestResource }

func (tenancyResource) DefaultConfig() Config { return Config{} }

type tenancyCreateRequest struct {
	ID        impulse.UUID `json:"id"   perm:"-"`
	StationID string       `json:"-"`
	Name      string       `json:"name"`
}

func tenancyCollection(t *testing.T, domain *DomainBindingData) *GeneratedCollection {
	t.Helper()

	g, err := NewGeneratedCollection(CollectionData{Resources: []CollectionResource{{
		Name:        tenancyTestResource,
		Scope:       accesstypes.DomainPermissionScope,
		Permissions: []accesstypes.Permission{accesstypes.Create},
		Domain:      domain,
	}}})
	if err != nil {
		t.Fatalf("NewGeneratedCollection() error = %v", err)
	}

	return g
}

func TestPatchSet_stampTenantKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		collection func(t *testing.T) *GeneratedCollection
		scope      accesstypes.Scope
		wantSet    bool
		wantValue  any
	}{
		{
			name: "bare-column binding stamps the request's domain",
			collection: func(t *testing.T) *GeneratedCollection {
				return tenancyCollection(t, &DomainBindingData{Column: "StationId"})
			},
			scope:     accesstypes.DomainScope("station-alpha"),
			wantSet:   true,
			wantValue: "station-alpha",
		},
		{
			name: "global request stamps nothing",
			collection: func(t *testing.T) *GeneratedCollection {
				return tenancyCollection(t, &DomainBindingData{Column: "StationId"})
			},
			scope: accesstypes.GlobalScope(),
		},
		{
			name: "join-path binding has no local column to stamp",
			collection: func(t *testing.T) *GeneratedCollection {
				return tenancyCollection(t, &DomainBindingData{Column: "ParentId", Path: []BindingHop{{Table: "Parents", JoinColumn: "Id", Column: "StationId"}}})
			},
			scope: accesstypes.DomainScope("station-alpha"),
		},
		{
			name:       "resource without a domain binding stamps nothing",
			collection: func(t *testing.T) *GeneratedCollection { return tenancyCollection(t, nil) },
			scope:      accesstypes.DomainScope("station-alpha"),
		},
		{
			name:       "patch set without a collection stamps nothing",
			collection: func(*testing.T) *GeneratedCollection { return nil },
			scope:      accesstypes.DomainScope("station-alpha"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rSet, err := NewSet[tenancyResource, tenancyCreateRequest](accesstypes.Create)
			if err != nil {
				t.Fatalf("NewSet() error = %v", err)
			}

			p := NewPatchSet(NewMetadata[tenancyResource]()).
				Set("Name", "dock four").
				SetPatchType(CreatePatchType)
			p.querySet.collection = tt.collection(t)
			p.EnableUserPermissionEnforcement(rSet, renderStubPermissions{}, tt.scope, accesstypes.Create)

			if err := p.stampTenantKey(); err != nil {
				t.Fatalf("stampTenantKey() error = %v", err)
			}

			if got := p.IsSet("StationID"); got != tt.wantSet {
				t.Fatalf("IsSet(StationID) = %v, want %v", got, tt.wantSet)
			}
			if tt.wantSet {
				if got := p.Get("StationID"); got != tt.wantValue {
					t.Errorf("Get(StationID) = %v (%T), want %v", got, got, tt.wantValue)
				}
			}
		})
	}
}

const (
	accountRowsResource   = accesstypes.Resource("accountRows")
	accountUUIDsResource  = accesstypes.Resource("accountUUIDRows")
	accountCallerUUIDText = "6f1e2d3c-4b5a-4968-8778-695a4b3c2d1e"
)

type accountRow struct {
	ID     impulse.UUID `spanner:"Id"`
	UserID string       `spanner:"UserId"`
	Name   string       `spanner:"Name"`
}

func (accountRow) Resource() accesstypes.Resource { return accountRowsResource }

func (accountRow) DefaultConfig() Config { return Config{} }

type accountRowRequest struct {
	ID     impulse.UUID `json:"id"     perm:"-"`
	UserID string       `json:"userId"`
	Name   string       `json:"name"`
}

type accountUUIDRow struct {
	ID     impulse.UUID `spanner:"Id"`
	UserID impulse.UUID `spanner:"UserId"`
	Name   string       `spanner:"Name"`
}

func (accountUUIDRow) Resource() accesstypes.Resource { return accountUUIDsResource }

func (accountUUIDRow) DefaultConfig() Config { return Config{} }

type accountUUIDRowRequest struct {
	ID     impulse.UUID `json:"id"     perm:"-"`
	UserID impulse.UUID `json:"userId"`
	Name   string       `json:"name"`
}

// accountCallerPermissions answers as renderStubPermissions does, for the caller user.
type accountCallerPermissions struct {
	renderStubPermissions
	user accesstypes.User
}

func (p accountCallerPermissions) User() accesstypes.User { return p.user }

// accountCollection registers res as a table of the whole application; marked, its rows
// each belong to one account of the crew auth, named by UserId.
func accountCollection(t *testing.T, res accesstypes.Resource, marked bool) *GeneratedCollection {
	t.Helper()

	data := CollectionResource{
		Name:        res,
		Scope:       accesstypes.GlobalPermissionScope,
		Permissions: []accesstypes.Permission{accesstypes.Create, accesstypes.Update},
	}
	if marked {
		data.Attributes = []AttributeData{{Name: AccountAttribute, Column: "UserId", Type: AttributeTypeString}}
		data.Account = &AccountBindingData{Column: "UserId", Auth: "crew"}
	}
	g, err := NewGeneratedCollection(CollectionData{Resources: []CollectionResource{data}})
	if err != nil {
		t.Fatalf("NewGeneratedCollection() error = %v", err)
	}

	return g
}

// TestDecoder_stampsAccountKey pins the create of a row of a table whose rows each belong
// to one account: the decoder writes the caller into the account column, whatever the body
// says of that field, for a column of text and for a column of impulse.UUID; an update is
// left as its body has it; a table that is not marked is decoded as before; and a create
// whose request names no account is refused.
func TestDecoder_stampsAccountKey(t *testing.T) {
	t.Parallel()

	callerUUID, err := impulse.UUIDFromString(accountCallerUUIDText)
	if err != nil {
		t.Fatalf("impulse.UUIDFromString() error = %v", err)
	}

	type decoded interface {
		IsSet(accesstypes.Field) bool
		Get(accesstypes.Field) any
	}
	decodeText := func(t *testing.T, marked bool, user accesstypes.User, perm accesstypes.Permission, body string) (decoded, error) {
		t.Helper()

		rSet, err := NewSet[accountRow, accountRowRequest](accesstypes.Create, accesstypes.Update)
		if err != nil {
			t.Fatalf("NewSet() error = %v", err)
		}
		decoder, err := NewDecoder[accountRow, accountRowRequest](rSet)
		if err != nil {
			t.Fatalf("NewDecoder() error = %v", err)
		}
		decoder.collection = accountCollection(t, accountRowsResource, marked)
		method := http.MethodPost
		if perm == accesstypes.Update {
			method = http.MethodPatch
		}
		req := httptest.NewRequestWithContext(t.Context(), method, "/", strings.NewReader(body))

		return decoder.Decode(req, accountCallerPermissions{user: user}, accesstypes.GlobalScope(), perm)
	}
	decodeUUID := func(t *testing.T, user accesstypes.User, body string) (decoded, error) {
		t.Helper()

		rSet, err := NewSet[accountUUIDRow, accountUUIDRowRequest](accesstypes.Create, accesstypes.Update)
		if err != nil {
			t.Fatalf("NewSet() error = %v", err)
		}
		decoder, err := NewDecoder[accountUUIDRow, accountUUIDRowRequest](rSet)
		if err != nil {
			t.Fatalf("NewDecoder() error = %v", err)
		}
		decoder.collection = accountCollection(t, accountUUIDsResource, true)
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(body))

		return decoder.Decode(req, accountCallerPermissions{user: user}, accesstypes.GlobalScope(), accesstypes.Create)
	}

	tests := []struct {
		name      string
		decode    func(t *testing.T) (decoded, error)
		wantSet   bool
		wantValue any
		wantErr   string
	}{
		{
			name: "a create of a text column carries the caller",
			decode: func(t *testing.T) (decoded, error) {
				return decodeText(t, true, "dana", accesstypes.Create, `{"name":"overdue"}`)
			},
			wantSet:   true,
			wantValue: "dana",
		},
		{
			name: "a create that names another account carries the caller",
			decode: func(t *testing.T) (decoded, error) {
				return decodeText(t, true, "dana", accesstypes.Create, `{"name":"overdue","userId":"sam"}`)
			},
			wantSet:   true,
			wantValue: "dana",
		},
		{
			name: "a create of an impulse.UUID column carries the caller",
			decode: func(t *testing.T) (decoded, error) {
				return decodeUUID(t, accountCallerUUIDText, `{"name":"overdue","userId":"0b1c2d3e-4f5a-4b6c-8d7e-9f0a1b2c3d4e"}`)
			},
			wantSet:   true,
			wantValue: callerUUID,
		},
		{
			name: "an update is left as its body has it",
			decode: func(t *testing.T) (decoded, error) {
				return decodeText(t, true, "dana", accesstypes.Update, `{"name":"overdue"}`)
			},
		},
		{
			name: "a create of a table that is not marked is decoded as before",
			decode: func(t *testing.T) (decoded, error) {
				return decodeText(t, false, "dana", accesstypes.Create, `{"name":"overdue","userId":"sam"}`)
			},
			wantSet:   true,
			wantValue: "sam",
		},
		{
			name: "a create whose request names no account is refused",
			decode: func(t *testing.T) (decoded, error) {
				return decodeText(t, true, "", accesstypes.Create, `{"name":"overdue"}`)
			},
			wantErr: "creating a accountRows: the request names no account, and a row of accountRows belongs to the account that creates it",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			p, err := tt.decode(t)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Decode() error = %v, want it to contain %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("Decode() error = %v", err)
			}
			if got := p.IsSet("UserID"); got != tt.wantSet {
				t.Fatalf("IsSet(UserID) = %v, want %v", got, tt.wantSet)
			}
			if tt.wantSet {
				if got := p.Get("UserID"); got != tt.wantValue {
					t.Errorf("Get(UserID) = %v (%T), want %v", got, got, tt.wantValue)
				}
			}
		})
	}
}

// TestQuerySet_stmt_tenancyPredicate pins the read-path resource rule: a
// partitioned request's statement carries the tenant predicate whether or not
// conditional grants exist — bare column as a direct comparison, join path as
// nested correlated EXISTS — and a global request carries none.
func TestQuerySet_stmt_tenancyPredicate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		domain     *DomainBindingData
		scope      accesstypes.Scope
		wantSQL    string
		wantParams map[string]any
		wantErr    string
	}{
		{
			name:       "bare-column binding filters on the tenant column",
			domain:     &DomainBindingData{Column: "StationId"},
			scope:      accesstypes.DomainScope("station-alpha"),
			wantSQL:    "SELECT Id, StationId, Name FROM tenancyResources WHERE (`tenancyResources`.`StationId` = @domain)",
			wantParams: map[string]any{"domain": "station-alpha"},
		},
		{
			name:   "join-path binding filters through correlated EXISTS",
			domain: &DomainBindingData{Column: "ParentId", Path: []BindingHop{{Table: "Parents", JoinColumn: "Id", Column: "StationId"}}},
			scope:  accesstypes.DomainScope("station-alpha"),
			wantSQL: "SELECT Id, StationId, Name FROM tenancyResources " +
				"WHERE (EXISTS (SELECT 1 FROM `Parents` `ca1` WHERE `ca1`.`Id` = `tenancyResources`.`ParentId` AND `ca1`.`StationId` = @domain))",
			wantParams: map[string]any{"domain": "station-alpha"},
		},
		{
			name:       "global request renders no tenant predicate",
			domain:     &DomainBindingData{Column: "StationId"},
			scope:      accesstypes.GlobalScope(),
			wantSQL:    "SELECT Id, StationId, Name FROM tenancyResources",
			wantParams: map[string]any{},
		},
		{
			name:    "partitioned request over a binding-less resource fails loud",
			domain:  nil,
			scope:   accesstypes.DomainScope("station-alpha"),
			wantErr: "no domain binding",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rSet, err := NewSet[tenancyResource, tenancyCreateRequest](accesstypes.Create)
			if err != nil {
				t.Fatalf("NewSet() error = %v", err)
			}

			q := NewQuerySet(NewMetadata[tenancyResource]())
			q.collection = tenancyCollection(t, tt.domain)
			q.EnableUserPermissionEnforcement(rSet, renderStubPermissions{}, tt.scope, accesstypes.Read)
			for _, field := range []accesstypes.Field{"ID", "StationID", "Name"} {
				q.AddField(field)
			}

			stmt, err := q.stmt(SpannerDBType)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("QuerySet.stmt() error = %v, want containing %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("QuerySet.stmt() error = %v", err)
			}
			if got := normalizeSQL(stmt.SQL); got != tt.wantSQL {
				t.Errorf("QuerySet.stmt() SQL =\n%s\nwant\n%s", got, tt.wantSQL)
			}
			if diff := cmp.Diff(tt.wantParams, stmt.Params); diff != "" {
				t.Errorf("QuerySet.stmt() params mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestPatchSet_mutationTenancy_bare pins the write-path obligations of a
// bare-column binding: update and delete locate their row within the tenant
// predicate even with zero conditional grants (the check-SELECT becomes
// unconditional — pure RBAC no longer pays zero queries on partitioned
// mutations), creates are verified against the stamp, re-tenanting is
// unrepresentable, and upsert fails closed.
func TestPatchSet_mutationTenancy_bare(t *testing.T) {
	t.Parallel()

	id := mustUUIDFromString("8a6570c8-1e51-4870-9def-3f68d0447d09")

	tests := []struct {
		name        string
		patchType   PatchType
		scope       accesstypes.Scope
		set         map[accesstypes.Field]any
		wantNil     bool
		wantNoQuery bool
		wantSQL     string
		wantParams  map[string]any
		wantErr     string
	}{
		{
			name:      "pure-RBAC update locates the row within the tenant predicate",
			patchType: UpdatePatchType,
			scope:     accesstypes.DomainScope("station-alpha"),
			set:       map[accesstypes.Field]any{"Name": "dock four"},
			wantSQL:   "SELECT TRUE AS g0 FROM tenancyResources WHERE `Id` = @_id AND (`tenancyResources`.`StationId` = @domain)",
			wantParams: map[string]any{
				"_id":    id,
				"domain": "station-alpha",
			},
		},
		{
			name:      "pure-RBAC delete locates the row within the tenant predicate",
			patchType: DeletePatchType,
			scope:     accesstypes.DomainScope("station-alpha"),
			wantSQL:   "SELECT TRUE AS g0 FROM tenancyResources WHERE `Id` = @_id AND (`tenancyResources`.`StationId` = @domain)",
			wantParams: map[string]any{
				"_id":    id,
				"domain": "station-alpha",
			},
		},
		{
			name:        "create with the stamped tenant key needs no query",
			patchType:   CreatePatchType,
			scope:       accesstypes.DomainScope("station-alpha"),
			set:         map[accesstypes.Field]any{"StationID": "station-alpha", "Name": "dock four"},
			wantNoQuery: true,
		},
		{
			name:      "create without its tenant key fails loud",
			patchType: CreatePatchType,
			scope:     accesstypes.DomainScope("station-alpha"),
			set:       map[accesstypes.Field]any{"Name": "dock four"},
			wantErr:   "must carry its tenant key",
		},
		{
			name:      "create with a foreign tenant key fails loud",
			patchType: CreatePatchType,
			scope:     accesstypes.DomainScope("station-alpha"),
			set:       map[accesstypes.Field]any{"StationID": "station-beta", "Name": "dock four"},
			wantErr:   "does not equal the request partition",
		},
		{
			name:      "update proposing a foreign tenant key fails loud",
			patchType: UpdatePatchType,
			scope:     accesstypes.DomainScope("station-alpha"),
			set:       map[accesstypes.Field]any{"StationID": "station-beta"},
			wantErr:   "does not equal the request partition",
		},
		{
			name:      "upsert on a partitioned resource fails closed",
			patchType: CreateOrUpdatePatchType,
			scope:     accesstypes.DomainScope("station-alpha"),
			set:       map[accesstypes.Field]any{"Name": "dock four"},
			wantErr:   "cannot enforce an insert-or-update",
		},
		{
			name:      "global request has no tenancy obligation",
			patchType: UpdatePatchType,
			scope:     accesstypes.GlobalScope(),
			set:       map[accesstypes.Field]any{"Name": "dock four"},
			wantNil:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rSet, err := NewSet[tenancyResource, tenancyCreateRequest](accesstypes.Create, accesstypes.Update, accesstypes.Delete)
			if err != nil {
				t.Fatalf("NewSet() error = %v", err)
			}

			p := NewPatchSet(NewMetadata[tenancyResource]()).
				SetKey("ID", id).
				SetPatchType(tt.patchType)
			p.querySet.collection = tenancyCollection(t, &DomainBindingData{Column: "StationId"})
			p.EnableUserPermissionEnforcement(rSet, renderStubPermissions{}, tt.scope, accesstypes.Update)
			for field, value := range tt.set {
				p.Set(field, value)
			}

			tenancy, err := p.mutationTenancy()
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("mutationTenancy() error = %v, want containing %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("mutationTenancy() error = %v", err)
			}
			if tt.wantNil {
				if tenancy != nil {
					t.Fatalf("mutationTenancy() = %+v, want nil", tenancy)
				}

				return
			}
			if tt.wantNoQuery {
				if tenancy.needsQuery() {
					t.Fatal("needsQuery() = true, want false: a verified bare-column create needs no query")
				}

				return
			}

			stmt, err := p.writeCheckStatement(SpannerDBType, nil, tenancy)
			if err != nil {
				t.Fatalf("writeCheckStatement() error = %v", err)
			}
			if got := normalizeSQL(stmt.SQL); got != tt.wantSQL {
				t.Errorf("writeCheckStatement() SQL =\n%s\nwant\n%s", got, tt.wantSQL)
			}
			if diff := cmp.Diff(tt.wantParams, stmt.Params); diff != "" {
				t.Errorf("writeCheckStatement() params mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

const tenancyChildTestResource = accesstypes.Resource("tenancyChildResources")

type tenancyChildResource struct {
	ID       impulse.UUID `spanner:"Id"`
	ParentID impulse.UUID `spanner:"ParentId"`
	Note     string       `spanner:"Note"`
}

func (tenancyChildResource) Resource() accesstypes.Resource { return tenancyChildTestResource }

func (tenancyChildResource) DefaultConfig() Config { return Config{} }

type tenancyChildCreateRequest struct {
	ID       impulse.UUID `json:"id"       perm:"-"`
	ParentID impulse.UUID `json:"parentId"`
	Note     string       `json:"note"`
}

// TestPatchSet_mutationTenancy_joinPath pins a join-path binding's proof that
// the proposed foreign key lands in the request's partition, rendered as
// correlated EXISTS over the proposed image: on an insert, and on an update
// that moves the row to another parent, whose row is still located within its
// own tenant predicate. An update that leaves the foreign key proves nothing
// more than where its row is.
func TestPatchSet_mutationTenancy_joinPath(t *testing.T) {
	t.Parallel()

	id := mustUUIDFromString("8a6570c8-1e51-4870-9def-3f68d0447d09")
	parentID := mustUUIDFromString("1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d")

	childCollection := func(t *testing.T) *GeneratedCollection {
		t.Helper()

		g, err := NewGeneratedCollection(CollectionData{Resources: []CollectionResource{{
			Name:        tenancyChildTestResource,
			Scope:       accesstypes.DomainPermissionScope,
			Permissions: []accesstypes.Permission{accesstypes.Create, accesstypes.Update},
			Domain:      &DomainBindingData{Column: "ParentId", Path: []BindingHop{{Table: "Parents", JoinColumn: "Id", Column: "StationId"}}},
		}}})
		if err != nil {
			t.Fatalf("NewGeneratedCollection() error = %v", err)
		}

		return g
	}

	tests := []struct {
		name       string
		patchType  PatchType
		set        map[accesstypes.Field]any
		wantTerm   bool
		wantSQL    string
		wantParams map[string]any
		wantErr    string
	}{
		{
			name:      "insert proves the proposed parent lands in the partition",
			patchType: CreatePatchType,
			set:       map[accesstypes.Field]any{"ParentID": parentID, "Note": "spare part"},
			wantTerm:  true,
			wantSQL:   "SELECT (EXISTS (SELECT 1 FROM `Parents` `ca1` WHERE `ca1`.`Id` = @_c1 AND `ca1`.`StationId` = @domain)) AS zzTenancy",
			wantParams: map[string]any{
				"_c1":    parentID,
				"domain": "station-alpha",
			},
		},
		{
			name:      "insert without the anchor foreign key fails loud",
			patchType: CreatePatchType,
			set:       map[accesstypes.Field]any{"Note": "spare part"},
			wantTerm:  true,
			wantErr:   "must set ParentId",
		},
		{
			name:      "update that moves the row to another parent proves the proposed parent lands in the partition, from the row located within its own",
			patchType: UpdatePatchType,
			set:       map[accesstypes.Field]any{"ParentID": parentID},
			wantTerm:  true,
			wantSQL: "SELECT (EXISTS (SELECT 1 FROM `Parents` `ca1` WHERE `ca1`.`Id` = @_c1 AND `ca1`.`StationId` = @domain)) AS zzTenancy " +
				"FROM tenancyChildResources WHERE `Id` = @_id AND (EXISTS (SELECT 1 FROM `Parents` `ca2` WHERE `ca2`.`Id` = `tenancyChildResources`.`ParentId` AND `ca2`.`StationId` = @domain))",
			wantParams: map[string]any{
				"_c1":    parentID,
				"_id":    id,
				"domain": "station-alpha",
			},
		},
		{
			name:      "update that leaves the parent only locates the row within its own partition",
			patchType: UpdatePatchType,
			set:       map[accesstypes.Field]any{"Note": "spare part"},
			wantSQL:   "SELECT TRUE AS g0 FROM tenancyChildResources WHERE `Id` = @_id AND (EXISTS (SELECT 1 FROM `Parents` `ca1` WHERE `ca1`.`Id` = `tenancyChildResources`.`ParentId` AND `ca1`.`StationId` = @domain))",
			wantParams: map[string]any{
				"_id":    id,
				"domain": "station-alpha",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rSet, err := NewSet[tenancyChildResource, tenancyChildCreateRequest](accesstypes.Create, accesstypes.Update)
			if err != nil {
				t.Fatalf("NewSet() error = %v", err)
			}

			p := NewPatchSet(NewMetadata[tenancyChildResource]()).
				SetKey("ID", id).
				SetPatchType(tt.patchType)
			p.querySet.collection = childCollection(t)
			p.EnableUserPermissionEnforcement(rSet, renderStubPermissions{}, accesstypes.DomainScope("station-alpha"), accesstypes.Create)
			for field, value := range tt.set {
				p.Set(field, value)
			}

			tenancy, err := p.mutationTenancy()
			if err != nil {
				t.Fatalf("mutationTenancy() error = %v", err)
			}
			if got := tenancy.pathTerm(); got != tt.wantTerm {
				t.Fatalf("pathTerm() = %t, want %t", got, tt.wantTerm)
			}

			stmt, err := p.writeCheckStatement(SpannerDBType, nil, tenancy)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("writeCheckStatement() error = %v, want containing %q", err, tt.wantErr)
				}

				return
			}
			if err != nil {
				t.Fatalf("writeCheckStatement() error = %v", err)
			}
			if got := normalizeSQL(stmt.SQL); got != tt.wantSQL {
				t.Errorf("writeCheckStatement() SQL =\n%s\nwant\n%s", got, tt.wantSQL)
			}
			if diff := cmp.Diff(tt.wantParams, stmt.Params); diff != "" {
				t.Errorf("writeCheckStatement() params mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestKeyValue(t *testing.T) {
	t.Parallel()

	uuidText := "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d"
	wantUUID, err := impulse.UUIDFromString(uuidText)
	if err != nil {
		t.Fatalf("impulse.UUIDFromString() error = %v", err)
	}

	type namedString string

	tests := []struct {
		name    string
		typed   any
		domain  accesstypes.Domain
		want    any
		wantErr bool
	}{
		{name: "plain string", typed: "", domain: "station-alpha", want: "station-alpha"},
		{name: "named string type", typed: namedString(""), domain: "station-alpha", want: namedString("station-alpha")},
		{name: "text unmarshaler", typed: impulse.UUID{}, domain: accesstypes.Domain(uuidText), want: wantUUID},
		{name: "unsupported type", typed: 0, domain: "station-alpha", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := keyValue(reflect.TypeOf(tt.typed), string(tt.domain))
			if tt.wantErr {
				if err == nil {
					t.Fatal("keyValue() expected an error, got nil")
				}

				return
			}
			if err != nil {
				t.Fatalf("keyValue() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("keyValue() = %v (%T), want %v", got, got, tt.want)
			}
		})
	}
}
