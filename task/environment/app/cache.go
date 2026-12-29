package berth

import (
	"maps"
	"slices"
	"strings"
)

// Pods of one workload, and many others, look alike to the static part of the
// filter, so its results are kept from call to call.

// staticKey stands for a kind of pod and a node. The cache is dropped whenever a
// node changes.
type staticKey struct {
	pin, rules, node string
}

type staticCache map[staticKey]string

func (s staticCache) drop() {
	clear(s)
}

func (c *Cluster) staticReason(p *pod, n *node) string {
	key := staticKey{pin: p.spec.Node, rules: p.rules, node: n.name}
	reason, ok := c.static[key]
	if !ok {
		reason = c.staticFilter(p, n)
		c.static[key] = reason
	}
	return reason
}

// rulesOf encodes tolerations and selector.
func rulesOf(s PodSpec) string {
	var b strings.Builder
	b.WriteString(strings.Join(s.Tolerates, ","))
	for _, key := range slices.Sorted(maps.Keys(s.Selector)) {
		b.WriteString("|" + key + "=" + s.Selector[key])
	}
	return b.String()
}
