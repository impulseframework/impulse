package generation

// What a list says of the bearer tokens an auth issued. A token's row holds when it was
// revoked and when it expires; whether it is live is worked out from those and the
// database's clock. The generated management therefore declares the tokens a second
// time, as a view beside the table's declaration (<Auth>ListedToken), which says of each
// token whether it is live, leaves out its hash, and which a page lists.

// listedTokenSuffix is the suffix of the view over the tokens, after the auth's name.
const listedTokenSuffix = "ListedToken"

// ListedToken is the struct of the tokens as a list shows them, each saying whether it
// is live (CrewListedToken; its list is CrewListedTokens).
func (d *identitySourceData) ListedToken() string {
	return d.auth + listedTokenSuffix
}

// SaysWhoManages reports whether the list of the tokens says who manages each token's
// account: the application has a tenant record and the schema holds the accounts and
// the memberships, which is where the list of the accounts carries the two facts.
func (d *identitySourceData) SaysWhoManages() bool {
	return d.HasTenant() && d.listsHeldRoles()
}

// tokenListSources is the source file of the list of the tokens: a view in the
// declarations package, named as the views beside the permission store's tables are,
// written where the schema holds the tokens table.
func (r *resourceGenerator) tokenListSources(inst *identityInstance) []identitySourceFile {
	return []identitySourceFile{{
		dir:      inst.resources,
		name:     fileStem(r.pluralize(inst.auth + listedTokenSuffix)),
		template: identityListedTokensTemplate,
		needs:    []identityTable{identityTokens},
	}}
}
