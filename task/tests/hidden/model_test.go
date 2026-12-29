// An independent, deliberately naive model of berth, written from docs/CONTRACT.md.
// Only primary facts are stored; everything else is recomputed on every use, so
// that no bookkeeping can go stale.
package hidden_test

import (
	"cmp"
	"maps"
	"math/big"
	"slices"
	"strconv"

	"berth"
)

type mTenant struct {
	name      string
	parent    string // empty if there is none
	guarantee berth.Res
	limit     berth.Quota
}

type mNode struct {
	name, tenant string
	capacity     berth.Res
	labels       map[string]string
	taints       []string
	cordoned     bool
}

type mNamespace struct {
	name, tenant string
	quota        berth.Quota
	events       []berth.Event
}

type mPod struct {
	ns, name string
	uid      int64
	age      int
	workload string // owner, empty if none
	number   int    // number within the owner
	phase    berth.Phase
	node     string
	spec     berth.PodSpec
}

type mWorkload struct {
	ns, name string
	replicas int
	together bool
	spec     berth.PodSpec
}

type model struct {
	tenants    []*mTenant
	nodes      []*mNode
	namespaces []*mNamespace
	workloads  []*mWorkload
	pods       []*mPod // in order of creation
	ages       int
	stats      *stats // observes only, never read by the model
}

// stats counts what the generated calls actually reach.
type stats struct {
	count   map[string]int
	refused map[[2]string]map[int]bool // workload pods that a quota held back
	seen    map[string]bool            // what is counted only once per run
}

// note counts an event; it is a no-op unless somebody is collecting.
func (m *model) note(what string, n int) {
	if m.stats != nil {
		m.stats.count[what] += n
	}
}

// noteOnce counts an event once per run and key.
func (m *model) noteOnce(what, key string) {
	if m.stats != nil && !m.stats.seen[what+"\x00"+key] {
		m.stats.seen[what+"\x00"+key] = true
		m.note(what, 1)
	}
}

// 2: an empty cluster.
func newModel() *model { return &model{} }

// 2.1, 2.5: a change is made on a copy, which is kept only if the call succeeds.
func (m *model) Do(who berth.Caller, req berth.Request) (any, error) {
	if err := m.allowed(who, req); err != nil {
		return nil, err
	}
	if isQuery(req) {
		return m.query(who, req)
	}
	next := m.clone()
	if err := next.change(who, req); err != nil {
		return nil, err
	}
	next.reconcile()
	next.schedule()
	*m = *next
	return nil, nil
}

// api.go: the queries change nothing.
func isQuery(req berth.Request) bool {
	switch req.(type) {
	case berth.GetPod, berth.ListPods, berth.ListNodes, berth.ListEvents, berth.GetUsage, berth.Explain:
		return true
	}
	return false
}

// 2.1: a deep copy, so that a refused call leaves no trace.
func (m *model) clone() *model {
	c := &model{ages: m.ages, stats: m.stats}
	for _, t := range m.tenants {
		x := *t
		c.tenants = append(c.tenants, &x)
	}
	for _, n := range m.nodes {
		x := *n
		x.labels, x.taints = maps.Clone(n.labels), slices.Clone(n.taints)
		c.nodes = append(c.nodes, &x)
	}
	for _, s := range m.namespaces {
		x := *s
		x.events = slices.Clone(s.events)
		c.namespaces = append(c.namespaces, &x)
	}
	for _, w := range m.workloads {
		x := *w
		x.spec = cloneSpec(w.spec)
		c.workloads = append(c.workloads, &x)
	}
	for _, p := range m.pods {
		x := *p
		x.spec = cloneSpec(p.spec)
		c.pods = append(c.pods, &x)
	}
	return c
}

// 2.4: no map or slice is shared with anybody.
func cloneSpec(s berth.PodSpec) berth.PodSpec {
	s.Labels, s.Selector = maps.Clone(s.Labels), maps.Clone(s.Selector)
	s.Init, s.Containers = slices.Clone(s.Init), slices.Clone(s.Containers)
	s.Tolerates = slices.Clone(s.Tolerates)
	s.Near, s.Apart = slices.Clone(s.Near), slices.Clone(s.Apart)
	return s
}

// Lookups.

// 1: the tenant of that name, or nil.
func (m *model) tenant(name string) *mTenant {
	for _, t := range m.tenants {
		if t.name == name {
			return t
		}
	}
	return nil
}

// 1: the node of that name, or nil.
func (m *model) node(name string) *mNode {
	for _, n := range m.nodes {
		if n.name == name {
			return n
		}
	}
	return nil
}

// 1: the namespace of that name, or nil.
func (m *model) namespace(name string) *mNamespace {
	for _, s := range m.namespaces {
		if s.name == name {
			return s
		}
	}
	return nil
}

// 1: pods differ if namespace or name differ.
func (m *model) pod(ns, name string) *mPod {
	for _, p := range m.pods {
		if p.ns == ns && p.name == name {
			return p
		}
	}
	return nil
}

// 6: the workload of that name in the namespace, or nil.
func (m *model) workload(ns, name string) *mWorkload {
	for _, w := range m.workloads {
		if w.ns == ns && w.name == name {
			return w
		}
	}
	return nil
}

// 1: a pod belongs to the tenant of its namespace at this moment.
func (m *model) owner(p *mPod) string { return m.namespace(p.ns).tenant }

// 1: a tenant covers itself and all tenants below it.
func (m *model) covers(a, b string) bool {
	for t := b; t != ""; t = m.tenant(t).parent {
		if t == a {
			return true
		}
	}
	return false
}

// 1: the tenants from the top of the tree down to t.
func (m *model) path(t string) []string {
	var out []string
	for ; t != ""; t = m.tenant(t).parent {
		out = append(out, t)
	}
	slices.Reverse(out)
	return out
}

