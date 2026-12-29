package berth

import (
	"maps"
	"slices"
)

// node is a machine, shared or dedicated to a tenant and those below it.
type node struct {
	name     string
	tenant   string // empty for a shared node
	capacity Res
	used     Res // requests of the pods Running here
	labels   map[string]string
	taints   []string
	cordoned bool
	pods     map[*pod]bool // the pods Running here
}

func (n *node) free() Res {
	return minus(n.capacity, n.used)
}

// mayUse says whether pods of t may run on a node dedicated to owner, or on a
// shared node if owner is empty.
func mayUse(owner string, t *tenant) bool {
	return owner == "" || t.coveredBy(owner)
}

// evictStrangers evicts, oldest first, the pods whose tenants may no longer use
// the nodes they are on. It is needed after anything changes hands in the tree.
func (c *Cluster) evictStrangers() {
	var strangers []*pod
	for _, n := range c.nodes {
		for p := range n.pods {
			if !mayUse(n.tenant, p.ns.tenant) {
				strangers = append(strangers, p)
			}
		}
	}
	slices.SortFunc(strangers, byAge)
	for _, p := range strangers {
		c.evict(p, Ref{})
	}
}

func (c *Cluster) addNode(r AddNode) error {
	if r.Tenant != "" && c.tenants[r.Tenant] == nil {
		return ErrNotFound
	}
	if c.nodes[r.Name] != nil {
		return ErrExists
	}
	c.nodes[r.Name] = &node{
		name:     r.Name,
		tenant:   r.Tenant,
		capacity: r.Capacity,
		labels:   maps.Clone(r.Labels),
		taints:   slices.Clone(r.Taints),
		pods:     map[*pod]bool{},
	}
	c.static.drop()
	return nil
}

func (c *Cluster) setNode(r SetNode) error {
	n := c.nodes[r.Name]
	if n == nil || r.Tenant != "" && c.tenants[r.Tenant] == nil {
		return ErrNotFound
	}
	for _, p := range oldestFirstOn(n) {
		if !mayUse(r.Tenant, p.ns.tenant) {
			c.evict(p, Ref{})
		}
	}
	reassign(n, r.Tenant)
	n.labels = maps.Clone(r.Labels)
	n.taints = slices.Clone(r.Taints)
	n.cordoned = r.Cordoned
	c.static.drop()
	return nil
}

func (c *Cluster) removeNode(r RemoveNode) error {
	n := c.nodes[r.Name]
	if n == nil {
		return ErrNotFound
	}
	for _, p := range oldestFirstOn(n) {
		c.evict(p, Ref{})
	}
	delete(c.nodes, n.name)
	c.static.drop()
	return nil
}
