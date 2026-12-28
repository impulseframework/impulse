package sessioninfo

import (
	"encoding/json"
	"time"

	"github.com/impulseframework/impulse"
)

// Invitation is a live invitation as a sign-in carries it: the invitation the browser
// opened before the person signed in or signed up, read from its cookie. The sign-in
// accepts it once the user is known, in a transaction of its own after the user is
// resolved and before the sign-in policy decides: the invitation is consumed, the
// user's address is set from it when the user holds no verified address, and the
// application's acceptance hook grants the roles it names, so the tenant policy sees
// the membership. Accepted says whether that happened; it is false when the invitation
// had expired or been used meanwhile, and the sign-in then goes on without it.
type Invitation struct {
	// ID is the invitation's row.
	ID impulse.UUID
	// Email is the address the invitation was mailed to.
	Email string
	// Name is the person's name as the inviter typed it, "" when they gave none. It is
	// written on the account the acceptance creates when the sign-in asserts no name of
	// its own, and on an existing account that holds none.
	Name string
	// TenantID is the tenant the invitation seats the person in, "" for an invitation
	// that names no one tenant.
	TenantID string
	// EveryTenant says the invitation's roles are held in every tenant. With TenantID
	// it is where the roles are held, kept on the invitation when it is sent: in the
	// tenant TenantID names, in every tenant when EveryTenant is set, and in the
	// application's global surface when neither is. The acceptance gives each role
	// there and nowhere else, whatever roles exist by then.
	EveryTenant bool
	// RoleNames are the roles the acceptance grants, as the application names them.
	RoleNames []string
	// InvitedByUserID is the user who sent it, null when unknown.
	InvitedByUserID impulse.NullUUID
	// ExpiresAt is when the invitation stops being accepted.
	// CreatedAt is when it was sent, ExpiresAt when it stops standing.
	CreatedAt time.Time
	ExpiresAt time.Time
	// NewTenant is the tenant the invitation makes when it is accepted, nil for an
	// invitation into a tenant that exists or into the application's global surface.
	// An invitation that carries one names no tenant (TenantID is "") and no roles:
	// the application's acceptance hook makes the tenant and seats the person in it.
	NewTenant *NewTenant
	// MadeTenantID is the tenant the acceptance made, "" until then and for an
	// invitation that makes none. The application's acceptance hook sets it, for an
	// invitation that carries NewTenant, to the key of the tenant it made and seated
	// the person in, each time it runs. The library reads it once the acceptance has
	// committed, so that the application opens for the person in the tenant their
	// invitation made (SeatedTenantID).
	MadeTenantID string
	// SignInMethod and SignInConnection are how the person accepting signed in: the
	// method and the connection of the identity the sign-in carries (a password; the
	// Google Workspace or the Microsoft Entra tenant of a sign-in through a directory),
	// and of the session's first auth event for a person who accepts while signed in.
	// The sign-in sets them before the acceptance hook runs, which reads them to make
	// the directory the person came through the new tenant's; both are empty until
	// then.
	SignInMethod     AuthMethod
	SignInConnection string
	// SignInSeededUsers is set with them where the registration the person signed in
	// through declares its provider's names the application's own
	// (signin.Registration.SeededUsers), as the persona provider of the test
	// environments does. Such a sign-in brings no organization's directory, whatever
	// its method and connection: a tenant it founds is made with no directory, as one
	// founded with a password is, and one entered through its directory only is refused
	// to it.
	SignInSeededUsers bool
	// AddressProven is set by the library before the sign-in runs: the person entered,
	// in this sign-in, the code the library mailed to Email. It is the proof an
	// acceptance rests on when the sign-in's identity answers for no address to compare:
	// it asserts none, or one its method did not verify (Identity.EmailVerified), as a
	// sign-in through Microsoft Entra ID does.
	AddressProven bool
	// Accepted is set by the sign-in: whether this sign-in accepted the invitation.
	Accepted bool
}

// SeatedTenantID answers the tenant the invitation's acceptance seated the person in:
// the tenant it names, or the tenant its acceptance made (MadeTenantID). It is "" for
// an invitation into the application's global surface, and for one that makes a tenant
// whose acceptance hook did not say which it made.
func (inv *Invitation) SeatedTenantID() string {
	if inv.TenantID != "" {
		return inv.TenantID
	}

	return inv.MadeTenantID
}

// NewTenant is the tenant an invitation makes when its first sign-in accepts it: an
// organization is brought into the application by inviting one person, and that
// person's sign-in makes the tenant from what the invitation carries. The mail links
// table keeps it as a JSON document on the invitation's row.
type NewTenant struct {
	// Name is what people will call the tenant. The invitation page shows it to the
	// invited person before they sign in.
	Name string `json:"name"`
	// DirectoryOnly says the tenant is to be entered through its directory only, so
	// the invitation is accepted through an organization's directory alone (a Google
	// Workspace, a Microsoft Entra tenant): a sign-in by password, with a personal
	// account or through a registration that declares seeded users
	// (Invitation.SignInSeededUsers) is refused (RefusedOrganizationAccountRequired),
	// nothing is written and the invitation stands.
	DirectoryOnly bool `json:"directoryOnly,omitempty"`
	// Details are the application's own details of the tenant, a JSON document its
	// acceptance hook makes the tenant from. The library stores them and hands them
	// to the hook; it reads nothing in them and serves them nowhere.
	Details json.RawMessage `json:"details,omitempty"`
}
