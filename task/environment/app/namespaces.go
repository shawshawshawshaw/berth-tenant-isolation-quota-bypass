package berth

// namespace holds pods and their history for one tenant at a time.
type namespace struct {
	name    string
	tenant  *tenant
	quota   Quota
	charged Quota
	pods    map[string]*pod
	events  []Event
}

func (c *Cluster) addNamespace(r AddNamespace) error {
	t := c.tenants[r.Tenant]
	if t == nil {
		return ErrNotFound
	}
	if c.namespaces[r.Name] != nil {
		return ErrExists
	}
	c.namespaces[r.Name] = &namespace{
		name:   r.Name,
		tenant: t,
		quota:  r.Quota,
		pods:   map[string]*pod{},
	}
	return nil
}

func (c *Cluster) setQuota(r SetQuota) error {
	ns := c.namespaces[r.Namespace]
	if ns == nil {
		return ErrNotFound
	}
	ns.quota = r.Quota
	return nil
}

func (c *Cluster) moveNamespace(r MoveNamespace) error {
	ns, to := c.namespaces[r.Namespace], c.tenants[r.Tenant]
	if ns == nil || to == nil {
		return ErrNotFound
	}
	if ns.tenant == to {
		return nil
	}
	handOver(ns, to)
	return nil
}

func (c *Cluster) removeNamespace(r RemoveNamespace) error {
	ns := c.namespaces[r.Namespace]
	if ns == nil {
		return ErrNotFound
	}
	for _, p := range ns.pods {
		release(p)
	}
	// The history goes with the namespace.
	delete(c.namespaces, ns.name)
	return nil
}
