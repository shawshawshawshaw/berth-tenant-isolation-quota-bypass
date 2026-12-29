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
		q := c.nextVictim(p, n, gone)
		if q == nil {
			return nil
		}
		gone[q] = true
		chosen = append(chosen, q)
	}
	// Later choices may have made earlier ones needless.
	for i := len(chosen) - 1; i >= 0; i-- {
		if rest := slices.Concat(chosen[:i], chosen[i+1:]); c.suffices(p, n, rest) {
			chosen = rest
		}
	}
	return chosen
}

// suffices says whether evicting these pods, in this order, is allowed step by
// step and leaves a node that takes p. Sparing one pod can take away the right
// to evict another, so every step is checked again.
func (c *Cluster) suffices(p *pod, n *node, victims []*pod) bool {
	gone := map[*pod]bool{}
	for _, q := range victims {
		if !c.mayEvict(p, q, n, gone) {
			return false
		}
		gone[q] = true
	}
	return c.reason(p, n, gone) == ""
}

// mayEvict says whether p may evict q from n once the pods in gone have left.
func (c *Cluster) mayEvict(p, q *pod, n *node, gone map[*pod]bool) bool {
	mine, theirs := p.ns.tenant, q.ns.tenant
	if mine == theirs || q.spec.Priority < p.spec.Priority {
		return q.spec.Priority < p.spec.Priority && !c.sameGang(p, q)
	}
	// Across tenants only guarantees count, and they are compared where the two
	// part in the tree. A tenant has no claim against one below it.
	claimant, holder := branch(mine, theirs), branch(theirs, mine)
	if n.tenant != "" || claimant == nil ||
		!fits(plus(sharedWithout(claimant, gone), p.request), claimant.guarantee) {
		return false
	}
	// There is no holder if q's tenant is above p's.
	return holder == nil || !fits(sharedWithout(holder, gone), holder.guarantee)
}

// sharedWithout is the shared use of t once the pods in gone have left the
// shared node they are on. Only on shared nodes do pods of one tenant evict
// those of another, so it is never asked about another kind of node.
func sharedWithout(t *tenant, gone map[*pod]bool) Res {
	use := t.shared
	for q := range gone {
		if q.ns.tenant.coveredBy(t.name) {
			use = minus(use, q.request)
		}
	}
	return use
}

// goesFirst returns the one of two pods of a tenant that is to be evicted first:
// the one with the lower priority, or else the younger one. a may be nil.
func goesFirst(a, b *pod) *pod {
	if a == nil || cmp.Or(cmp.Compare(b.spec.Priority, a.spec.Priority), byAge(a, b)) < 0 {
		return b
	}
	return a
}

// nextVictim picks the pod to choose next, or nil if there is none p may evict.
func (c *Cluster) nextVictim(p *pod, n *node, gone map[*pod]bool) *pod {
	var own *pod
	others := map[*tenant]*pod{} // the first to go of each other tenant
	for q := range n.pods {
		if gone[q] || !c.mayEvict(p, q, n, gone) {
			continue
		}
		if t := q.ns.tenant; t == p.ns.tenant {
			own = goesFirst(own, q)
		} else {
			others[t] = goesFirst(others[t], q)
		}
	}
	// Other tenants pay before p's own, the largest share first.
	payer := descend(others, func(a, b *tenant) bool {
		shareA := shareOf(sharedWithout(a, gone), a.guarantee)
		shareB := shareOf(sharedWithout(b, gone), b.guarantee)
		return cmp.Or(shareB.compare(shareA), cmp.Compare(a.name, b.name)) < 0
	})
	if payer == nil {
		return own
	}
	return others[payer]
}
