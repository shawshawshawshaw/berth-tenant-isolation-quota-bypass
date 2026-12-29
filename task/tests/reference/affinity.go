package berth

import "slices"

// Near and apart relate a pod to its neighbours, which the filter has already
// narrowed to pods of the same tenant on one node.

func hasLabel(p *pod, l Label) bool {
	value, ok := p.spec.Labels[l.Key]
	return ok && value == l.Value
}

func hasAnyLabel(p *pod, labels []Label) bool {
	return slices.ContainsFunc(labels, func(l Label) bool { return hasLabel(p, l) })
}

// hasNeighbours says whether every label in Near is found on some neighbour.
// Different labels may be found on different ones.
func hasNeighbours(p *pod, neighbours []*pod) bool {
	for _, l := range p.spec.Near {
		if !slices.ContainsFunc(neighbours, func(q *pod) bool { return hasLabel(q, l) }) {
			return false
		}
	}
	return true
}

// clashes says whether p keeps apart from a neighbour, or a neighbour from p.
func clashes(p *pod, neighbours []*pod) bool {
	return slices.ContainsFunc(neighbours, func(q *pod) bool {
		return hasAnyLabel(q, p.spec.Apart) || hasAnyLabel(p, q.spec.Apart)
	})
}
