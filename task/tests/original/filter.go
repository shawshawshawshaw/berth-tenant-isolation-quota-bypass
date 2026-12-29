package berth

import "slices"

// reason returns the first reason of CONTRACT 4.1 for which n does not take p,
// or "" if it takes it once the pods in gone have left.
func (c *Cluster) reason(p *pod, n *node, gone map[*pod]bool) string {
	if r := c.barred(p, n); r != "" {
		return r
	}
	used := n.used
	var present, staying []*pod
	for q := range n.pods {
		if q == p {
			continue
		}
		present = append(present, q)
		if gone[q] {
			used = minus(used, q.request)
		} else {
			staying = append(staying, q)
		}
	}
	switch {
	case !hasNeighbours(p, present):
		return NoNear
	case clashes(p, staying):
		return NoApart
	case !fits(plus(used, p.request), n.capacity):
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

// staticFilter is the part of the filter that does not depend on other pods. A
// dedicated node works as if it had a taint with the name of its tenant.
func (c *Cluster) staticFilter(p *pod, n *node) string {
	switch {
	case p.spec.Node != "" && p.spec.Node != n.name:
		return NoPin
	case !c.mayUse(n, p.ns.tenant) &&
		!tolerates(p.spec.Tolerates, []string{"tenant=" + n.tenant}):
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