// 1: the tenants directly below t; those without a parent if t is empty.
func (m *model) below(t string) []string {
	var out []string
	for _, x := range m.tenants {
		if x.parent == t {
			out = append(out, x.name)
		}
	}
	return out
}

// 1: visibility of namespaces, and so of their pods, workloads and events.
func (m *model) seesNamespace(who berth.Caller, ns string) bool {
	s := m.namespace(ns)
	return s != nil && (who.Tenant == "" || m.covers(who.Tenant, s.tenant))
}

// 1: visibility of nodes: shared, or dedicated to somebody below or above.
func (m *model) seesNode(who berth.Caller, name string) bool {
	n := m.node(name)
	return n != nil && (who.Tenant == "" || n.tenant == "" || m.covers(who.Tenant, n.tenant) || m.covers(n.tenant, who.Tenant))
}

// Arithmetic, all of it unlimited.

type amount struct{ cpu, mem *big.Int }

// 1: nothing. The words live beside the numbers, so that an amount is one object
// for the collector: amounts are made millions of times.
func none() amount {
	v := new(struct {
		n [2]big.Int
		w [2][3]big.Word
	})
	v.n[0].SetBits(v.w[0][:0])
	v.n[1].SetBits(v.w[1][:0])
	return amount{&v.n[0], &v.n[1]}
}

// 1: makes a a quantity of the API.
func (a amount) set(r berth.Res) amount {
	a.cpu.SetInt64(r.CPU)
	a.mem.SetInt64(r.Mem)
	return a
}

// 1: a quantity of the API as an unlimited one.
func of(r berth.Res) amount { return none().set(r) }

// 1: adds b to a, separately for CPU and memory.
func (a amount) add(b amount) {
	a.cpu.Add(a.cpu, b.cpu)
	a.mem.Add(a.mem, b.mem)
}

// 1: takes b from a, separately for CPU and memory.
func (a amount) sub(b amount) {
	a.cpu.Sub(a.cpu, b.cpu)
	a.mem.Sub(a.mem, b.mem)
}

// 5.4: "exceed in CPU or in memory".
func (a amount) over(b amount) bool { return a.cpu.Cmp(b.cpu) > 0 || a.mem.Cmp(b.mem) > 0 }

// 7: answers are int64; section 3 keeps every reported number within that.
func (a amount) res() berth.Res {
	if !a.cpu.IsInt64() || !a.mem.IsInt64() {
		panic("model: a reported quantity does not fit int64")
	}
	return berth.Res{CPU: a.cpu.Int64(), Mem: a.mem.Int64()}
}

// 1: the sum over Containers, or the largest entry of Init if that is more.
func request(s berth.PodSpec) amount {
	sum, i := none(), none()
	for _, c := range s.Containers {
		sum.add(i.set(c))
	}
	for _, r := range s.Init {
		i.set(r)
		if i.cpu.Cmp(sum.cpu) > 0 {
			sum.cpu.Set(i.cpu)
		}
		if i.mem.Cmp(sum.mem) > 0 {
			sum.mem.Set(i.mem)
		}
	}
	return sum
}

type usage struct {
	amount
	pods *big.Int
}

var onePod = big.NewInt(1)

// 1: charge is the requests and number of the Pending and Running pods.
func (m *model) charge(counts func(*mPod) bool) usage {
	u := usage{none(), new(big.Int)}
	for _, p := range m.pods {
		if p.phase != berth.Finished && counts(p) {
			u.add(request(p.spec))
			u.pods.Add(u.pods, onePod)
		}
	}
	return u
}

// 1: the charge of a namespace.
func (m *model) namespaceCharge(ns string) usage {
	return m.charge(func(p *mPod) bool { return p.ns == ns })
}

// 1: the charge of a tenant: all pods of the tenants it covers.
func (m *model) tenantCharge(t string) usage {
	return m.charge(func(p *mPod) bool { return m.covers(t, m.owner(p)) })
}

// 7: a charge as reported by GetUsage.
func (u usage) quota() berth.Quota { return berth.Quota{Res: u.res(), Pods: u.pods.Int64()} }

// 1: every charge there is, keyed by "n"amespace or "t"enant and the name.
func (m *model) charges() map[[2]string]usage {
	out := map[[2]string]usage{}
	for _, p := range m.pods {
		if p.phase == berth.Finished {
			continue
		}
		r := request(p.spec)
		count := func(kind, name string) {
			u, ok := out[[2]string{kind, name}]
			if !ok {
				u = usage{none(), new(big.Int)}
				out[[2]string{kind, name}] = u
			}
			u.add(r)
			u.pods.Add(u.pods, onePod)
		}
		count("n", p.ns)
		for t := m.owner(p); t != ""; t = m.tenant(t).parent {
			count("t", t)
		}
	}
	return out
}

// 3.1: whether the way from the charges before to those of now raises one of them
// beyond what applies to it.
func (m *model) raisedTooFar(before map[[2]string]usage) bool {
	now := m.charges()
	zero := usage{none(), new(big.Int)}
	for k, u := range now {
		old, ok := before[k]
		if !ok {
			old = zero
		}
		var bound berth.Quota
		if k[0] == "n" {
			bound = m.namespace(k[1]).quota
		} else {
			bound = m.tenant(k[1]).limit
		}
		if exceeds(old.cpu, u.cpu, bound.CPU) || exceeds(old.mem, u.mem, bound.Mem) || exceeds(old.pods, u.pods, bound.Pods) {
			return true
		}
	}
	return false
}

// 3.1: a charge that is not raised is no reason to refuse.
func exceeds(old, now *big.Int, bound int64) bool {
	return now.Cmp(old) > 0 && now.Cmp(big.NewInt(bound)) > 0
}

// 3.1: whether a new pod with this spec would break a quota or limit.
func (m *model) overQuota(ns string, spec berth.PodSpec) bool {
	before := m.charges()
	m.pods = append(m.pods, &mPod{ns: ns, phase: berth.Pending, spec: spec})
	over := m.raisedTooFar(before)
	m.pods = m.pods[:len(m.pods)-1]
	return over
}

