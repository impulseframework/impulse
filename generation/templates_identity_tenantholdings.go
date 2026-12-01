package generation

// The store's read of the people a tenant's delete considers (identity.Store.TenantHoldings).

const (
	// identityTenantHoldingsStoreTemplate is the store's TenantHoldings: one statement from
	// the tenant's key that finds the people, whatever the tenant holds (TenantHoldingsSQL),
	// then one statement for each kind of what they hold, over all of them at once
	// (TenantHoldingsAccountsSQL to TenantHoldingsWithUserSQL), each read in the caller's
	// transaction and its rows matched to their person by the helper beside it; and a stub
	// that answers nobody where the store keeps no table a person holds something in a
	// tenant by.
	identityTenantHoldingsStoreTemplate = `{{ if .TenantHoldingsSQL }}
// tenantHoldingsAccount is the account row of one of the people as TenantHoldings reads
// it: the username, where the row stands and holds one.
type tenantHoldingsAccount struct {
	UserID   string             ` + "`spanner:\"UserId\"`" + `
	Username spanner.NullString ` + "`spanner:\"Username\"`" + `
}
{{ if .Has "memberships" }}
// tenantHoldingsMembership is one membership of one of the people as TenantHoldings reads
// it.
type tenantHoldingsMembership struct {
	UserID   string ` + "`spanner:\"UserId\"`" + `
	Kind     string ` + "`spanner:\"Kind\"`" + `
	Axis     string ` + "`spanner:\"Axis\"`" + `
	DomainID string ` + "`spanner:\"DomainId\"`" + `
	Role     string ` + "`spanner:\"Role\"`" + `
}
{{ end }}
{{- if .KeepsGroups }}
// tenantHoldingsPlace is one place of one of the people in a group, with where the group
// is kept, as TenantHoldings reads it.
type tenantHoldingsPlace struct {
	UserID   string ` + "`spanner:\"UserId\"`" + `
	ID       string ` + "`spanner:\"Id\"`" + `
	Kind     string ` + "`spanner:\"Kind\"`" + `
	Axis     string ` + "`spanner:\"Axis\"`" + `
	DomainID string ` + "`spanner:\"DomainId\"`" + `
}
{{ end }}
{{- if .HoldsRecordRoles }}
// tenantHoldingsRecordRole is one role of one of the people on a record, with its end, as
// TenantHoldings reads it.
type tenantHoldingsRecordRole struct {
	UserID   string           ` + "`spanner:\"UserId\"`" + `
	Axis     string           ` + "`spanner:\"Axis\"`" + `
	DomainID string           ` + "`spanner:\"DomainId\"`" + `
	Resource string           ` + "`spanner:\"Resource\"`" + `
	RecordID string           ` + "`spanner:\"RecordId\"`" + `
	Role     string           ` + "`spanner:\"Role\"`" + `
	EndsAt   spanner.NullTime ` + "`spanner:\"EndsAt\"`" + `
}
{{ end }}
{{- if .HasIdentities }}
// tenantHoldingsLink is one identity link of one of the people as TenantHoldings reads it.
type tenantHoldingsLink struct {
	UserID     string ` + "`spanner:\"UserId\"`" + `
	ID         string ` + "`spanner:\"Id\"`" + `
	Method     string ` + "`spanner:\"Method\"`" + `
	Connection string ` + "`spanner:\"Connection\"`" + `
}
{{ if .TenantDirectory }}
// tenantHoldingsDirectoryTenant is a tenant whose directory an identity link of one of
// the people came through, as TenantHoldings reads it.
type tenantHoldingsDirectoryTenant struct {
	UserID string ` + "`spanner:\"UserId\"`" + `
	Tenant string ` + "`spanner:\"Tenant\"`" + `
}
{{ end }}
{{- end }}
// tenantHoldingsSession is one session of one of the people that has not ended, as
// TenantHoldings reads it{{ if .Has "impersonations" }}, with whether its impersonation record stands{{ end }}.
type tenantHoldingsSession struct {
	UserID string ` + "`spanner:\"UserId\"`" + `
	ID     string ` + "`spanner:\"Id\"`" + `
	{{- if .Has "impersonations" }}
	Record bool   ` + "`spanner:\"Record\"`" + `
	{{- end }}
}
{{ if .Has "impersonations" }}
// tenantHoldingsHeld is one impersonation record one of the people holds as actor that
// has not ended, with whether its session stands, as TenantHoldings reads it.
type tenantHoldingsHeld struct {
	UserID    string ` + "`spanner:\"UserId\"`" + `
	SessionID string ` + "`spanner:\"SessionId\"`" + `
	Session   bool   ` + "`spanner:\"Session\"`" + `
}
{{ end }}
{{- if .UserCascades }}
// tenantHoldingsWithUser is how many rows of one table the database removes with the
// account's row of one of the people, as TenantHoldings reads it: the table by its place
// among the costs the read weighs them by.
type tenantHoldingsWithUser struct {
	CascadeAt int64  ` + "`spanner:\"CascadeAt\"`" + `
	UserID    string ` + "`spanner:\"UserId\"`" + `
	WithUser  int64  ` + "`spanner:\"WithUser\"`" + `
}
{{ end }}
// TenantHoldings reads the people a tenant's delete considers and what each holds, in the
// caller's transaction. The first statement starts from the tenant's key and finds the
// people. Each statement after it reads one kind of what they hold for all of them at
// once, by their ids, and its rows are matched to their person here: their accounts, each
// kind of holding the store keeps a table for, their sessions that have not ended, and
// what the database removes with an account's row. No statement is made for one person,
// and none looks rows up one person at a time. A row whose user is no account's id names
// nobody, and a role on a record whose period has ended is left out, as RecordMemberships
// leaves it (identity.Store.TenantHoldings).
func (store) TenantHoldings(ctx context.Context, txn resource.ReadWriteTransaction, domain accesstypes.Domain) ([]identity.PersonHoldings, error) {
	stmt := spanner.Statement{SQL: {{ .TenantHoldingsSQL }}, Params: map[string]any{}}
	{{- if .Has "memberships" }}
	held := access.NewMembershipKey(accesstypes.DomainPolicyScope(domain), "", "")
	stmt.Params["kind"], stmt.Params["axis"], stmt.Params["domain"] = held.Kind, held.Axis, held.Domain
	{{- end }}
	{{- if .KeepsGroups }}
	kept := access.NewGroupRoleKey("", accesstypes.DomainPolicyScope(domain), "")
	stmt.Params["groupKind"], stmt.Params["groupAxis"], stmt.Params["groupDomain"] = kept.Kind, kept.Axis, kept.Domain
	{{- end }}
	{{- if .HoldsRecordRoles }}
	onRecords := access.NewRecordMembershipKey(accesstypes.NewRecordScope(domain, "", ""), "", "")
	stmt.Params["recordAxis"], stmt.Params["recordDomain"] = onRecords.Axis, onRecords.Domain
	now := time.Now()
	{{- end }}
	{{- if and .TenantDirectory .HasIdentities }}
	stmt.Params["tenant"] = string(domain)
	{{- end }}
	var people []identity.PersonHoldings
	// ids are the people's ids as the first statement read them, which no two of its rows
	// share: each statement after it is asked by them and its rows are matched by them.
	var ids []string
	if err := txn.SpannerReadOnlyTransaction().Query(ctx, stmt).Do(func(row *spanner.Row) error {
		var user string
		if err := row.ColumnByName("UserId", &user); err != nil {
			return errors.Wrap(err, "spanner.Row.ColumnByName()")
		}
		id, ok := identity.UserID(accesstypes.User(user))
		if !ok {
			return nil
		}
		people = append(people, identity.PersonHoldings{ID: id})
		ids = append(ids, user)

		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "spanner.RowIterator.Do()")
	}
	if len(people) == 0 {
		return nil, nil
	}

	at := make(map[string]int, len(ids))
	for i, id := range ids {
		at[id] = i
	}
	if err := tenantHoldingsRows(ctx, txn, {{ .TenantHoldingsAccountsSQL }}, ids, func(account *tenantHoldingsAccount) error {
		person := &people[at[account.UserID]]
		person.Username, person.Found = account.Username.StringVal, account.Username.Valid

		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "tenantHoldingsRows()")
	}
	{{- if .Has "memberships" }}
	if err := tenantHoldingsRows(ctx, txn, {{ .TenantHoldingsMembershipsSQL }}, ids, func(m *tenantHoldingsMembership) error {
		person := &people[at[m.UserID]]
		person.Memberships = append(person.Memberships, access.MembershipKey{Kind: m.Kind, Axis: m.Axis, Domain: m.DomainID, Role: accesstypes.Role(m.Role), User: accesstypes.User(m.UserID)})

		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "tenantHoldingsRows()")
	}
	{{- end }}
	{{- if .KeepsGroups }}
	if err := tenantHoldingsRows(ctx, txn, {{ .TenantHoldingsPlacesSQL }}, ids, func(place *tenantHoldingsPlace) error {
		groupID, err := impulse.UUIDFromString(place.ID)
		if err != nil {
			return errors.Wrap(err, "impulse.UUIDFromString()")
		}
		person := &people[at[place.UserID]]
		person.Places = append(person.Places, identity.GroupPlace{ID: groupID, Kind: place.Kind, Axis: place.Axis, Domain: place.DomainID})

		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "tenantHoldingsRows()")
	}
	{{- end }}
	{{- if .HoldsRecordRoles }}
	if err := tenantHoldingsRows(ctx, txn, {{ .TenantHoldingsRecordRolesSQL }}, ids, func(r *tenantHoldingsRecordRole) error {
		if r.EndsAt.Valid && !r.EndsAt.Time.After(now) {
			return nil
		}
		person := &people[at[r.UserID]]
		person.RecordRoles = append(person.RecordRoles, access.RecordMembershipKey{
			Axis: r.Axis, Domain: r.DomainID, Resource: r.Resource, Record: r.RecordID, Role: accesstypes.Role(r.Role), User: accesstypes.User(r.UserID),
		})

		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "tenantHoldingsRows()")
	}
	{{- end }}
	{{- if .HasIdentities }}
	if err := tenantHoldingsRows(ctx, txn, {{ .TenantHoldingsLinksSQL }}, ids, func(link *tenantHoldingsLink) error {
		linkID, err := impulse.UUIDFromString(link.ID)
		if err != nil {
			return errors.Wrap(err, "impulse.UUIDFromString()")
		}
		person := &people[at[link.UserID]]
		person.Links = append(person.Links, identity.Link{ID: linkID, Method: sessioninfo.AuthMethod(link.Method), Connection: link.Connection})

		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "tenantHoldingsRows()")
	}
	{{- if .TenantDirectory }}
	if err := tenantHoldingsRows(ctx, txn, {{ .TenantHoldingsDirectoryTenantsSQL }}, ids, func(directory *tenantHoldingsDirectoryTenant) error {
		person := &people[at[directory.UserID]]
		if tenant := accesstypes.Domain(directory.Tenant); !slices.Contains(person.DirectoryTenants, tenant) {
			person.DirectoryTenants = append(person.DirectoryTenants, tenant)
		}

		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "tenantHoldingsRows()")
	}
	for i := range people {
		slices.Sort(people[i].DirectoryTenants)
	}
	{{- end }}
	{{- end }}
	if err := tenantHoldingsRows(ctx, txn, {{ .TenantHoldingsSessionsSQL }}, ids, func(session *tenantHoldingsSession) error {
		sessionID, err := impulse.UUIDFromString(session.ID)
		if err != nil {
			return errors.Wrap(err, "impulse.UUIDFromString()")
		}
		person := &people[at[session.UserID]]
		person.Sessions = append(person.Sessions, identity.LiveSession{ID: sessionID{{ if .Has "impersonations" }}, Record: session.Record{{ end }}})

		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "tenantHoldingsRows()")
	}
	{{- if .Has "impersonations" }}
	if err := tenantHoldingsRows(ctx, txn, {{ .TenantHoldingsHeldSQL }}, ids, func(record *tenantHoldingsHeld) error {
		sessionID, err := impulse.UUIDFromString(record.SessionID)
		if err != nil {
			return errors.Wrap(err, "impulse.UUIDFromString()")
		}
		person := &people[at[record.UserID]]
		person.Held = append(person.Held, identity.HeldRecord{SessionID: sessionID, Session: record.Session})

		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "tenantHoldingsRows()")
	}
	{{- end }}
	{{- if .UserCascades }}
	costs := []int{
		{{- range .UserCascades }}
		resource.DeleteCost{IndexEntries: {{ .IndexEntries }}}.Mutations(0),
		{{- end }}
	}
	if err := tenantHoldingsRows(ctx, txn, {{ .TenantHoldingsWithUserSQL }}, ids, func(rows *tenantHoldingsWithUser) error {
		person := &people[at[rows.UserID]]
		person.WithUser += int(rows.WithUser) * costs[rows.CascadeAt]

		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "tenantHoldingsRows()")
	}
	{{- end }}

	return people, nil
}

// tenantHoldingsRows makes one of the statements of TenantHoldings after the first, in the
// caller's transaction, asked by the people's ids, and hands each of its rows to add, read
// into a T by the row's columns.
func tenantHoldingsRows[T any](ctx context.Context, txn resource.ReadWriteTransaction, sql string, ids []string, add func(row *T) error) error {
	stmt := spanner.Statement{SQL: sql, Params: map[string]any{"people": ids}}
	if err := txn.SpannerReadOnlyTransaction().Query(ctx, stmt).Do(func(row *spanner.Row) error {
		var read T
		if err := row.ToStruct(&read); err != nil {
			return errors.Wrap(err, "spanner.Row.ToStruct()")
		}

		return add(&read)
	}); err != nil {
		return errors.Wrap(err, "spanner.RowIterator.Do()")
	}

	return nil
}
{{ else }}
// TenantHoldings answers nobody: the store keeps no table a person holds something in a
// tenant by (identity.Store.TenantHoldings).
func (store) TenantHoldings(context.Context, resource.ReadWriteTransaction, accesstypes.Domain) ([]identity.PersonHoldings, error) {
	return nil, nil
}
{{ end }}`
)
