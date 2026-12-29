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

// mayUse says whether pods of t may run on n: on shared nodes and on those of
// its tree of tenants.
func (c *Cluster) mayUse(n *node, t *tenant) bool {
	return n.tenant == "" || t.root() == c.tenants[n.tenant].root()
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
	n.tenant = r.Tenant
	n.labels = r.Labels
	n.taints = r.Taints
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