// 1: shared use of everybody t covers, with the pods in gone counted as gone.
func (m *model) sharedUse(t string, gone []*mPod) amount {
	sum := none()
	for _, p := range m.pods {
		if p.phase == berth.Running && m.covers(t, m.owner(p)) && m.node(p.node).tenant == "" && !slices.Contains(gone, p) {
			sum.add(request(p.spec))
		}
	}
	return sum
}

// share is a quotient that may be infinite.
type share struct {
	infinite bool
	q        *big.Rat
}

// 1: all infinite shares are equal and larger than any other.
func (a share) cmp(b share) int {
	switch {
	case a.infinite && b.infinite:
		return 0
	case a.infinite:
		return 1
	case b.infinite:
		return -1
	}
	return a.q.Cmp(b.q)
}

// 1: shared use divided by the guarantee, the larger of CPU and memory.
func (m *model) share(t string, gone []*mPod) share {
	used, g := m.sharedUse(t, gone), of(m.tenant(t).guarantee)
	quotient := func(used, g *big.Int) share {
		if g.Sign() == 0 {
			return share{used.Sign() != 0, new(big.Rat)}
		}
		return share{false, new(big.Rat).SetFrac(used, g)}
	}
	c, r := quotient(used.cpu, g.cpu), quotient(used.mem, g.mem)
	if c.cmp(r) >= 0 {
		return c
	}
	return r
}

// 4: capacity less the requests of what is Running there.
func (m *model) free(n *mNode, gone []*mPod) amount {
	f := of(n.capacity)
	for _, p := range m.pods {
		if p.phase == berth.Running && p.node == n.name && !slices.Contains(gone, p) {
			f.sub(request(p.spec))
		}
	}
	return f
}

// 4.1: a label is a key with a value.
func has(labels map[string]string, l berth.Label) bool {
	v, ok := labels[l.Key]
	return ok && v == l.Value
}

// 4.1, 4.2: the first reason for which the node does not take the pod, or "".
func (m *model) verdict(p *mPod, n *mNode, gone []*mPod) string {
	t := m.owner(p)
	if p.spec.Node != "" && p.spec.Node != n.name {
		return berth.NoPin
	}
	if n.tenant != "" && !m.covers(n.tenant, t) {
		return berth.NoDedicated
	}
	if n.cordoned {
		return berth.NoCordoned
	}
	for _, taint := range n.taints {
		if !slices.Contains(p.spec.Tolerates, taint) && !slices.Contains(p.spec.Tolerates, "*") {
			return berth.NoTaint
		}
	}
	for k, v := range p.spec.Selector {
		if !has(n.labels, berth.Label{Key: k, Value: v}) {
			return berth.NoSelector
		}
	}
	var others []*mPod
	for _, q := range m.pods {
		if q != p && q.phase == berth.Running && q.node == n.name && m.owner(q) == t && !slices.Contains(gone, q) {
			others = append(others, q)
		}
	}
	for _, l := range p.spec.Near {
		if !slices.ContainsFunc(others, func(q *mPod) bool { return has(q.spec.Labels, l) }) {
			return berth.NoNear
		}
	}
	for _, q := range others {
		if slices.ContainsFunc(p.spec.Apart, func(l berth.Label) bool { return has(q.spec.Labels, l) }) ||
			slices.ContainsFunc(q.spec.Apart, func(l berth.Label) bool { return has(p.spec.Labels, l) }) {
			return berth.NoApart
		}
	}
	// A pod that is being placed does not occupy room itself (7, Bind).
	if request(p.spec).over(m.free(n, append(slices.Clone(gone), p))) {
		return berth.NoRoom
	}
	return ""
}

// 4.5: the order among nodes, judged by the room free now.
func (m *model) preference() func(a, b *mNode) int {
	return func(a, b *mNode) int {
		if x, y := a.tenant != "", b.tenant != ""; x != y {
			if x {
				return -1
			}
			return 1
		}
		fa, fb := m.free(a, nil), m.free(b, nil)
		return cmp.Or(fb.cpu.Cmp(fa.cpu), fb.mem.Cmp(fa.mem), cmp.Compare(a.name, b.name))
	}
}

// 5.4: the highest tenant that covers t but not other, or "".
func (m *model) highestApart(t, other string) string {
	for _, x := range m.path(t) {
		if !m.covers(x, other) {
			return x
		}
	}
	return ""
}

// 5.4: whether p is entitled to the place of q, a pod of another tenant.
func (m *model) entitled(p, q *mPod, gone []*mPod) bool {
	a, b := m.highestApart(m.owner(p), m.owner(q)), m.highestApart(m.owner(q), m.owner(p))
	if a == "" {
		return false
	}
	with := m.sharedUse(a, gone)
	with.add(request(p.spec))
	if with.over(of(m.tenant(a).guarantee)) {
		return false
	}
	return b == "" || m.sharedUse(b, gone).over(of(m.tenant(b).guarantee))
}

// 6.4: the workload with Together that owns the pod, or nil.
func (m *model) togetherOf(p *mPod) *mWorkload {
	if p.workload == "" {
		return nil
	}
	if w := m.workload(p.ns, p.workload); w.together {
		return w
	}
	return nil
}

// 5.4, 6.4: P may evict Q on node n, given the pods already chosen to go.
func (m *model) mayEvict(p, q *mPod, n *mNode, gone []*mPod) bool {
	if m.togetherOf(p) != nil && q.ns == p.ns && q.workload == p.workload {
		return false
	}
	if m.owner(p) == m.owner(q) {
		return q.spec.Priority < p.spec.Priority
	}
	return n.tenant == "" && m.entitled(p, q, gone)
}

