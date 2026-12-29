package berth

// Cluster holds tenants, nodes, namespaces and their pods.
type Cluster struct {
	tenants    map[string]*tenant
	nodes      map[string]*node
	namespaces map[string]*namespace
	workloads  map[Ref]*workload
	static     staticCache
	created    int64 // pods created so far, which gives the next pod its age
}

// New returns an empty cluster.
func New() *Cluster {
	return &Cluster{
		tenants:    map[string]*tenant{},
		nodes:      map[string]*node{},
		namespaces: map[string]*namespace{},
		workloads:  map[Ref]*workload{},
		static:     staticCache{},
	}
}

// Do makes one call on behalf of who, as docs/CONTRACT.md describes it.
func (c *Cluster) Do(who Caller, req Request) (any, error) {
	if err := validate(req); err != nil {
		return nil, err
	}
	if err := c.authorize(who, req); err != nil {
		return nil, err
	}
	// Queries return here, so that they never set off the scheduler.
	switch r := req.(type) {
	case GetPod:
		return answer(c.getPod(who, r))
	case ListPods:
		return answer(c.listPods(who, r))
	case ListNodes:
		return c.listNodes(who), nil
	case ListEvents:
		return answer(c.listEvents(who, r))
	case GetUsage:
		return answer(c.getUsage(who, r))
	case Explain:
		return answer(c.explain(who, r))
	}
	if err := c.change(who, req); err != nil {
		return nil, err
	}
	c.reconcile()
	c.schedule()
	return nil, nil
}

// answer keeps a failed query from handing out a zero reply.
func answer[T any](reply T, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return reply, nil
}

// change applies a request that changes the cluster. Every handler checks all
// it has to before it changes anything, so a failed call leaves no trace.
func (c *Cluster) change(who Caller, req Request) error {
	switch r := req.(type) {
	case AddTenant:
		return c.addTenant(r)
	case SetTenant:
		return c.setTenant(r)
	case MoveTenant:
		return c.moveTenant(r)
	case AddNode:
		return c.addNode(r)
	case SetNode:
		return c.setNode(r)
	case RemoveNode:
		return c.removeNode(r)
	case AddNamespace:
		return c.addNamespace(r)
	case SetQuota:
		return c.setQuota(r)
	case MoveNamespace:
		return c.moveNamespace(r)
	case RemoveNamespace:
		return c.removeNamespace(r)
	case Submit:
		return c.submit(who, r)
	case Resize:
		return c.resize(who, r)
	case Bind:
		return c.bind(who, r)
	case Finish:
		return c.finish(who, r)
	case Delete:
		return c.delete(who, r)
	case SetWorkload:
		return c.setWorkload(who, r)
	case RemoveWorkload:
		return c.removeWorkload(who, r)
	default:
		return ErrInvalid
	}
}

// authorize rejects callers that do not exist and tenants that ask for what is
// reserved for the operator.
func (c *Cluster) authorize(who Caller, req Request) error {
	if who.Tenant == "" {
		return nil
	}
	if c.tenants[who.Tenant] == nil || operatorOnly(req) {
		return ErrDenied
	}
	return nil
}

func operatorOnly(req Request) bool {
	switch req.(type) {
	case AddTenant, SetTenant, MoveTenant, AddNode, SetNode, RemoveNode,
		AddNamespace, SetQuota, MoveNamespace, RemoveNamespace, Finish:
		return true
	}
	return false
}

// namespaceFor, podFor and nodeFor look a thing up for a caller. What the caller
// may not see is reported exactly like what does not exist.
func (c *Cluster) namespaceFor(who Caller, name string) (*namespace, error) {
	ns := c.namespaces[name]
	if ns == nil {
		return nil, ErrNotFound
	}
	if !seesTenant(who, ns.tenant) {
		return nil, ErrDenied
	}
	return ns, nil
}

func (c *Cluster) podFor(who Caller, namespace, name string) (*pod, error) {
	ns, err := c.namespaceFor(who, namespace)
	if err != nil {
		return nil, err
	}
	p := ns.pods[name]
	if p == nil {
		return nil, ErrNotFound
	}
	return p, nil
}

func (c *Cluster) nodeFor(who Caller, name string) (*node, error) {
	n := c.nodes[name]
	if n == nil || !c.seesNode(who, n) {
		return nil, ErrNotFound
	}
	return n, nil
}
