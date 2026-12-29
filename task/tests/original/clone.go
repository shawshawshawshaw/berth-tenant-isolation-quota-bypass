package berth

import (
	"maps"
	"slices"
)

// What goes in and out is copied here.

func cloneSpec(s PodSpec) PodSpec {
	s.Labels = maps.Clone(s.Labels)
	s.Containers = slices.Clone(s.Containers)
	s.Selector = maps.Clone(s.Selector)
	return s
}

func podView(p *pod) PodView {
	v := PodView{
		Namespace: p.ns.name,
		Name:      p.name,
		UID:       p.uid,
		Workload:  p.workload,
		Phase:     p.phase,
		Spec:      cloneSpec(p.spec),
	}
	if p.node != nil {
		v.Node = p.node.name
	}
	return v
}

// nodeView describes n and the given pods on it.
func nodeView(n *node, pods []Ref) NodeView {
	return NodeView{
		Name:     n.name,
		Tenant:   n.tenant,
		Capacity: n.capacity,
		Free:     n.free(),
		Labels:   n.labels,
		Taints:   n.taints,
		Cordoned: n.cordoned,
		Pods:     pods,
	}
}