// 5.2, 5.5: walks the tree from the top, at each level into the tenant whose share
// comes first in the given direction, down to one that has a pod of its own.
func (m *model) topDown(pods, gone []*mPod, direction int, within func(a, b *mPod) int) *mPod {
	level := m.below("")
	for {
		var with []string
		for _, t := range level {
			if slices.ContainsFunc(pods, func(p *mPod) bool { return m.covers(t, m.owner(p)) }) {
				with = append(with, t)
			}
		}
		t := slices.MinFunc(with, func(a, b string) int {
			return cmp.Or(direction*m.share(a, gone).cmp(m.share(b, gone)), cmp.Compare(a, b))
		})
		var own []*mPod
		for _, p := range pods {
			if m.owner(p) == t {
				own = append(own, p)
			}
		}
		if len(own) > 0 {
			return slices.MinFunc(own, within)
		}
		level = m.below(t)
	}
}

// 5.5: the pod to choose next, or nil if there is nothing left.
func (m *model) nextToGo(p *mPod, n *mNode, gone []*mPod) *mPod {
	var foreign, own []*mPod
	for _, q := range m.pods {
		if q.phase != berth.Running || q.node != n.name || slices.Contains(gone, q) || !m.mayEvict(p, q, n, gone) {
			continue
		}
		if m.owner(q) == m.owner(p) {
			own = append(own, q)
		} else {
			foreign = append(foreign, q)
		}
	}
	// lowest priority, among equals the youngest
	within := func(a, b *mPod) int {
		return cmp.Or(cmp.Compare(a.spec.Priority, b.spec.Priority), cmp.Compare(b.age, a.age))
	}
	if len(foreign) > 0 {
		return m.topDown(foreign, gone, -1, within)
	}
	if len(own) > 0 {
		return slices.MinFunc(own, within)
	}
	return nil
}

// 5.5: the pods to go from one node, in the order chosen; nil if the node is out.
func (m *model) toGo(p *mPod, n *mNode) (chosen []*mPod, spared int) {
	for m.verdict(p, n, chosen) != "" {
		q := m.nextToGo(p, n, chosen)
		if q == nil {
			return nil, 0
		}
		chosen = append(chosen, q)
	}
	for i := len(chosen) - 1; i >= 0; i-- {
		rest := slices.Delete(slices.Clone(chosen), i, i+1)
		ok := m.verdict(p, n, rest) == ""
		for j := 0; ok && j < len(rest); j++ {
			ok = m.mayEvict(p, rest[j], n, rest[:j])
		}
		if ok {
			chosen = rest
			spared++
		}
	}
	return chosen, spared
}

// 1: the pod of that age; ages stay valid across copies of the model.
func (m *model) aged(age int) *mPod {
	for _, p := range m.pods {
		if p.age == age {
			return p
		}
	}
	return nil
}

// 5.1, 5.2, 6.4: one pass over the pods that are Pending when it begins.
func (m *model) schedule() {
	var todo []int
	for _, p := range m.pods {
		if p.phase == berth.Pending {
			todo = append(todo, p.age)
		}
	}
	for len(todo) > 0 {
		pods := make([]*mPod, len(todo))
		for i, age := range todo {
			pods[i] = m.aged(age)
		}
		// the highest priority, among equals the oldest
		p := m.topDown(pods, nil, 1, func(a, b *mPod) int {
			return cmp.Or(cmp.Compare(b.spec.Priority, a.spec.Priority), cmp.Compare(a.age, b.age))
		})
		w := m.togetherOf(p)
		if w == nil {
			todo = slices.DeleteFunc(todo, func(age int) bool { return age == p.age })
			m.try(p)
			continue
		}
		group := slices.DeleteFunc(pods, func(q *mPod) bool { return q.ns != w.ns || q.workload != w.name })
		slices.SortFunc(group, func(a, b *mPod) int { return cmp.Compare(a.number, b.number) })
		var ages []int
		for _, q := range group {
			ages = append(ages, q.age)
		}
		todo = slices.DeleteFunc(todo, func(age int) bool { return slices.Contains(ages, age) })
		if !m.ownsAll(w) {
			m.note("Together held back, a pod missing (per pass)", 1)
			m.noteOnce("Together held back, a pod missing (workloads)", w.ns+"\x00"+w.name)
			continue
		}
		m.together(ages)
	}
}

// 6.4: whether the workload owns all the pods named in 6.1.
func (m *model) ownsAll(w *mWorkload) bool {
	for i := range w.replicas {
		p := m.pod(w.ns, w.name+"-"+strconv.Itoa(i))
		if p == nil || p.workload != w.name {
			return false
		}
	}
	return true
}

// 6.4: all or nothing, by trying on a copy.
func (m *model) together(ages []int) {
	attempt := m.clone()
	var tally *stats
	if m.stats != nil {
		tally = &stats{count: map[string]int{}, seen: maps.Clone(m.stats.seen), refused: m.stats.refused}
		attempt.stats = tally
	}
	events := func(x *model, kind string) (n int) {
		for _, s := range x.namespaces {
			for _, e := range s.events {
				if e.Kind == kind {
					n++
				}
			}
		}
		return
	}
	placed, evicted, failed := 0, 0, false
	for _, age := range ages {
		if !attempt.try(attempt.aged(age)) {
			failed = true
			break
		}
		placed++
	}
	evicted = events(attempt, berth.Evicted) - events(m, berth.Evicted)
	if failed {
		if evicted > 0 {
			m.note("Together undone after an eviction", 1)
		}
		if placed > 0 {
			m.note("Together undone after a placement", 1)
		}
		return
	}
	if evicted > 0 {
		m.note("Together succeeds with evictions", 1)
	}
	if len(ages) > 1 {
		m.note("Together places 2+ pods", 1)
	}
	attempt.stats = m.stats
	if tally != nil {
		for k, n := range tally.count {
			m.stats.count[k] += n
		}
		m.stats.seen = tally.seen
	}
	*m = *attempt
}

