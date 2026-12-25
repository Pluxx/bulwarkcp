package auth

import "maps"

// Limited returns p with at most a developer's rights and only those of the given sites it reaches itself.
func (p *Principal) Limited(sites []int64) *Principal {
	out := *p
	out.limited = true
	out.sites = map[int64]bool{}
	for _, id := range sites {
		if p.CanSite(id) {
			out.sites[id] = true
		}
	}
	if out.Role().Has(RoleDeveloper) {
		out.User.Role = string(RoleDeveloper)
	}
	return &out
}

// Restricted reports whether p has less reach than the user it names, so that "my own" must not count.
func (p *Principal) Restricted() bool { return p.limited || p.ActorType() == "agent" }

// Within returns p with only the rights that other has too.
func (p *Principal) Within(other *Principal) *Principal {
	out := *p
	out.limited = p.limited || other.limited
	if out.Customer == nil {
		out.Customer = other.Customer
	}
	if !other.Role().Has(p.Role()) {
		out.User.Role = other.User.Role
	}
	switch {
	case other.AllSites():
	case p.AllSites():
		out.sites = maps.Clone(other.sites)
	default:
		out.sites = map[int64]bool{}
		for id := range p.sites {
			if other.sites[id] {
				out.sites[id] = true
			}
		}
	}
	return &out
}
