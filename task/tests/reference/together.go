package berth

import (
	"cmp"
	"slices"
)

// The pods of a workload with Together are placed by the scheduler all or none.

// heldBack names the workloads of ns whose pods the scheduler may not place yet:
// those with Together that do not own all their pods.
func (c *Cluster) heldBack(ns *namespace) map[string]bool {
	owned := map[string]int{}
	for _, p := range ns.pods {
		owned[p.workload]++
	}
	held := map[string]bool{}
	for name, count := range owned {
		w := c.workloads[Ref{Namespace: ns.name, Name: name}]
		if w != nil && w.together && count < w.replicas {
			held[name] = true
		}
	}
	return held
}

// tryTogether tries first and the other queued pods of its workload in one go.
// If one of them finds no place, nothing that was done for any of them remains.
// They have had their turn either way.
func (c *Cluster) tryTogether(first *pod, q queue) {
	pods := append(q.takeWorkload(first), first)
	slices.SortFunc(pods, func(a, b *pod) int { return cmp.Compare(a.number, b.number) })
	var done journal
	for _, p := range pods {
		if !c.try(p, &done) {
			done.undo()
			return
		}
	}
}

// sameGang says whether q belongs to a workload with Together that p belongs to.
// Such pods never evict each other.
func (c *Cluster) sameGang(p, q *pod) bool {
	w := c.workloadOf(p)
	return w != nil && w.together && q.ns == p.ns && q.workload == p.workload
}

// journal remembers how pods were before the scheduler moved them. Placing and
// evicting are all it does to them, so this is all there is to take back.
type journal []step

type step struct {
	pod    *pod
	node   *node // nil if the pod was Pending
	events int   // length of the history of its namespace
}

// note must be called before p is placed or evicted.
func (j *journal) note(p *pod) {
	*j = append(*j, step{pod: p, node: p.node, events: len(p.ns.events)})
}

// undo takes the steps back, the last one first. The totals follow the pods, and
// the events of the steps are dropped as if they had never happened.
func (j journal) undo() {
	for _, s := range slices.Backward(j) {
		if s.node == nil {
			vacate(s.pod)
			s.pod.phase = Pending
		} else {
			occupy(s.pod, s.node)
			s.pod.phase = Running
		}
		s.pod.ns.events = s.pod.ns.events[:s.events]
	}
}