// 5.4, 5.6: place one pod, evicting if that is the only way.
func (m *model) try(p *mPod) bool {
	prefer := m.preference()
	var takes []*mNode
	for _, n := range m.nodes {
		if m.verdict(p, n, nil) == "" {
			takes = append(takes, n)
		}
	}
	if len(takes) > 0 {
		m.place(p, slices.MinFunc(takes, prefer))
		return true
	}
	if m.stats != nil {
		m.noteRefusals(p)
	}
	var best *mNode
	var victims []*mPod
	spared := 0
	for _, n := range m.nodes {
		v, s := m.toGo(p, n)
		if v == nil {
			continue
		}
		if best == nil || cmp.Or(cmp.Compare(len(v), len(victims)), prefer(n, best)) < 0 {
			best, victims, spared = n, v, s
		}
	}
	if best == nil {
		return false
	}
	if m.stats != nil {
		m.notePreemption(p, victims, spared)
	}
	for _, q := range victims {
		m.evict(q, berth.Ref{Namespace: p.ns, Name: p.name})
	}
	m.place(p, best)
	return true
}

// 5.4: counts pods whose own tenants would allow a reclaim that the tree forbids.
func (m *model) noteRefusals(p *mPod) {
	pt := m.owner(p)
	with := m.sharedUse(pt, nil)
	with.add(request(p.spec))
	leafP := !with.over(of(m.tenant(pt).guarantee))
	for _, q := range m.pods {
		if q.phase != berth.Running || m.node(q.node).tenant != "" {
			continue
		}
		if v := m.verdict(p, m.node(q.node), nil); v != berth.NoRoom && v != berth.NoApart {
			continue
		}
		qt := m.owner(q)
		if qt == pt || m.entitled(p, q, nil) {
			continue
		}
		if leafP && m.sharedUse(qt, nil).over(of(m.tenant(qt).guarantee)) {
			m.noteOnce("reclaim refused though the leaf tenants would allow it", strconv.Itoa(p.age))
			if m.covers(pt, qt) {
				m.noteOnce("  of these, A missing (P's tenant above Q's)", strconv.Itoa(p.age))
			}
		}
	}
}

// 5.5: counts what kind of preemption this was.
func (m *model) notePreemption(p *mPod, victims []*mPod, spared int) {
	foreign := 0
	for _, q := range victims {
		pt, qt := m.owner(p), m.owner(q)
		if pt == qt {
			continue
		}
		foreign++
		a, b := m.highestApart(pt, qt), m.highestApart(qt, pt)
		switch {
		case b == "":
			m.note("eviction across tenants, B missing (Q's tenant above P's)", 1)
		case a != pt && b != qt:
			m.note("eviction across tenants, A and B above the pods' tenants", 1)
		case a != pt:
			m.note("eviction across tenants, only A above P's tenant", 1)
		case b != qt:
			m.note("eviction across tenants, only B above Q's tenant", 1)
		}
	}
	m.note("eviction within a tenant (pods)", len(victims)-foreign)
	m.note("eviction across tenants (pods)", foreign)
	if foreign >= 2 {
		m.note("reclaim across tenants with 2+ victims", 1)
	}
	if foreign > 0 && foreign < len(victims) {
		m.note("preemption with own and foreign victims", 1)
	}
	m.note("spared victim", spared)
}

// 7, ListEvents: events are numbered from 1 without gaps.
func (m *model) log(ns string, e berth.Event) {
	s := m.namespace(ns)
	e.Seq = int64(len(s.events)) + 1
	s.events = append(s.events, e)
}

// 7: a placement, by the scheduler or by Bind.
func (m *model) place(p *mPod, n *mNode) {
	p.phase, p.node = berth.Running, n.name
	m.log(p.ns, berth.Event{Pod: p.name, Kind: berth.Placed, Node: n.name})
}

// 1: evicted pods leave their node, are Pending again and keep their age.
func (m *model) evict(p *mPod, by berth.Ref) {
	m.log(p.ns, berth.Event{Pod: p.name, Kind: berth.Evicted, Node: p.node, By: by})
	p.phase, p.node = berth.Pending, ""
}

// 7, Delete: removes a pod in any phase.
func (m *model) delete(p *mPod) {
	m.log(p.ns, berth.Event{Pod: p.name, Kind: berth.Deleted})
	m.pods = slices.DeleteFunc(m.pods, func(q *mPod) bool { return q == p })
}

// 4.3: evicts, oldest first, what is on another tenant's node.
func (m *model) evictStrays(cause string) {
	for _, p := range m.pods {
		if p.phase == berth.Running {
			if t := m.node(p.node).tenant; t != "" && !m.covers(t, m.owner(p)) {
				m.note("eviction by "+cause, 1)
				m.evict(p, berth.Ref{})
			}
		}
	}
}

// 7: the n-th pod created in a namespace has UID n.
func (m *model) create(ns, name, workload string, number int, spec berth.PodSpec) {
	uid := int64(1)
	for _, e := range m.namespace(ns).events {
		if e.Kind == berth.Created {
			uid++
		}
	}
	m.ages++
	m.pods = append(m.pods, &mPod{ns: ns, name: name, uid: uid, age: m.ages, workload: workload, number: number, phase: berth.Pending, spec: cloneSpec(spec)})
	m.log(ns, berth.Event{Pod: name, Kind: berth.Created})
}

// 6.1, 6.2: creates the missing pods of all workloads, where a Submit would pass.
func (m *model) reconcile() {
	order := slices.Clone(m.workloads)
	slices.SortFunc(order, func(a, b *mWorkload) int { return cmp.Or(cmp.Compare(a.ns, b.ns), cmp.Compare(a.name, b.name)) })
	for _, w := range order {
		for i := 0; i < w.replicas; i++ {
			name := w.name + "-" + strconv.Itoa(i)
			if m.pod(w.ns, name) != nil {
				continue
			}
			blocked := m.overQuota(w.ns, w.spec)
			if m.stats != nil {
				m.noteWorkloadPod(w, i, blocked)
			}
			if !blocked {
				m.create(w.ns, name, w.name, i, w.spec)
			}
		}
	}
}

