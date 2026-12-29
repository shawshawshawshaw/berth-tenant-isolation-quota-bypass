package berth

import (
	"maps"
	"slices"
)

// What callers get to see.

// seesTenant says whether the caller sees the namespaces of t and all in them.
func seesTenant(who Caller, t *tenant) bool {
	return who.Tenant == "" || t.coveredBy(who.Tenant)
}

func (c *Cluster) seesNode(who Caller, n *node) bool {
	t := c.tenants[who.Tenant]
	return t == nil || c.mayUse(n, t)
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
			pods = append(pods, p.ref())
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
	return ns.events, nil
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
		verdicts = append(verdicts, Verdict{Node: name, Reason: c.reason(p, c.nodes[name], nil)})
	}
	return verdicts, nil
}
