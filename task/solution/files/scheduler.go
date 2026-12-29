package berth

// schedule makes one pass over the Pending pods.
func (c *Cluster) schedule() {
	q := c.pending()
	for p := q.next(); p != nil; p = q.next() {
		if w := c.workloadOf(p); w != nil && w.together {
			c.tryTogether(p, q)
		} else {
			c.try(p, new(journal))
		}
	}
}

// try places p, evicting others for it if it has to and may. It notes what it
// does in done and says whether p found a place.
func (c *Cluster) try(p *pod, done *journal) bool {
	n := c.bestNode(p)
	if n == nil {
		var victims []*pod
		if n, victims = c.preemption(p); n == nil {
			return false
		}
		for _, q := range victims {
			done.note(q)
			c.evict(q, p.ref())
		}
	}
	done.note(p)
	place(p, n)
	return true
}