// 6.1: counts refused pods and those that made it later.
func (m *model) noteWorkloadPod(w *mWorkload, i int, blocked bool) {
	key := [2]string{w.ns, w.name}
	switch {
	case blocked && !m.stats.refused[key][i]:
		m.note("workload pod refused", 1)
		if m.stats.refused[key] == nil {
			m.stats.refused[key] = map[int]bool{}
		}
		m.stats.refused[key][i] = true
	case !blocked && m.stats.refused[key][i]:
		m.note("workload pod refused, then created later", 1)
		delete(m.stats.refused[key], i)
	}
}

// 6.3: deletes owned pods numbered from upward, the lowest number first.
func (m *model) deleteOwned(ns, workload string, from int) {
	var doomed []*mPod
	for _, p := range m.pods {
		if p.ns == ns && p.workload == workload && p.number >= from {
			doomed = append(doomed, p)
		}
	}
	slices.SortFunc(doomed, func(a, b *mPod) int { return cmp.Compare(a.number, b.number) })
	for _, p := range doomed {
		m.delete(p)
	}
}

// 2.2.1: whether the request is malformed in itself.
func invalid(req berth.Request) bool {
	empty := func(names ...string) bool { return slices.Contains(names, "") }
	negative := func(rs ...berth.Res) bool {
		return slices.ContainsFunc(rs, func(r berth.Res) bool { return r.CPU < 0 || r.Mem < 0 })
	}
	badQuota := func(q berth.Quota) bool { return negative(q.Res) || q.Pods < 0 }
	noKey := func(ls []berth.Label) bool {
		return slices.ContainsFunc(ls, func(l berth.Label) bool { return l.Key == "" })
	}
	badContainers := func(c []berth.Res) bool { return len(c) == 0 || negative(c...) }
	badSpec := func(s berth.PodSpec) bool {
		return badContainers(s.Containers) || negative(s.Init...) || noKey(s.Near) || noKey(s.Apart)
	}
	switch r := req.(type) {
	case berth.AddTenant:
		return empty(r.Name) || negative(r.Guarantee) || badQuota(r.Limit)
	case berth.SetTenant:
		return empty(r.Name) || negative(r.Guarantee) || badQuota(r.Limit)
	case berth.MoveTenant:
		return empty(r.Name)
	case berth.AddNode:
		return empty(r.Name) || negative(r.Capacity)
	case berth.SetNode:
		return empty(r.Name)
	case berth.RemoveNode:
		return empty(r.Name)
	case berth.AddNamespace:
		return empty(r.Name, r.Tenant) || badQuota(r.Quota)
	case berth.SetQuota:
		return empty(r.Namespace) || badQuota(r.Quota)
	case berth.MoveNamespace:
		return empty(r.Namespace, r.Tenant)
	case berth.RemoveNamespace:
		return empty(r.Namespace)
	case berth.Finish:
		return empty(r.Namespace, r.Name)
	case berth.Submit:
		return empty(r.Namespace, r.Name) || badSpec(r.Spec)
	case berth.Resize:
		return empty(r.Namespace, r.Name) || badContainers(r.Containers)
	case berth.Bind:
		return empty(r.Namespace, r.Name, r.Node)
	case berth.Delete:
		return empty(r.Namespace, r.Name)
	case berth.SetWorkload:
		return empty(r.Namespace, r.Name) || r.Replicas < 0 || r.Replicas > 50 || badSpec(r.Spec)
	case berth.RemoveWorkload:
		return empty(r.Namespace, r.Name)
	case berth.GetPod:
		return empty(r.Namespace, r.Name)
	case berth.ListEvents:
		return empty(r.Namespace)
	case berth.GetUsage:
		return empty(r.Namespace)
	case berth.Explain:
		return empty(r.Namespace, r.Name)
	}
	return false
}

// 2.2: ErrInvalid comes first, then ErrDenied.
func (m *model) allowed(who berth.Caller, req berth.Request) error {
	if invalid(req) {
		return berth.ErrInvalid
	}
	if who.Tenant == "" {
		return nil
	}
	switch req.(type) {
	case berth.AddTenant, berth.SetTenant, berth.MoveTenant, berth.AddNode, berth.SetNode, berth.RemoveNode,
		berth.AddNamespace, berth.SetQuota, berth.MoveNamespace, berth.RemoveNamespace, berth.Finish:
		return berth.ErrDenied
	}
	if m.tenant(who.Tenant) == nil {
		return berth.ErrDenied
	}
	return nil
}

