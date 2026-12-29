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
	uid      int64 // counts the pods of the namespace
	age      int64 // counts the pods of the cluster; lower is older
	workload string
	number   int // place in the workload
	spec     PodSpec
	request  Res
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
	return cmp.Compare(a.age, b.age)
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
	_, err = c.create(ns, r.Name, r.Spec)
	return err
}

// create adds a Pending pod if the quotas allow it. Submit and the workload
// controller both come through here, so that both are held to the same rules.
func (c *Cluster) create(ns *namespace, name string, spec PodSpec) (*pod, error) {
	request, ok := requestOf(spec.Init, spec.Containers)
	if !ok || !ns.affords(Quota{Res: request, Pods: 1}) {
		return nil, ErrQuota
	}
	ns.uids++
	c.created++
	p := &pod{
		ns:      ns,
		name:    name,
		uid:     ns.uids,
		age:     c.created,
		spec:    cloneSpec(spec),
		request: request,
		rules:   rulesOf(spec),
		phase:   Pending,
	}
	ns.pods[name] = p
	charge(p)
	record(p, Created, "", Ref{})
	return p, nil
}

func (c *Cluster) resize(who Caller, r Resize) error {
	p, err := c.podFor(who, r.Namespace, r.Name)
	if err != nil {
		return err
	}
	if p.phase == Finished {
		return ErrConflict
	}
	request, ok := requestOf(p.spec.Init, r.Containers)
	if !ok {
		return ErrQuota
	}
	change := minus(request, p.request)
	if !p.ns.affords(Quota{Res: change}) {
		return ErrQuota
	}
	if p.node != nil && !fits(change, p.node.free()) {
		return ErrUnfit
	}
	resizeTotals(p, request)
	p.spec.Containers = slices.Clone(r.Containers)
	return nil
}

func (c *Cluster) bind(who Caller, r Bind) error {
	p, err := c.podFor(who, r.Namespace, r.Name)
	if err != nil {
		return err
	}
	n, err := c.nodeFor(who, r.Node)
	if err != nil {
		return err
	}
	if p.phase == Finished {
		return ErrConflict
	}
	free := n.free()
	if p.node == n {
		free = plus(free, p.request)
	}
	if n.cordoned || !mayUse(n.tenant, p.ns.tenant) || !fits(p.request, free) {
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

// release gives back everything a pod holds: its room and its charge. A
// finished pod holds nothing.
func release(p *pod) {
	if p.phase == Finished {
		return
	}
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
	vacate(p)
	p.phase = Pending
	record(p, Evicted, from, by)
}
