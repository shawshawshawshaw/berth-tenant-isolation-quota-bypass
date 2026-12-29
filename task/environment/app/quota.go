package berth

// requestOf returns what a pod needs on a node.
func requestOf(init, containers []Res) Res {
	request := sum(containers)
	for _, r := range init {
		request = Res{CPU: max(request.CPU, r.CPU), Mem: max(request.Mem, r.Mem)}
	}
	return request
}

func sum(all []Res) Res {
	var total Res
	for _, r := range all {
		total = plus(total, r)
	}
	return total
}

func plus(a, b Res) Res {
	return Res{CPU: a.CPU + b.CPU, Mem: a.Mem + b.Mem}
}

func minus(a, b Res) Res {
	return Res{CPU: a.CPU - b.CPU, Mem: a.Mem - b.Mem}
}

// fits says whether a is at most b in both CPU and memory.
func fits(a, b Res) bool {
	return a.CPU <= b.CPU && a.Mem <= b.Mem
}

// within says whether a charge may grow by more.
func within(charged, more, bound Quota) bool {
	return fits(plus(charged.Res, more.Res), bound.Res) &&
		charged.Pods+more.Pods <= bound.Pods
}

// affords says whether the namespace, its tenant and the parent have room for
// more.
func (ns *namespace) affords(more Quota) bool {
	t := ns.tenant
	return within(ns.charged, more, ns.quota) && within(t.charged, more, t.limit) &&
		(t.parent == nil || within(t.parent.charged, more, t.parent.limit))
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
	addCharge(&p.ns.charged, p.cost, 1)
	p.ns.tenant.count(p.cost, 1, Res{})
}

func uncharge(p *pod) {
	addCharge(&p.ns.charged, negated(p.cost), -1)
	p.ns.tenant.count(negated(p.cost), -1, Res{})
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

// resizeTotals changes the request and cost of a pod wherever they are counted.
func resizeTotals(p *pod, request, cost Res) {
	n := p.node
	if n != nil {
		vacate(p)
	}
	uncharge(p)
	p.request, p.cost = request, cost
	charge(p)
	if n != nil {
		occupy(p, n)
	}
}

// handOver gives a namespace, with all that is counted for it, to a new tenant.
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

// reparent hangs t, with its charge, below another parent.
func reparent(t, parent *tenant) {
	t.parent.count(negated(t.charged.Res), -t.charged.Pods, Res{})
	t.parent = parent
	parent.count(t.charged.Res, t.charged.Pods, Res{})
}