// 7: the calls that change the cluster; each checks in the order of 2.2.
func (m *model) change(who berth.Caller, req berth.Request) error {
	switch r := req.(type) {
	case berth.AddTenant:
		if r.Parent != "" && m.tenant(r.Parent) == nil {
			return berth.ErrNotFound
		}
		if m.tenant(r.Name) != nil {
			return berth.ErrExists
		}
		m.tenants = append(m.tenants, &mTenant{r.Name, r.Parent, r.Guarantee, r.Limit})
	case berth.SetTenant:
		t := m.tenant(r.Name)
		if t == nil {
			return berth.ErrNotFound
		}
		t.guarantee, t.limit = r.Guarantee, r.Limit
	case berth.MoveTenant:
		t := m.tenant(r.Name)
		if t == nil || r.Parent != "" && m.tenant(r.Parent) == nil {
			return berth.ErrNotFound
		}
		if r.Parent != "" && m.covers(r.Name, r.Parent) {
			return berth.ErrConflict
		}
		if t.parent == r.Parent {
			return nil
		}
		before, tight := m.charges(), m.tightAbove(t.parent, r.Parent, m.tenantCharge(r.Name))
		t.parent = r.Parent
		if m.raisedTooFar(before) {
			return berth.ErrQuota
		}
		if tight {
			m.note("MoveTenant within one root under an ancestor over its limit", 1)
		}
		m.evictStrays("MoveTenant")
	case berth.AddNode:
		if r.Tenant != "" && m.tenant(r.Tenant) == nil {
			return berth.ErrNotFound
		}
		if m.node(r.Name) != nil {
			return berth.ErrExists
		}
		m.nodes = append(m.nodes, &mNode{name: r.Name, tenant: r.Tenant, capacity: r.Capacity, labels: maps.Clone(r.Labels), taints: slices.Clone(r.Taints)})
	case berth.SetNode:
		n := m.node(r.Name)
		if n == nil || r.Tenant != "" && m.tenant(r.Tenant) == nil {
			return berth.ErrNotFound
		}
		n.tenant, n.labels, n.taints, n.cordoned = r.Tenant, maps.Clone(r.Labels), slices.Clone(r.Taints), r.Cordoned
		m.evictStrays("SetNode")
	case berth.RemoveNode:
		n := m.node(r.Name)
		if n == nil {
			return berth.ErrNotFound
		}
		for _, p := range m.pods {
			if p.phase == berth.Running && p.node == n.name {
				m.note("eviction by RemoveNode", 1)
				m.evict(p, berth.Ref{})
			}
		}
		m.nodes = slices.DeleteFunc(m.nodes, func(x *mNode) bool { return x == n })
	case berth.AddNamespace:
		if m.tenant(r.Tenant) == nil {
			return berth.ErrNotFound
		}
		if m.namespace(r.Name) != nil {
			return berth.ErrExists
		}
		m.namespaces = append(m.namespaces, &mNamespace{name: r.Name, tenant: r.Tenant, quota: r.Quota})
	case berth.SetQuota:
		s := m.namespace(r.Namespace)
		if s == nil {
			return berth.ErrNotFound
		}
		s.quota = r.Quota
	case berth.MoveNamespace:
		s, t := m.namespace(r.Namespace), m.tenant(r.Tenant)
		if s == nil || t == nil {
			return berth.ErrNotFound
		}
		if s.tenant == t.name {
			return nil
		}
		before, tight := m.charges(), m.tightAbove(s.tenant, t.name, m.namespaceCharge(s.name))
		s.tenant = t.name
		if m.raisedTooFar(before) {
			return berth.ErrQuota
		}
		if tight {
			m.note("MoveNamespace within one root under an ancestor over its limit", 1)
		}
		m.evictStrays("MoveNamespace")
	case berth.RemoveNamespace:
		if m.namespace(r.Namespace) == nil {
			return berth.ErrNotFound
		}
		m.namespaces = slices.DeleteFunc(m.namespaces, func(s *mNamespace) bool { return s.name == r.Namespace })
		m.pods = slices.DeleteFunc(m.pods, func(p *mPod) bool { return p.ns == r.Namespace })
		m.workloads = slices.DeleteFunc(m.workloads, func(w *mWorkload) bool { return w.ns == r.Namespace })
		if m.stats != nil {
			maps.DeleteFunc(m.stats.refused, func(k [2]string, _ map[int]bool) bool { return k[0] == r.Namespace })
		}
	case berth.Finish:
		p := m.pod(r.Namespace, r.Name)
		if p == nil {
			return berth.ErrNotFound
		}
		if p.phase != berth.Running {
			return berth.ErrConflict
		}
		p.phase, p.node = berth.Finished, ""
		m.log(p.ns, berth.Event{Pod: p.name, Kind: berth.Ended})
	case berth.Submit:
		if !m.seesNamespace(who, r.Namespace) {
			return berth.ErrNotFound
		}
		if m.pod(r.Namespace, r.Name) != nil {
			return berth.ErrExists
		}
		if m.overQuota(r.Namespace, r.Spec) {
			return berth.ErrQuota
		}
		m.create(r.Namespace, r.Name, "", 0, r.Spec)
	case berth.Resize:
		return m.resize(who, r)
	case berth.Bind:
		p := m.pod(r.Namespace, r.Name)
		if !m.seesNamespace(who, r.Namespace) || p == nil || !m.seesNode(who, r.Node) {
			return berth.ErrNotFound
		}
		if p.phase == berth.Finished {
			return berth.ErrConflict
		}
		// verdict never counts p itself, so it is judged as not Running anywhere.
		n := m.node(r.Node)
		if m.verdict(p, n, nil) != "" {
			return berth.ErrUnfit
		}
		if p.phase == berth.Running {
			m.note("Bind of a Running pod", 1)
		}
		m.place(p, n)
	case berth.Delete:
		p := m.pod(r.Namespace, r.Name)
		if !m.seesNamespace(who, r.Namespace) || p == nil {
			return berth.ErrNotFound
		}
		m.delete(p)
	case berth.SetWorkload:
		if !m.seesNamespace(who, r.Namespace) {
			return berth.ErrNotFound
		}
		w := m.workload(r.Namespace, r.Name)
		if w == nil {
			w = &mWorkload{ns: r.Namespace, name: r.Name}
			m.workloads = append(m.workloads, w)
		}
		w.replicas, w.together, w.spec = r.Replicas, r.Together, cloneSpec(r.Spec)
		m.deleteOwned(w.ns, w.name, w.replicas)
	case berth.RemoveWorkload:
		w := m.workload(r.Namespace, r.Name)
		if !m.seesNamespace(who, r.Namespace) || w == nil {
			return berth.ErrNotFound
		}
		m.deleteOwned(w.ns, w.name, 0)
		m.workloads = slices.DeleteFunc(m.workloads, func(x *mWorkload) bool { return x == w })
		if m.stats != nil {
			delete(m.stats.refused, [2]string{w.ns, w.name})
		}
	default:
		return berth.ErrInvalid
	}
	return nil
}

