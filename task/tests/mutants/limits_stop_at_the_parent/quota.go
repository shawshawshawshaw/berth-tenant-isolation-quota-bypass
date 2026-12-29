package berth

import "math"

// Quantities go up to the largest int64 and their sums could go beyond it. No
// total here can: a charge only grows while it stays within a quota or a limit,
// which are int64, and this holds for every tenant up the tree, also when
// namespaces and tenants move. Shared use and the use of a node are parts of
// charges. The one sum that can overflow is the request of a pod not yet
// admitted. A total that moves is taken away before it is added again, so that a
// tenant above both ends never counts it twice.

// requestOf returns what a pod needs. ok is false if that is more than an int64
// holds, and therefore more than any quota allows.
func requestOf(init, containers []Res) (request Res, ok bool) {
	for _, r := range containers {
		if r.CPU > math.MaxInt64-request.CPU || r.Mem > math.MaxInt64-request.Mem {
			return Res{}, false
		}
		request = plus(request, r)
	}
	for _, r := range init {
		request = Res{CPU: max(request.CPU, r.CPU), Mem: max(request.Mem, r.Mem)}
	}
	return request, true
}

func plus(a, b Res) Res {
	return Res{CPU: a.CPU + b.CPU, Mem: a.Mem + b.Mem}
}

func minus(a, b Res) Res {
	return Res{CPU: a.CPU - b.CPU, Mem: a.Mem - b.Mem}
}

// fits says whether a is at most b in both CPU and memory. A negative amount, as
// in a change that shrinks a pod, fits into any room.
func fits(a, b Res) bool {
	return a.CPU <= b.CPU && a.Mem <= b.Mem
}

// within says whether a charge may grow by more. Only what grows is judged: a
// charge that is already above its bound does not block unrelated changes.
func within(charged, more, bound Quota) bool {
	grows := func(charged, more, bound int64) bool {
		return more <= 0 || more <= bound-charged
	}
	return grows(charged.CPU, more.CPU, bound.CPU) &&
		grows(charged.Mem, more.Mem, bound.Mem) &&
		grows(charged.Pods, more.Pods, bound.Pods)
}

// affords says whether the namespace and every tenant above it have room for
// more.
func (ns *namespace) affords(more Quota) bool {
	return within(ns.charged, more, ns.quota) && limitsAllow(ns.tenant, nil, more)
}

// limitsAllow says whether the charge may grow by more for t and the tenants
// above it. Those that cover had already count it, so for them nothing grows.
func limitsAllow(t, had *tenant, more Quota) bool {
	for level := 0; level < 2 && t != nil && (had == nil || !had.coveredBy(t.name)); level, t = level+1, t.parent {
		if !within(t.charged, more, t.limit) {
			return false
		}
	}
	return true
}

func addCharge(q *Quota, r Res, pods int64) {
	q.Res = plus(q.Res, r)
	q.Pods += pods
}

func negated(r Res) Res {
	return minus(Res{}, r)
}

// count adds to the totals of t and of every tenant above it. It does nothing
// for no tenant.
func (t *tenant) count(charged Res, pods int64, shared Res) {
	for ; t != nil; t = t.parent {
		addCharge(&t.charged, charged, pods)
		t.shared = plus(t.shared, shared)
	}
}

func charge(p *pod) {
	addCharge(&p.ns.charged, p.request, 1)
	p.ns.tenant.count(p.request, 1, Res{})
}

func uncharge(p *pod) {
	addCharge(&p.ns.charged, negated(p.request), -1)
	p.ns.tenant.count(negated(p.request), -1, Res{})
}

// occupy and vacate keep the totals of a node and of shared use in step with
// where pods are.
func occupy(p *pod, n *node) {
	p.node = n
	n.pods[p] = true
	n.used = plus(n.used, p.request)
	if n.tenant == "" {
		p.ns.tenant.count(Res{}, 0, p.request)
	}
}

func vacate(p *pod) {
	n := p.node
	p.node = nil
	delete(n.pods, p)
	n.used = minus(n.used, p.request)
	if n.tenant == "" {
		p.ns.tenant.count(Res{}, 0, negated(p.request))
	}
}

// resizeTotals changes the request of a charged pod wherever it is counted.
func resizeTotals(p *pod, request Res) {
	n := p.node
	if n != nil {
		vacate(p)
	}
	uncharge(p)
	p.request = request
	charge(p)
	if n != nil {
		occupy(p, n)
	}
}

// handOver gives a namespace, with all that is counted for it, to a new tenant.
// Pods on nodes that the new tenant may not use are still to be evicted; they are
// on dedicated nodes and so not part of any shared use.
func handOver(ns *namespace, to *tenant) {
	var shared Res
	for _, p := range ns.pods {
		if p.node != nil && p.node.tenant == "" {
			shared = plus(shared, p.request)
		}
	}
	ns.tenant.count(negated(ns.charged.Res), -ns.charged.Pods, negated(shared))
	ns.tenant = to
	to.count(ns.charged.Res, ns.charged.Pods, shared)
}

// reparent hangs t, with all that is counted for it, below another parent.
func reparent(t, parent *tenant) {
	t.parent.count(negated(t.charged.Res), -t.charged.Pods, negated(t.shared))
	t.parent = parent
	parent.count(t.charged.Res, t.charged.Pods, t.shared)
}

// reassign dedicates a node to another tenant, or to none. Pods that stay move
// into or out of the shared use of their tenants.
func reassign(n *node, owner string) {
	wasShared, isShared := n.tenant == "", owner == ""
	n.tenant = owner
	if wasShared == isShared {
		return
	}
	for p := range n.pods {
		change := p.request
		if wasShared {
			change = negated(change)
		}
		p.ns.tenant.count(Res{}, 0, change)
	}
}
