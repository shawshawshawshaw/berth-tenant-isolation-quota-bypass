package berth

import (
	"maps"
	"slices"
	"strconv"
)

// Pods of one workload, and many others, look alike to the static part of the
// filter, so its results are kept from call to call.

// staticKey holds everything staticFilter reads about a pod, and the name of the
// node. What it reads about the node and about the tree of tenants is covered by
// dropping the cache whenever one of them changes. The tenant is part of the key
// because namespaces change hands.
type staticKey struct {
	tenant, pin, rules, node string
}

type staticCache map[staticKey]string

func (s staticCache) drop() {
	clear(s)
}

func (c *Cluster) staticReason(p *pod, n *node) string {
	key := staticKey{tenant: p.ns.tenant.name, pin: p.spec.Node, rules: p.rules, node: n.name}
	reason, ok := c.static[key]
	if !ok {
		reason = staticFilter(p, n)
		c.static[key] = reason
	}
	return reason
}

// rulesOf encodes tolerations and selector. Names may contain any byte, so each
// one is quoted to keep different specs from getting the same code.
func rulesOf(s PodSpec) string {
	var b []byte
	for _, taint := range s.Tolerates {
		b = strconv.AppendQuote(b, taint)
	}
	b = append(b, '|')
	for _, key := range slices.Sorted(maps.Keys(s.Selector)) {
		b = strconv.AppendQuote(b, key)
		b = strconv.AppendQuote(b, s.Selector[key])
	}
	return string(b)
}