// 7, Resize: ErrConflict, then ErrQuota, then ErrUnfit.
func (m *model) resize(who berth.Caller, r berth.Resize) error {
	p := m.pod(r.Namespace, r.Name)
	if !m.seesNamespace(who, r.Namespace) || p == nil {
		return berth.ErrNotFound
	}
	if p.phase == berth.Finished {
		return berth.ErrConflict
	}
	spec := p.spec
	spec.Containers = slices.Clone(r.Containers)
	change := request(spec)
	change.sub(request(p.spec))
	unfit := p.phase == berth.Running && change.over(m.free(m.node(p.node), nil))
	before := m.charges()
	p.spec = spec // thrown away with the copy if refused
	if m.raisedTooFar(before) {
		return berth.ErrQuota
	}
	if unfit {
		return berth.ErrUnfit
	}
	return nil
}

// 3.1: whether something moves between two places of one tree while a tenant
// above both is already over its limit; used for counting only.
func (m *model) tightAbove(from, to string, moved usage) bool {
	if m.stats == nil || moved.pods.Sign() == 0 {
		return false
	}
	for _, t := range m.tenants {
		if from != "" && to != "" && m.covers(t.name, from) && m.covers(t.name, to) {
			u, l := m.tenantCharge(t.name), t.limit
			if u.cpu.Cmp(big.NewInt(l.CPU)) > 0 || u.mem.Cmp(big.NewInt(l.Mem)) > 0 || u.pods.Cmp(big.NewInt(l.Pods)) > 0 {
				return true
			}
		}
	}
	return false
}

// 7: a pod as shown; its node is empty unless it is Running.
func view(p *mPod) berth.PodView {
	return berth.PodView{Namespace: p.ns, Name: p.name, UID: p.uid, Workload: p.workload, Phase: p.phase, Node: p.node, Spec: cloneSpec(p.spec)}
}

// 7: pods sorted by namespace, then name.
func (m *model) sorted(keep func(*mPod) bool) []*mPod {
	var out []*mPod
	for _, p := range m.pods {
		if keep(p) {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b *mPod) int { return cmp.Or(cmp.Compare(a.ns, b.ns), cmp.Compare(a.name, b.name)) })
	return out
}

// 1, 7: the visible nodes, sorted by name.
func (m *model) visibleNodes(who berth.Caller) []*mNode {
	var out []*mNode
	for _, n := range m.nodes {
		if m.seesNode(who, n.name) {
			out = append(out, n)
		}
	}
	slices.SortFunc(out, func(a, b *mNode) int { return cmp.Compare(a.name, b.name) })
	return out
}

// 7: the queries; 2.3: the invisible does not exist.
func (m *model) query(who berth.Caller, req berth.Request) (any, error) {
	switch r := req.(type) {
	case berth.GetPod:
		p := m.pod(r.Namespace, r.Name)
		if !m.seesNamespace(who, r.Namespace) || p == nil {
			return nil, berth.ErrNotFound
		}
		return view(p), nil
	case berth.ListPods:
		if r.Namespace != "" && !m.seesNamespace(who, r.Namespace) {
			return nil, berth.ErrNotFound
		}
		out := []berth.PodView{}
		for _, p := range m.sorted(func(p *mPod) bool {
			return (r.Namespace == "" || p.ns == r.Namespace) && m.seesNamespace(who, p.ns)
		}) {
			out = append(out, view(p))
		}
		return out, nil
	case berth.ListNodes:
		out := []berth.NodeView{}
		for _, n := range m.visibleNodes(who) {
			v := berth.NodeView{Name: n.name, Tenant: n.tenant, Capacity: n.capacity, Free: m.free(n, nil).res(),
				Labels: maps.Clone(n.labels), Taints: slices.Clone(n.taints), Cordoned: n.cordoned}
			for _, p := range m.sorted(func(p *mPod) bool {
				return p.phase == berth.Running && p.node == n.name && m.seesNamespace(who, p.ns)
			}) {
				v.Pods = append(v.Pods, berth.Ref{Namespace: p.ns, Name: p.name})
			}
			out = append(out, v)
		}
		return out, nil
	case berth.ListEvents:
		if !m.seesNamespace(who, r.Namespace) {
			return nil, berth.ErrNotFound
		}
		return m.events(who, r.Namespace), nil
	case berth.GetUsage:
		if !m.seesNamespace(who, r.Namespace) {
			return nil, berth.ErrNotFound
		}
		t := m.namespace(r.Namespace).tenant
		return berth.UsageView{Namespace: m.namespaceCharge(r.Namespace).quota(), Tenant: m.tenantCharge(t).quota(), Shared: m.sharedUse(t, nil).res()}, nil
	case berth.Explain:
		p := m.pod(r.Namespace, r.Name)
		if !m.seesNamespace(who, r.Namespace) || p == nil {
			return nil, berth.ErrNotFound
		}
		if p.phase != berth.Pending {
			return nil, berth.ErrConflict
		}
		out := []berth.Verdict{}
		for _, n := range m.visibleNodes(who) {
			out = append(out, berth.Verdict{Node: n.name, Reason: m.verdict(p, n, nil)})
		}
		return out, nil
	}
	return nil, berth.ErrInvalid
}

// 2.3: a tenant gets no name that nothing visible to it has now.
func (m *model) events(who berth.Caller, ns string) []berth.Event {
	out := append([]berth.Event{}, m.namespace(ns).events...)
	if who.Tenant == "" {
		return out
	}
	for i := range out {
		e := &out[i]
		if e.Node != "" && !m.seesNode(who, e.Node) {
			e.Node = ""
		}
		if e.By != (berth.Ref{}) && (!m.seesNamespace(who, e.By.Namespace) || m.pod(e.By.Namespace, e.By.Name) == nil) {
			e.By = berth.Ref{}
		}
	}
	return out
}
