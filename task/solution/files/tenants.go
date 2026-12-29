package berth

// tenant is a customer with its guarantee, its limit and its running totals.
type tenant struct {
	name      string
	parent    *tenant // nil at the root of a tree
	guarantee Res
	limit     Quota
	charged   Quota // all Pending and Running pods of the tenants it covers
	shared    Res   // requests of their pods Running on shared nodes
}

func (c *Cluster) addTenant(r AddTenant) error {
	// For an empty name this is nil, which is what a root has as its parent.
	parent := c.tenants[r.Parent]
	if parent == nil && r.Parent != "" {
		return ErrNotFound
	}
	if c.tenants[r.Name] != nil {
		return ErrExists
	}
	c.tenants[r.Name] = &tenant{name: r.Name, parent: parent, guarantee: r.Guarantee, limit: r.Limit}
	return nil
}

func (c *Cluster) setTenant(r SetTenant) error {
	t := c.tenants[r.Name]
	if t == nil {
		return ErrNotFound
	}
	// A limit below the charge is fine: it only stops the charge from growing.
	t.guarantee, t.limit = r.Guarantee, r.Limit
	return nil
}

func (c *Cluster) moveTenant(r MoveTenant) error {
	t, parent := c.tenants[r.Name], c.tenants[r.Parent]
	if t == nil || parent == nil && r.Parent != "" {
		return ErrNotFound
	}
	if parent != nil && parent.coveredBy(t.name) {
		return ErrConflict
	}
	if t.parent == parent {
		return nil
	}
	if !limitsAllow(parent, t.parent, t.charged) {
		return ErrQuota
	}
	reparent(t, parent)
	c.static.drop()
	c.evictStrangers()
	return nil
}
