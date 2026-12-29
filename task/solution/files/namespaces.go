package berth

import "maps"

// namespace holds pods and their history for one tenant at a time.
type namespace struct {
	name    string
	tenant  *tenant
	quota   Quota
	charged Quota
	uids    int64 // pods ever created here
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
	// The namespace keeps its charge. Only tenants that do not have it yet can
	// object.
	if !limitsAllow(to, ns.tenant, ns.charged) {
		return ErrQuota
	}
	handOver(ns, to)
	c.evictStrangers()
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
	// The history and the workloads go with the namespace.
	maps.DeleteFunc(c.workloads, func(at Ref, _ *workload) bool { return at.Namespace == ns.name })
	delete(c.namespaces, ns.name)
	return nil
}
