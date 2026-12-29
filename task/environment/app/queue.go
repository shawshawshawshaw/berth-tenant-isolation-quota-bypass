package berth

import (
	"cmp"
	"slices"
)

// queue holds the pods one pass has yet to try, by tenant.
type queue map[*tenant][]*pod

// pending collects the pods that are Pending now. A pass tries these and no
// others, so a pod evicted during the pass waits for the next one.
func (c *Cluster) pending() queue {
	q := queue{}
	for _, ns := range c.namespaces {
		for _, p := range ns.pods {
			if p.phase == Pending {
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

// next removes and returns the pod to try now, or nil: the most important one,
// and among equals one of the tenant with the smallest share.
func (q queue) next() *pod {
	var turn *tenant
	for t := range q {
		if turn == nil || cmp.Or(
			cmp.Compare(q[turn][0].spec.Priority, q[t][0].spec.Priority),
			cmp.Compare(shareOf(t.shared, t.guarantee), shareOf(turn.shared, turn.guarantee)),
			cmp.Compare(t.name, turn.name),
		) < 0 {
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
