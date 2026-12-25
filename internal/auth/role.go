// Package auth signs people in: passwords, passkeys, authenticator codes, sessions, API tokens and roles.
package auth

import "bulwarkcp/internal/store/db"

type Role string

const (
	RolePublic    Role = "public"
	RoleUser      Role = "user" // anyone signed in
	RoleViewer    Role = "viewer"
	RoleDeveloper Role = "developer"
	RoleAdmin     Role = "admin"
	RoleOwner     Role = "owner"
	// RoleCustomer has no rank: such a person may do only what is marked as open to customers.
	RoleCustomer Role = "customer"
)

var rank = map[Role]int{RoleViewer: 1, RoleUser: 1, RoleDeveloper: 2, RoleAdmin: 3, RoleOwner: 4}

// Has reports whether r includes the rights of need. Unknown roles have none.
func (r Role) Has(need Role) bool { return rank[r] > 0 && rank[need] > 0 && rank[r] >= rank[need] }

// Principal is who makes a request.
type Principal struct {
	User    db.User
	Session *db.Session  // set for browsers
	Token   *db.ApiToken // set for API tokens
	sites   map[int64]bool
	limited bool // see Limited
	// Customer holds the limits of a customer. The table of users calls them a viewer, for older versions of the panel.
	Customer *db.Customer
}

func (p *Principal) Role() Role {
	if p.Customer != nil {
		return RoleCustomer
	}
	return Role(p.User.Role)
}

// AllSites is true for owners and admins.
func (p *Principal) AllSites() bool { return p.Role().Has(RoleAdmin) }

// CanSite reports whether the site is within reach. The role decides what may be done with it.
func (p *Principal) CanSite(id int64) bool { return p.AllSites() || p.sites[id] }

// Name identifies the principal in the audit log.
func (p *Principal) Name() string {
	if p.Token != nil {
		return p.User.Email + " (token " + p.Token.Name + ")"
	}
	return p.User.Email
}

func (p *Principal) ActorType() string {
	switch {
	case p.Token != nil && p.Token.AgentID != nil:
		return "agent"
	case p.Token != nil:
		return "token"
	}
	return "user"
}

// CustomerLimits are the parts of a customer that an owner sets.
func CustomerLimits(c db.Customer) db.SetCustomerParams {
	return db.SetCustomerParams{
		UserID: c.UserID, MaxSites: c.MaxSites, MaxDatabases: c.MaxDatabases, DiskMb: c.DiskMb, MemoryMb: c.MemoryMb, CpuPercent: c.CpuPercent, Shell: c.Shell,
	}
}
