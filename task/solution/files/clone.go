package berth

import (
	"maps"
	"slices"
)

// The cluster shares no map or slice with its callers: whatever comes in or goes
// out is copied here.

func cloneSpec(s PodSpec) PodSpec {
	s.Labels = maps.Clone(s.Labels)
	s.Init = slices.Clone(s.Init)
	s.Containers = slices.Clone(s.Containers)
	s.Selector = maps.Clone(s.Selector)
	s.Tolerates = slices.Clone(s.Tolerates)
	s.Near = slices.Clone(s.Near)
	s.Apart = slices.Clone(s.Apart)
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

// nodeView describes n. The refs are left to the caller of this function, which
// knows what may be shown.
func nodeView(n *node, pods []Ref) NodeView {
	return NodeView{
		Name:     n.name,
		Tenant:   n.tenant,
		Capacity: n.capacity,
		Free:     n.free(),
		Labels:   maps.Clone(n.labels),
		Taints:   slices.Clone(n.taints),
		Cordoned: n.cordoned,
		Pods:     pods,
	}
}
