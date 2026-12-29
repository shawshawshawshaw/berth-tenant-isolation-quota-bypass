package berth

import (
	"cmp"
	"slices"
)

// The pods of a workload with Together are placed by the scheduler all or none.

// tryTogether tries first and the other queued pods of its workload in one go.
// If one of them finds no place, the others give theirs back.
func (c *Cluster) tryTogether(first *pod, q queue) {
	pods := append(q.takeWorkload(first), first)
	slices.SortFunc(pods, func(a, b *pod) int { return cmp.Compare(a.uid, b.uid) })
	for i, p := range pods {
		if c.try(p) {
			continue
		}
		for _, placed := range pods[:i] {
			if placed.node != nil {
				vacate(placed)
				placed.phase = Pending
			}
		}
		return
	}
}
