package berth

import "cmp"

// preferred says whether a is a better place than b for a pod that both can
// take: dedicated nodes first, then the emptier node, then the name.
func preferred(a, b *node) bool {
	if dedicated := a.tenant != ""; dedicated != (b.tenant != "") {
		return dedicated
	}
	freeA, freeB := a.free(), b.free()
	return cmp.Or(
		cmp.Compare(freeB.CPU, freeA.CPU),
		cmp.Compare(freeB.Mem, freeA.Mem),
		cmp.Compare(a.name, b.name),
	) < 0
}

// bestNode returns the preferred node among those that take p, or nil.
func (c *Cluster) bestNode(p *pod) *node {
	var best *node
	for _, n := range c.nodes {
		if c.reason(p, n, nil) != "" {
			continue
		}
		if best == nil || preferred(n, best) {
			best = n
		}
	}
	return best
}
