package berth

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
)

// workload keeps a number of numbered pods in existence.
type workload struct {
	replicas int
	spec     PodSpec
	together bool // its pods are placed all or none
}

func (c *Cluster) setWorkload(who Caller, r SetWorkload) error {
	ns, err := c.namespaceFor(who, r.Namespace)
	if err != nil {
		return err
	}
	c.workloads[Ref{Namespace: ns.name, Name: r.Name}] = &workload{
		replicas: r.Replicas,
		spec:     cloneSpec(r.Spec),
		together: r.Together,
	}
	// Pods that stay keep the spec they were created with.
	trim(ns, r.Name, r.Replicas)
	return nil
}

func (c *Cluster) removeWorkload(who Caller, r RemoveWorkload) error {
	ns, err := c.namespaceFor(who, r.Namespace)
	if err != nil {
		return err
	}
	at := Ref{Namespace: ns.name, Name: r.Name}
	if c.workloads[at] == nil {
		return ErrNotFound
	}
	delete(c.workloads, at)
	trim(ns, r.Name, 0)
	return nil
}

// workloadOf returns the workload that owns p, or nil.
func (c *Cluster) workloadOf(p *pod) *workload {
	if p.workload == "" {
		return nil
	}
	return c.workloads[Ref{Namespace: p.ns.name, Name: p.workload}]
}

// trim deletes the pods the workload owns from the given number up.
func trim(ns *namespace, workload string, from int) {
	var surplus []*pod
	for _, p := range ns.pods {
		if p.workload == workload && p.number >= from {
			surplus = append(surplus, p)
		}
	}
	slices.SortFunc(surplus, func(a, b *pod) int { return cmp.Compare(a.number, b.number) })
	for _, p := range surplus {
		remove(p)
	}
}

// reconcile creates the pods that workloads are missing. A pod that the quotas
// refuse is simply still missing the next time.
func (c *Cluster) reconcile() {
	// The order decides who gets the last bit of a quota.
	for _, at := range slices.SortedFunc(maps.Keys(c.workloads), byName) {
		if ns := c.namespaces[at.Namespace]; ns != nil {
			c.fill(ns, at.Name, c.workloads[at])
		}
	}
}

func (c *Cluster) fill(ns *namespace, name string, w *workload) {
	for i := range w.replicas {
		podName := name + "-" + strconv.Itoa(i)
		// A pod of that name that the workload does not own is left alone.
		if ns.pods[podName] != nil {
			continue
		}
		if p, err := c.create(ns, podName, w.spec); err == nil {
			p.workload, p.number = name, i
		}
	}
}
