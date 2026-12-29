package berth

import "slices"

// reason returns the first reason of CONTRACT 4.1 for which n does not take p,
// or "" if it takes it. The pods in gone count as not being there, and so does p
// itself, so that a Running pod can be judged for a move.
func (c *Cluster) reason(p *pod, n *node, gone map[*pod]bool) string {
	if r := c.barred(p, n); r != "" {
		return r
	}
	free := n.free()
	var present, neighbours []*pod
	for q := range n.pods {
		if q != p && q.ns.tenant == p.ns.tenant {
			present = append(present, q)
		}
		switch {
		case q == p || gone[q]:
			free = plus(free, q.request)
		case q.ns.tenant == p.ns.tenant:
			// Affinity never looks at other tenants.
			neighbours = append(neighbours, q)
		}
	}
	switch {
	case !hasNeighbours(p, present):
		return NoNear
	case clashes(p, neighbours):
		return NoApart
	case !fits(p.request, free):
		return NoRoom
	}
	return ""
}

// barred gives the reasons that no eviction can remove: all that come before
// near in the table.
func (c *Cluster) barred(p *pod, n *node) string {
	static := c.staticReason(p, n)
	// Cordoning comes between dedicated and taint and is not part of the cache.
	if n.cordoned && static != NoPin && static != NoDedicated {
		return NoCordoned
	}
	return static
}

// staticFilter is the part of the filter that depends only on what the pod asks
// for, whom it belongs to and what the node is.
func staticFilter(p *pod, n *node) string {
	switch {
	case p.spec.Node != "" && p.spec.Node != n.name:
		return NoPin
	case !mayUse(n.tenant, p.ns.tenant):
		return NoDedicated
	case !tolerates(p.spec.Tolerates, n.taints):
		return NoTaint
	case !selects(p.spec.Selector, n.labels):
		return NoSelector
	}
	return ""
}

func tolerates(tolerated, taints []string) bool {
	if slices.Contains(tolerated, "*") {
		return true
	}
	return !slices.ContainsFunc(taints, func(taint string) bool {
		return !slices.Contains(tolerated, taint)
	})
}

func selects(selector, labels map[string]string) bool {
	for key, want := range selector {
		if got, ok := labels[key]; !ok || got != want {
			return false
		}
	}
	return true
}
