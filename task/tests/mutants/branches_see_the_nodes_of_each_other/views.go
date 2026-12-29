package berth

import (
	"maps"
	"slices"
)

// The operator sees everything. A tenant sees what belongs to the tenants it
// covers, the shared nodes, and the nodes dedicated to a tenant it covers or to
// one above it.

// seesTenant says whether the caller sees the namespaces of t and all in them.
func seesTenant(who Caller, t *tenant) bool {
	return who.Tenant == "" || t.coveredBy(who.Tenant)
}

func (c *Cluster) seesNode(who Caller, n *node) bool {
	// The first test is for nodes of others that the caller may use, the second
	// for nodes of its own tree below it, which it may not.
	root := func(t *tenant) *tenant {
		for t != nil && t.parent != nil {
			t = t.parent
		}
		return t
	}
	if t := c.tenants[who.Tenant]; t != nil && root(t) == root(c.tenants[n.tenant]) {
		return true
	}
	return who.Tenant == "" || mayUse(n.tenant, c.tenants[who.Tenant]) || seesTenant(who, c.tenants[n.tenant])
}

func (c *Cluster) getPod(who Caller, r GetPod) (PodView, error) {
	p, err := c.podFor(who, r.Namespace, r.Name)
	if err != nil {
		return PodView{}, err
	}
	return podView(p), nil
}

func (c *Cluster) listPods(who Caller, r ListPods) ([]PodView, error) {
	names := []string{r.Namespace}
	if r.Namespace == "" {
		names = slices.Sorted(maps.Keys(c.namespaces))
	} else if _, err := c.namespaceFor(who, r.Namespace); err != nil {
		return nil, err
	}
	views := []PodView{}
	for _, nsName := range names {
		ns := c.namespaces[nsName]
		if !seesTenant(who, ns.tenant) {
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(ns.pods)) {
			views = append(views, podView(ns.pods[name]))
		}
	}
	return views, nil
}

func (c *Cluster) listNodes(who Caller) []NodeView {
	views := []NodeView{}
	for _, name := range slices.Sorted(maps.Keys(c.nodes)) {
		n := c.nodes[name]
		if !c.seesNode(who, n) {
			continue
		}
		pods := []Ref{}
		for p := range n.pods {
			if seesTenant(who, p.ns.tenant) {
				pods = append(pods, p.ref())
			}
		}
		slices.SortFunc(pods, byName)
		views = append(views, nodeView(n, pods))
	}
	return views
}

func (c *Cluster) listEvents(who Caller, r ListEvents) ([]Event, error) {
	ns, err := c.namespaceFor(who, r.Namespace)
	if err != nil {
		return nil, err
	}
	events := append([]Event{}, ns.events...)
	if who.Tenant != "" {
		for i := range events {
			c.redact(who, &events[i])
		}
	}
	return events, nil
}

// redact blanks the names in an event that the tenant cannot see now. History
// outlives visibility: nodes and namespaces change hands after the fact.
func (c *Cluster) redact(who Caller, e *Event) {
	if _, err := c.nodeFor(who, e.Node); err != nil {
		e.Node = ""
	}
	if _, err := c.podFor(who, e.By.Namespace, e.By.Name); err != nil {
		e.By = Ref{}
	}
}

func (c *Cluster) getUsage(who Caller, r GetUsage) (UsageView, error) {
	ns, err := c.namespaceFor(who, r.Namespace)
	if err != nil {
		return UsageView{}, err
	}
	return UsageView{Namespace: ns.charged, Tenant: ns.tenant.charged, Shared: ns.tenant.shared}, nil
}

func (c *Cluster) explain(who Caller, r Explain) ([]Verdict, error) {
	p, err := c.podFor(who, r.Namespace, r.Name)
	if err != nil {
		return nil, err
	}
	if p.phase != Pending {
		return nil, ErrConflict
	}
	verdicts := []Verdict{}
	for _, name := range slices.Sorted(maps.Keys(c.nodes)) {
		if n := c.nodes[name]; c.seesNode(who, n) {
			verdicts = append(verdicts, Verdict{Node: name, Reason: c.reason(p, n, nil)})
		}
	}
	return verdicts, nil
}
