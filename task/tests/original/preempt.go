package berth

import (
	"cmp"
	"slices"
)

// preemption finds a node that takes p once some pods have left it, and those
// pods in the order in which they are to go. The node is nil if the rules allow
// no such thing. Nothing is changed.
func (c *Cluster) preemption(p *pod) (*node, []*pod) {
	var best *node
	var victims []*pod
	for _, n := range c.nodes {
		chosen := c.victimsOn(p, n)
		if chosen == nil {
			continue
		}
		// Nothing has been evicted yet, so preferred sees the room as it is.
		if best == nil || len(chosen) < len(victims) ||
			len(chosen) == len(victims) && preferred(n, best) {
			best, victims = n, chosen
		}
	}
	return best, victims
}

// victimsOn chooses the pods to evict from n so that it takes p, in the order in
// which they are to go. It returns nil if the node is out of the question.
func (c *Cluster) victimsOn(p *pod, n *node) []*pod {
	if c.barred(p, n) != "" {
		return nil
	}
	var chosen []*pod
	gone := map[*pod]bool{}
	for c.reason(p, n, gone) != "" {
		q := nextVictim(p, n, gone)
		if q == nil {
			return nil
		}
		gone[q] = true
		chosen = append(chosen, q)
	}
	// Later choices may have made earlier ones needless.
	for i := len(chosen) - 1; i >= 0; i-- {
		delete(gone, chosen[i])
		if c.reason(p, n, gone) == "" {
			chosen = slices.Delete(chosen, i, i+1)
		} else {
			gone[chosen[i]] = true
		}
	}
	return chosen
}

// mayEvict says whether p may evict q from n.
func mayEvict(p, q *pod, n *node) bool {
	mine, theirs := p.ns.tenant, q.ns.tenant
	if q.spec.Priority < p.spec.Priority {
		return true
	}
	// A tenant can also claim what it was promised from another one that has
	// more than it was promised.
	return mine != theirs && n.tenant == "" &&
		fits(plus(mine.shared, p.request), mine.guarantee) &&
		!fits(theirs.shared, theirs.guarantee)
}

// nextVictim picks the pod to choose next, or nil if there is none p may evict.
func nextVictim(p *pod, n *node, gone map[*pod]bool) *pod {
	// order sorts a before b if a should go first.
	order := func(a, b *pod) int {
		ta, tb := a.ns.tenant, b.ns.tenant
		if ta != tb {
			// Other tenants pay before p's own.
			switch p.ns.tenant {
			case ta:
				return 1
			case tb:
				return -1
			}
			return cmp.Or(
				cmp.Compare(shareOf(tb.shared, tb.guarantee), shareOf(ta.shared, ta.guarantee)),
				cmp.Compare(ta.name, tb.name),
			)
		}
		// Within a tenant: lowest priority, then youngest.
		return cmp.Or(cmp.Compare(a.spec.Priority, b.spec.Priority), byAge(b, a))
	}
	var pick *pod
	for q := range n.pods {
		if gone[q] || !mayEvict(p, q, n) {
			continue
		}
		if pick == nil || order(q, pick) < 0 {
			pick = q
		}
	}
	return pick
}
