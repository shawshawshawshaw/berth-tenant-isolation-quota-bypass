package berth

import (
	"cmp"
	"slices"
)

// queue holds the pods one pass has yet to try, by tenant. Priorities only order
// pods of one tenant; between tenants the tree and the shares decide.
type queue map[*tenant][]*pod

// pending collects the pods that are Pending now. A pass tries these and no
// others, so a pod evicted during the pass waits for the next one.
func (c *Cluster) pending() queue {
	q := queue{}
	for _, ns := range c.namespaces {
		held := c.heldBack(ns)
		for _, p := range ns.pods {
			if p.phase == Pending && !held[p.workload] {
				q[ns.tenant] = append(q[ns.tenant], p)
			}
		}
	}
	for _, pods := range q {
		slices.SortFunc(pods, func(a, b *pod) int {
			return cmp.Or(cmp.Compare(b.spec.Priority, a.spec.Priority), byAge(a, b))
		})
	}
	return q
}

// next removes and returns the pod to try now, or nil. The tenant is chosen
// anew every time because each placement changes shares.
func (q queue) next() *pod {
	first := func(a, b *tenant) bool {
		return cmp.Or(
			shareOf(a.shared, a.guarantee).compare(shareOf(b.shared, b.guarantee)),
			cmp.Compare(a.name, b.name),
		) < 0
	}
	var turn *tenant
	for t := range q {
		if turn == nil || first(t, turn) {
			turn = t
		}
	}
	if turn == nil {
		return nil
	}
	p := q[turn][0]
	q.keep(turn, q[turn][1:])
	return p
}

// takeWorkload removes and returns the pods still queued that share the workload
// of p.
func (q queue) takeWorkload(p *pod) []*pod {
	var taken, rest []*pod
	for _, other := range q[p.ns.tenant] {
		if other.ns == p.ns && other.workload == p.workload {
			taken = append(taken, other)
		} else {
			rest = append(rest, other)
		}
	}
	q.keep(p.ns.tenant, rest)
	return taken
}

// keep sets what is left of a tenant's pods; a tenant without any leaves the
// queue.
func (q queue) keep(t *tenant, pods []*pod) {
	if len(pods) == 0 {
		delete(q, t)
		return
	}
	q[t] = pods
}
