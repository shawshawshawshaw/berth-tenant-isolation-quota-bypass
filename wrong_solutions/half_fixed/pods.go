package berth

import (
	"cmp"
	"maps"
	"slices"
)

// pod is one unit of work. It belongs to whoever owns its namespace now.
type pod struct {
	ns       *namespace
	name     string
	uid      int64 // counts the pods of the cluster; lower is older
	workload string
	spec     PodSpec
	request  Res    // the room it needs on a node
	cost     Res    // what it is charged for
	rules    string // cache key for the parts of spec that never change
	phase    Phase
	node     *node // set exactly while Running
}

func (p *pod) ref() Ref {
	return Ref{Namespace: p.ns.name, Name: p.name}
}

func byName(a, b Ref) int {
	return cmp.Or(cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name))
}

func byAge(a, b *pod) int {
	return cmp.Compare(a.uid, b.uid)
}

func oldestFirstOn(n *node) []*pod {
	return slices.SortedFunc(maps.Keys(n.pods), byAge)
}

func (c *Cluster) submit(who Caller, r Submit) error {
	ns, err := c.namespaceFor(who, r.Namespace)
	if err != nil {
		return err
	}
	if ns.pods[r.Name] != nil {
		return ErrExists
	}
	if !ns.affords(Quota{Res: requestOf(r.Spec.Init, r.Spec.Containers), Pods: 1}) {
		return ErrQuota
	}
	c.create(ns, r.Name, r.Spec)
	return nil
}

// create adds a Pending pod.
func (c *Cluster) create(ns *namespace, name string, spec PodSpec) *pod {
	c.created++
	p := &pod{
		ns:      ns,
		name:    name,
		uid:     c.created,
		spec:    cloneSpec(spec),
		request: requestOf(spec.Init, spec.Containers),
		cost:    requestOf(spec.Init, spec.Containers),
		rules:   rulesOf(spec),
		phase:   Pending,
	}
	ns.pods[name] = p
	charge(p)
	record(p, Created, "", Ref{})
	return p
}

func (c *Cluster) resize(who Caller, r Resize) error {
	p, err := c.podFor(who, r.Namespace, r.Name)
	if err != nil {
		return err
	}
	if p.phase == Finished {
		return ErrConflict
	}
	cost := sum(r.Containers)
	if !within(p.ns.charged, Quota{Res: minus(cost, p.cost)}, p.ns.quota) {
		return ErrQuota
	}
	p.spec.Containers = r.Containers
	resizeTotals(p, requestOf(p.spec.Init, r.Containers), cost)
	if p.node != nil && !fits(p.node.used, p.node.capacity) {
		return ErrUnfit
	}
	return nil
}

func (c *Cluster) bind(who Caller, r Bind) error {
	p, err := c.podFor(who, r.Namespace, r.Name)
	if err != nil {
		return err
	}
	n := c.nodes[r.Node]
	if n == nil || !c.seesNode(who, n) {
		return ErrNotFound
	}
	if p.phase == Finished {
		return ErrConflict
	}
	// The caller has chosen the node, so only its state matters.
	if p.node != nil {
		vacate(p)
	}
	if n.cordoned || !fits(plus(n.used, p.request), n.capacity) {
		return ErrUnfit
	}
	place(p, n)
	return nil
}

func (c *Cluster) finish(who Caller, r Finish) error {
	p, err := c.podFor(who, r.Namespace, r.Name)
	if err != nil {
		return err
	}
	if p.phase != Running {
		return ErrConflict
	}
	release(p)
	p.phase = Finished
	record(p, Ended, "", Ref{})
	return nil
}

func (c *Cluster) delete(who Caller, r Delete) error {
	p, err := c.podFor(who, r.Namespace, r.Name)
	if err != nil {
		return err
	}
	remove(p)
	return nil
}

// remove takes an existing pod out of its namespace.
func remove(p *pod) {
	release(p)
	delete(p.ns.pods, p.name)
	record(p, Deleted, "", Ref{})
}

// release gives back everything a pod holds: its room and its charge.
func release(p *pod) {
	if p.node != nil {
		vacate(p)
	}
	uncharge(p)
}

// place puts a pod on a node that takes it, moving it if it is Running.
func place(p *pod, n *node) {
	if p.node != nil {
		vacate(p)
	}
	occupy(p, n)
	p.phase = Running
	record(p, Placed, n.name, Ref{})
}

// evict sends a Running pod back to Pending. by is the pod that needed the room,
// if that is why.
func (c *Cluster) evict(p *pod, by Ref) {
	from := p.node.name
	if owner := c.namespaces[by.Namespace]; owner != nil && owner.tenant != p.ns.tenant {
		by = Ref{} // not the business of this tenant
	}
	vacate(p)
	p.phase = Pending
	record(p, Evicted, from, by)
}
