package berth

// record appends to the history of the pod's namespace. Numbering is per
// namespace, so that it tells nothing about the rest of the cluster.
func record(p *pod, kind, node string, by Ref) {
	ns := p.ns
	ns.events = append(ns.events, Event{
		Seq:  int64(len(ns.events)) + 1,
		Pod:  p.name,
		Kind: kind,
		Node: node,
		By:   by,
	})
}
