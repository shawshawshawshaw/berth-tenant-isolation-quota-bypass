// Random calls against berth and the model, compared call by call.
package hidden_test

import (
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"berth"
)

type call struct {
	who berth.Caller
	req berth.Request
}

type doer interface {
	Do(berth.Caller, berth.Request) (any, error)
}

// newImpl is the implementation under test.
var newImpl = func() doer { return berth.New() }

// The names are few so that calls hit each other all the time.
var (
	tenantNames    = []string{"t", "u", "t/u", "r", "s", "q"}
	namespaceNames = []string{"a", "a/b", "b", "c", "d"}
	podNames       = []string{"x", "b/x", "y", "z", "w-0", "w-1", "v-0"}
	workloadNames  = []string{"w", "v"}
	nodeNames      = []string{"n1", "n2", "n3", "n4", "n5"}
	huge           = []int64{math.MaxInt64, math.MaxInt64 - 1, math.MaxInt64 / 2, math.MaxInt64/2 + 1}
)

const (
	ghost     = "ghost" // a name that is never added
	unlimited = math.MaxInt64
)

// generator draws calls, steered by its own model of what the calls have built.
type generator struct {
	*rand.Rand
	m *model
}

func (g generator) chance(percent int) bool { return g.IntN(100) < percent }

func (g generator) oneOf(s []string) string { return s[g.IntN(len(s))] }

// existing prefers a name that is in use, so that most calls get past ErrNotFound.
func (g generator) existing(used, all []string) string {
	switch {
	case g.chance(2):
		return ghost
	case len(used) > 0 && g.chance(92):
		return g.oneOf(used)
	}
	return g.oneOf(all)
}

func (g generator) tenant() string {
	var used []string
	for _, t := range g.m.tenants {
		used = append(used, t.name)
	}
	return g.existing(used, tenantNames)
}

func (g generator) namespace() string {
	var used []string
	for _, s := range g.m.namespaces {
		used = append(used, s.name)
	}
	return g.existing(used, namespaceNames)
}

// workloadHome favours "a" and "a/b", whose order differs from that of the
// joined names.
func (g generator) workloadHome() string {
	ns := g.oneOf([]string{"a", "a/b"})
	if g.chance(50) && g.m.namespace(ns) != nil {
		return ns
	}
	return g.namespace()
}

func (g generator) node() string {
	var used []string
	for _, n := range g.m.nodes {
		used = append(used, n.name)
	}
	return g.existing(used, nodeNames)
}

// pod mostly picks an existing pod, preferably one in the wanted phase.
func (g generator) pod(want berth.Phase) (ns, name string) {
	if len(g.m.pods) > 0 && g.chance(92) {
		var fit []*mPod
		for _, p := range g.m.pods {
			if p.phase == want {
				fit = append(fit, p)
			}
		}
		if len(fit) == 0 || g.chance(20) {
			fit = g.m.pods
		}
		p := fit[g.IntN(len(fit))]
		return p.ns, p.name
	}
	return g.namespace(), g.oneOf(podNames)
}

// small is a quantity between lo and hi, rarely a huge one.
func (g generator) small(lo, hi int) int64 {
	if g.IntN(150) == 0 {
		return huge[g.IntN(len(huge))]
	}
	return int64(lo + g.IntN(hi-lo+1))
}

// size is mostly 1, so that one larger pod needs several others gone.
func (g generator) size() int64 {
	switch n := g.IntN(100); {
	case n < 25:
		return g.small(3, 6)
	case n < 31:
		return g.small(0, 0)
	}
	return g.small(1, 2)
}

// res usually asks for as much memory as CPU, so that nodes fill up in both.
func (g generator) res() berth.Res {
	r := berth.Res{CPU: g.size()}
	r.Mem = r.CPU
	if g.chance(25) {
		r.Mem = g.size()
	}
	return r
}

func (g generator) containers() []berth.Res {
	c := []berth.Res{g.res()}
	if g.chance(10) {
		c = append(c, g.res())
	}
	return c
}

func (g generator) quota() berth.Quota {
	q := berth.Quota{Res: berth.Res{CPU: unlimited, Mem: unlimited}, Pods: unlimited}
	if g.chance(8) {
		q.CPU = g.small(0, 12)
	}
	if g.chance(8) {
		q.Mem = g.small(0, 12)
	}
	if g.chance(7) {
		q.Pods = g.small(0, 6)
	}
	return q
}

// guarantee is mostly either nothing or plenty: reclaim needs both kinds.
func (g generator) guarantee() berth.Res {
	draw := func() int64 {
		switch n := g.IntN(100); {
		case n < 35:
			return 0
		case n < 50:
			return g.small(1, 4)
		}
		return g.small(6, 16)
	}
	r := berth.Res{CPU: draw()}
	r.Mem = r.CPU
	if g.chance(25) {
		r.Mem = draw()
	}
	return r
}

// tenantQuota bounds a tenant more often than quota does a namespace: the
// limits above a namespace are where the tree shows.
func (g generator) tenantQuota() berth.Quota {
	q := g.quota()
	if g.chance(7) {
		q.CPU, q.Mem = g.small(2, 16), g.small(2, 16)
	}
	if g.chance(7) {
		q.Pods = g.small(1, 8)
	}
	return q
}

func (g generator) labels() map[string]string {
	switch g.IntN(8) {
	case 0:
		return map[string]string{"k": "1"}
	case 1:
		return map[string]string{"k": "2"}
	case 2:
		return map[string]string{"k": "1", "j": ""}
	case 3:
		return map[string]string{}
	}
	return nil
}

func (g generator) label() berth.Label {
	return []berth.Label{{Key: "k", Value: "1"}, {Key: "k", Value: "2"}, {Key: "j", Value: ""}}[g.IntN(3)]
}

func (g generator) taints() []string {
	if g.chance(85) {
		return nil
	}
	s := []string{g.oneOf([]string{"gpu", "old"})}
	if g.chance(20) {
		s = append(s, g.oneOf([]string{"gpu", "old", "*"}))
	}
	return s
}

func (g generator) spec() berth.PodSpec {
	s := berth.PodSpec{Priority: int32(g.IntN(4) - 1), Containers: g.containers(), Labels: g.labels()}
	if g.chance(10) {
		s.Init = []berth.Res{g.res()}
		if g.chance(30) {
			s.Init = append(s.Init, g.res())
		}
	}
	if g.chance(6) {
		s.Node = g.oneOf(nodeNames)
	}
	if g.chance(5) {
		s.Selector = g.labels()
	}
	if g.chance(20) {
		s.Tolerates = []string{g.oneOf([]string{"gpu", "old", "*"})}
	}
	if g.chance(6) {
		s.Near = []berth.Label{g.label()}
		if g.chance(20) {
			s.Near = append(s.Near, g.label())
		}
	}
	if g.chance(9) {
		s.Apart = []berth.Label{g.label()}
	}
	return s
}

// fitted suits the size to the tenant: owners of a large guarantee ask for much
// at once, the others fill the nodes with little pieces, so that reclaim happens.
func (g generator) fitted(ns string) berth.PodSpec {
	s := g.spec()
	space := g.m.namespace(ns)
	if space == nil || g.chance(25) {
		return s
	}
	size := g.small(1, 1)
	if g.m.tenant(space.tenant).guarantee.CPU >= 6 {
		size = g.small(2, 6)
	} else if g.chance(15) {
		size = g.small(2, 3)
	}
	s.Containers = []berth.Res{{CPU: size, Mem: size}}
	// Big ones tend to be urgent, so that own small ones can be made to leave.
	if size >= 2 && g.chance(30) {
		s.Priority = 2
	}
	return s
}

// nodeTenant is mostly empty, so that tenants meet on shared nodes; else it is
// anybody in the tree, preferably somebody with others below.
func (g generator) nodeTenant() string {
	if g.chance(76) {
		return ""
	}
	t := g.tenant()
	if x := g.m.tenant(t); x != nil && x.parent != "" && g.chance(50) {
		return x.parent
	}
	return t
}

func (g generator) addTenant(name, parent string) berth.AddTenant {
	return berth.AddTenant{Name: name, Parent: parent, Guarantee: g.guarantee(), Limit: g.tenantQuota()}
}

func (g generator) addNode(name string) berth.Request {
	return berth.AddNode{Name: name, Tenant: g.nodeTenant(), Capacity: berth.Res{CPU: g.small(3, 8), Mem: g.small(4, 8)}, Labels: g.labels(), Taints: g.taints()}
}

func (g generator) addNamespace(name string) berth.Request {
	return berth.AddNamespace{Name: name, Tenant: g.tenant(), Quota: g.quota()}
}

// relative is mostly a tenant of the same tree as t, so that moves stay within
// one root and pass common ancestors.
func (g generator) relative(t string) string {
	if g.m.tenant(t) != nil && g.chance(60) {
		root := g.m.path(t)[0]
		var kin []string
		for _, x := range g.m.tenants {
			if g.m.covers(root, x.name) && x.name != t {
				kin = append(kin, x.name)
			}
		}
		if len(kin) > 0 {
			return g.oneOf(kin)
		}
	}
	return g.tenant()
}

func (g generator) moveTenant() berth.Request {
	// busy tenants carry pods around; housed ones have pods on a node of
	// somebody above them, which a move may take away.
	var busy, housed []string
	for _, t := range g.m.tenants {
		if t.parent == "" {
			continue
		}
		if g.m.tenantCharge(t.name).pods.Sign() > 0 {
			busy = append(busy, t.name)
		}
		if slices.ContainsFunc(g.m.pods, func(p *mPod) bool {
			if p.phase != berth.Running || !g.m.covers(t.name, g.m.owner(p)) {
				return false
			}
			x := g.m.node(p.node).tenant
			return x != "" && !g.m.covers(t.name, x)
		}) {
			housed = append(housed, t.name)
		}
	}
	name := g.tenant()
	switch {
	case len(housed) > 0 && g.chance(60):
		name = g.oneOf(housed)
	case len(busy) > 0 && g.chance(70):
		name = g.oneOf(busy)
	}
	if g.chance(10) {
		return berth.MoveTenant{Name: name}
	}
	parent := g.tenant()
	if t := g.m.tenant(name); t != nil && g.chance(75) {
		// Somewhere new within the same tree.
		root := g.m.path(name)[0]
		var kin []string
		for _, x := range g.m.tenants {
			if g.m.covers(root, x.name) && !g.m.covers(name, x.name) && x.name != t.parent {
				kin = append(kin, x.name)
			}
		}
		if len(kin) > 0 {
			parent = g.oneOf(kin)
		}
	}
	return berth.MoveTenant{Name: name, Parent: parent}
}

// setTenant often squeezes a tenant that has others below it, which leaves it
// over its limit while they go on moving things among themselves.
func (g generator) setTenant() berth.Request {
	t := berth.SetTenant{Name: g.tenant(), Guarantee: g.guarantee(), Limit: g.tenantQuota()}
	switch {
	case g.chance(24):
		// Mostly the top of a tree, which is above every move within it.
		var parents []string
		for _, x := range g.m.tenants {
			if x.parent != "" {
				parents = append(parents, x.parent)
				if g.chance(65) {
					parents[len(parents)-1] = g.m.path(x.name)[0]
				}
			}
		}
		if len(parents) > 0 {
			t.Name = g.oneOf(parents)
			if old := g.m.tenant(t.Name); g.chance(70) {
				t.Guarantee = old.guarantee
			}
			t.Limit.Pods = g.small(0, 2)
		}
	case g.chance(45):
		// Lift what was squeezed.
		t.Limit = berth.Quota{Res: berth.Res{CPU: unlimited, Mem: unlimited}, Pods: unlimited}
	}
	return t
}

// setWorkload draws many Together workloads that are big for the cluster, so that
// they need evictions and often fail part of the way.
func (g generator) setWorkload() berth.Request {
	ns := g.workloadHome()
	w := berth.SetWorkload{Namespace: ns, Name: g.oneOf(workloadNames), Replicas: g.IntN(5), Spec: g.fitted(ns)}
	if g.IntN(100) == 0 {
		w.Replicas = 50
	}
	if g.chance(55) {
		w.Together = true
		w.Replicas = 2 + g.IntN(3)
		size := g.small(1, 3)
		w.Spec.Containers = []berth.Res{{CPU: size, Mem: size}}
		w.Spec.Priority = int32(g.IntN(3))
		w.Spec.Node, w.Spec.Selector, w.Spec.Near = "", nil, nil
		if g.chance(12) {
			// One per node.
			w.Spec.Labels = map[string]string{"k": "1"}
			w.Spec.Apart = []berth.Label{{Key: "k", Value: "1"}}
		}
	}
	return w
}

// request draws one well-formed request.
func (g generator) request() berth.Request {
	kinds := []struct {
		weight int
		draw   func() berth.Request
	}{
		{24, func() berth.Request {
			ns, name := g.namespace(), g.oneOf(podNames)
			// Mostly a free name, else ErrExists would dominate.
			for i := 0; i < 3 && g.m.pod(ns, name) != nil; i++ {
				name = g.oneOf(podNames)
			}
			return berth.Submit{Namespace: ns, Name: name, Spec: g.fitted(ns)}
		}},
		{7, func() berth.Request {
			ns, name := g.pod(berth.Running)
			return berth.Resize{Namespace: ns, Name: name, Containers: g.containers()}
		}},
		{7, func() berth.Request {
			ns, name := g.pod(berth.Pending)
			if g.chance(40) {
				ns, name = g.pod(berth.Running)
			}
			return berth.Bind{Namespace: ns, Name: name, Node: g.node()}
		}},
		{8, func() berth.Request {
			ns, name := g.pod(berth.Finished)
			if g.chance(50) {
				ns, name = g.pod(berth.Running)
			}
			return berth.Delete{Namespace: ns, Name: name}
		}},
		{4, func() berth.Request {
			ns, name := g.pod(berth.Running)
			return berth.Finish{Namespace: ns, Name: name}
		}},
		{13, g.setWorkload},
		{2, func() berth.Request {
			if len(g.m.workloads) > 0 && g.chance(85) {
				w := g.m.workloads[g.IntN(len(g.m.workloads))]
				return berth.RemoveWorkload{Namespace: w.ns, Name: w.name}
			}
			return berth.RemoveWorkload{Namespace: g.namespace(), Name: g.oneOf(workloadNames)}
		}},
		{8, func() berth.Request {
			return berth.SetNode{Name: g.node(), Tenant: g.nodeTenant(), Labels: g.labels(), Taints: g.taints(), Cordoned: g.chance(8)}
		}},
		{7, func() berth.Request {
			ns, from := g.namespace(), ""
			// Often one with a pod on a dedicated node, which may have to leave.
			var housed []string
			for _, p := range g.m.pods {
				if p.phase == berth.Running && g.m.node(p.node).tenant != "" {
					housed = append(housed, p.ns)
				}
			}
			if len(housed) > 0 && g.chance(40) {
				ns = g.oneOf(housed)
			}
			if x := g.m.namespace(ns); x != nil {
				from = x.tenant
			}
			return berth.MoveNamespace{Namespace: ns, Tenant: g.relative(from)}
		}},
		{10, g.moveTenant},
		{1, func() berth.Request { return berth.RemoveNamespace{Namespace: g.namespace()} }},
		{3, func() berth.Request { return g.addNamespace(g.oneOf(namespaceNames)) }},
		{3, func() berth.Request { return g.addNode(g.oneOf(nodeNames)) }},
		{2, func() berth.Request { return berth.RemoveNode{Name: g.node()} }},
		{10, g.setTenant},
		{3, func() berth.Request { return berth.SetQuota{Namespace: g.namespace(), Quota: g.quota()} }},
		{2, func() berth.Request {
			parent := ""
			if g.chance(80) {
				parent = g.tenant()
			}
			return g.addTenant(g.oneOf(tenantNames), parent)
		}},
		{2, func() berth.Request {
			ns, name := g.pod(berth.Running)
			return berth.GetPod{Namespace: ns, Name: name}
		}},
		{1, func() berth.Request {
			if g.chance(40) {
				return berth.ListPods{}
			}
			return berth.ListPods{Namespace: g.namespace()}
		}},
		{1, func() berth.Request { return berth.ListNodes{} }},
		{1, func() berth.Request { return berth.ListEvents{Namespace: g.namespace()} }},
		{1, func() berth.Request { return berth.GetUsage{Namespace: g.namespace()} }},
		{3, func() berth.Request {
			ns, name := g.pod(berth.Pending)
			return berth.Explain{Namespace: ns, Name: name}
		}},
	}
	total := 0
	for _, k := range kinds {
		total += k.weight
	}
	n := g.IntN(total)
	i := 0
	for ; n >= kinds[i].weight; i++ {
		n -= kinds[i].weight
	}
	return kinds[i].draw()
}

// spoil makes a request malformed in one way.
func (g generator) spoil(req berth.Request) berth.Request {
	v := reflect.New(reflect.TypeOf(req)).Elem()
	v.Set(reflect.ValueOf(deepCopy(req)))
	var faults []func()
	var walk func(v reflect.Value, name string)
	walk = func(v reflect.Value, name string) {
		switch v.Kind() {
		case reflect.Struct:
			for i := range v.NumField() {
				walk(v.Field(i), v.Type().Field(i).Name)
			}
		case reflect.String:
			if strings.HasPrefix(name, "Name") || name == "Tenant" || name == "Node" || name == "Key" {
				faults = append(faults, func() { v.SetString("") })
			}
		case reflect.Int64, reflect.Int:
			bad := int64(-1)
			if name == "Replicas" && g.chance(50) {
				bad = 51
			}
			faults = append(faults, func() { v.SetInt(bad) })
		case reflect.Slice:
			if name == "Containers" {
				faults = append(faults, func() { v.SetZero() })
			}
			if name == "Near" || name == "Apart" {
				faults = append(faults, func() { v.Set(reflect.ValueOf([]berth.Label{{Value: "1"}})) })
			}
			for i := range v.Len() {
				walk(v.Index(i), name)
			}
		}
	}
	walk(v, "")
	if len(faults) == 0 {
		return req
	}
	faults[g.IntN(len(faults))]()
	return v.Interface().(berth.Request)
}

// caller mostly picks who the request is meant for, but also those above, below
// and beside them.
func (g generator) caller(req berth.Request) berth.Caller {
	owner := ""
	if f := reflect.ValueOf(req).FieldByName("Namespace"); f.IsValid() {
		if s := g.m.namespace(f.String()); s != nil {
			owner = s.tenant
		}
	}
	switch req.(type) {
	case berth.AddTenant, berth.SetTenant, berth.MoveTenant, berth.AddNode, berth.SetNode, berth.RemoveNode,
		berth.AddNamespace, berth.SetQuota, berth.MoveNamespace, berth.RemoveNamespace, berth.Finish:
		if g.chance(96) {
			return berth.Caller{}
		}
		return berth.Caller{Tenant: g.tenant()}
	}
	switch n := g.IntN(100); {
	case n < 55:
		return berth.Caller{Tenant: owner}
	case n < 70:
		if owner != "" {
			above := g.m.path(owner)
			return berth.Caller{Tenant: g.oneOf(above)}
		}
		return berth.Caller{Tenant: g.tenant()}
	case n < 85:
		return berth.Caller{}
	case n < 98:
		return berth.Caller{Tenant: g.tenant()}
	}
	return berth.Caller{Tenant: ghost}
}

// randomCalls builds a small cluster first, then stirs it.
func randomCalls(seed int64, steps int) []call {
	g := generator{rand.New(rand.NewPCG(uint64(seed), 0x9e3779b97f4a7c15)), newModel()}
	var calls []call
	add := func(who berth.Caller, req berth.Request) {
		if len(calls) < steps {
			calls = append(calls, call{who, req})
			g.m.Do(who, deepCopy(req).(berth.Request))
		}
	}
	// Two trees side by side, one with plenty of guarantee and one with next to
	// none: the two sides of every reclaim. Some runs get any forest at all.
	names := g.Perm(len(tenantNames))[:4+g.IntN(3)]
	shaped := g.chance(70)
	var rich, poor []string
	for i, k := range names {
		parent := ""
		switch {
		case shaped && i >= 2 && i < 4:
			parent = tenantNames[names[i-2]]
		case shaped && i >= 4 || !shaped && i > 0 && g.chance(85):
			// Often the last one added, which makes deep trees.
			parent = tenantNames[names[i-1]]
			if g.chance(50) {
				parent = tenantNames[names[g.IntN(i)]]
			}
			if len(g.m.path(parent)) >= 4 {
				parent = tenantNames[names[g.IntN(2)]]
			}
		}
		t := g.addTenant(tenantNames[k], parent)
		isRich := parent != "" && slices.Contains(rich, parent) || parent == "" && len(rich) == 0
		if isRich {
			rich = append(rich, t.Name)
		} else {
			poor = append(poor, t.Name)
		}
		if shaped && g.chance(75) {
			size := int64(0)
			if isRich {
				// Sometimes so little that its own pods stand in its way.
				size = g.small(7, 20)
				if g.chance(30) {
					size = g.small(3, 6)
				}
			} else if g.chance(20) {
				size = g.small(1, 4)
			}
			t.Guarantee = berth.Res{CPU: size, Mem: size}
		}
		add(berth.Caller{}, t)
	}
	for _, name := range nodeNames[:1+g.IntN(3)] {
		add(berth.Caller{}, g.addNode(name))
	}
	spaces := g.Perm(len(namespaceNames))
	if g.chance(40) {
		// "a" and "a/b" first.
		slices.SortStableFunc(spaces, func(x, y int) int { return min(x, 2) - min(y, 2) })
	}
	spaces = spaces[:3+g.IntN(3)]
	var fill []string
	for i, n := range spaces {
		s := berth.AddNamespace{Name: namespaceNames[n], Tenant: g.tenant(), Quota: g.quota()}
		switch {
		case i == 0 && len(rich) > 0:
			s.Tenant = g.oneOf(rich)
		case i == 1 && len(poor) > 0:
			s.Tenant = g.oneOf(poor)
		}
		// Neighbours "a" and "a/b" often share a tenant, and so its limit.
		if other := g.m.namespace("a"); s.Name == "a/b" && other != nil && g.chance(70) {
			s.Tenant = other.tenant
		}
		if i > 0 {
			fill = append(fill, s.Name)
		}
		add(berth.Caller{}, s)
	}
	// Fill up with the little ones first, so that later pods find no room.
	for range 3 + g.IntN(8) {
		ns := g.oneOf(fill)
		req := berth.Submit{Namespace: ns, Name: g.oneOf(podNames), Spec: g.fitted(ns)}
		add(g.caller(req), req)
	}
	for len(calls) < steps {
		req := g.request()
		if g.chance(4) {
			req = g.spoil(req)
		}
		add(g.caller(req), req)
	}
	return calls
}

// deepCopy copies a value of the API with everything it refers to.
func deepCopy(x any) any {
	if x == nil {
		return nil
	}
	var copyOf func(v reflect.Value) reflect.Value
	copyOf = func(v reflect.Value) reflect.Value {
		out := reflect.New(v.Type()).Elem()
		switch {
		case v.Kind() == reflect.Struct:
			for i := range v.NumField() {
				out.Field(i).Set(copyOf(v.Field(i)))
			}
		case v.Kind() == reflect.Slice && !v.IsNil():
			out.Set(reflect.MakeSlice(v.Type(), v.Len(), v.Len()))
			for i := range v.Len() {
				out.Index(i).Set(copyOf(v.Index(i)))
			}
		case v.Kind() == reflect.Map && !v.IsNil():
			out.Set(reflect.MakeMap(v.Type()))
			for it := v.MapRange(); it.Next(); {
				out.SetMapIndex(it.Key(), copyOf(it.Value()))
			}
		default:
			out.Set(v)
		}
		return out
	}
	return copyOf(reflect.ValueOf(x)).Interface()
}

// scribble overwrites every map and slice reachable from x (contract 2.4).
func scribble(x any) {
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Struct:
			for i := range v.NumField() {
				walk(v.Field(i))
			}
		case reflect.Slice:
			for i := range v.Len() {
				walk(v.Index(i))
				switch e := v.Index(i); e.Kind() {
				case reflect.String:
					e.SetString("scribbled")
				case reflect.Struct:
					if r, ok := e.Addr().Interface().(*berth.Res); ok {
						*r = berth.Res{CPU: 7777, Mem: 7777}
					} else {
						e.SetZero()
					}
				}
			}
		case reflect.Map:
			if v.IsNil() {
				return
			}
			for _, k := range v.MapKeys() {
				v.SetMapIndex(k, reflect.ValueOf("scribbled"))
			}
			v.SetMapIndex(reflect.ValueOf("scribbled"), reflect.ValueOf("scribbled"))
		}
	}
	if x != nil {
		walk(reflect.ValueOf(x))
	}
}

// same is equality in which nil and empty maps and slices do not differ.
func same(a, b reflect.Value) bool {
	if a.Type() != b.Type() {
		return false
	}
	switch a.Kind() {
	case reflect.Struct:
		for i := range a.NumField() {
			if !same(a.Field(i), b.Field(i)) {
				return false
			}
		}
		return true
	case reflect.Slice:
		if a.Len() != b.Len() {
			return false
		}
		for i := range a.Len() {
			if !same(a.Index(i), b.Index(i)) {
				return false
			}
		}
		return true
	case reflect.Map:
		if a.Len() != b.Len() {
			return false
		}
		for it := a.MapRange(); it.Next(); {
			v := b.MapIndex(it.Key())
			if !v.IsValid() || !same(it.Value(), v) {
				return false
			}
		}
		return true
	}
	return a.Equal(b)
}

// sameReply: queries reply with a value, everything else with nil itself.
func sameReply(want, got any) bool {
	if want == nil || got == nil {
		return want == got
	}
	return same(reflect.ValueOf(want), reflect.ValueOf(got))
}

// try calls the implementation and turns a panic into a result.
func try(impl doer, who berth.Caller, req berth.Request) (reply any, err error, panicked string) {
	defer func() {
		if p := recover(); p != nil {
			stack := make([]byte, 4096)
			panicked = fmt.Sprintf("panic: %v\n%s", p, stack[:runtime.Stack(stack, false)])
		}
	}()
	reply, err = impl.Do(who, req)
	return
}

// both makes one call on each side and describes how the answers differ.
func both(m *model, impl doer, c call) string {
	ours, theirs := c.req, c.req
	switch c.req.(type) {
	case berth.Submit, berth.Resize, berth.SetWorkload, berth.AddNode, berth.SetNode:
		ours, theirs = deepCopy(c.req).(berth.Request), deepCopy(c.req).(berth.Request)
	}
	want, wantErr := m.Do(c.who, ours)
	got, gotErr, panicked := try(impl, c.who, theirs)
	if panicked != "" {
		return panicked
	}
	if wantErr != gotErr || !sameReply(want, got) {
		return fmt.Sprintf("model: %s, %v\nberth: %s, %v", literal(want), wantErr, literal(got), gotErr)
	}
	// Only now: nothing either side holds may depend on these.
	scribble(ours)
	scribble(theirs)
	scribble(want)
	scribble(got)
	return ""
}

// stateQueries asks, as everybody, for everything there is.
func stateQueries(m *model) []call {
	viewers := []berth.Caller{{}}
	for _, t := range m.tenants {
		viewers = append(viewers, berth.Caller{Tenant: t.name})
	}
	var out []call
	for _, who := range viewers {
		out = append(out, call{who, berth.ListPods{}}, call{who, berth.ListNodes{}})
		for _, s := range m.namespaces {
			out = append(out, call{who, berth.ListEvents{Namespace: s.name}}, call{who, berth.GetUsage{Namespace: s.name}})
		}
		for _, p := range m.pods {
			if p.phase == berth.Pending {
				out = append(out, call{who, berth.Explain{Namespace: p.ns, Name: p.name}})
			}
		}
	}
	return out
}

// compare runs both sides; step is -1 if they never differ.
func compare(calls []call) (step int, diff string) {
	m, impl := newModel(), newImpl()
	for i, c := range calls {
		if d := both(m, impl, c); d != "" {
			return i, d
		}
		if isQuery(c.req) {
			continue
		}
		for _, q := range stateQueries(m) {
			if d := both(m, impl, q); d != "" {
				return i, "state after the last call, seen by " + literal(q.who) + " through " + literal(q.req) + "\n" + d
			}
		}
	}
	return -1, ""
}

// shrink removes calls, in ever smaller blocks, while the two sides still differ.
func shrink(calls []call) []call {
	step, _ := compare(calls)
	if step < 0 {
		return calls
	}
	calls = slices.Clone(calls[:step+1])
	for block := max(len(calls)/2, 1); ; {
		removed := false
		for i := 0; i < len(calls); {
			rest := slices.Delete(slices.Clone(calls), i, min(i+block, len(calls)))
			if s, _ := compare(rest); s >= 0 {
				calls, removed = rest[:s+1], true
			} else {
				i += block
			}
		}
		if block > 1 {
			block /= 2
		} else if !removed {
			return calls
		}
	}
}

// literal writes a value as Go source, leaving zero fields out.
func literal(x any) string {
	if x == nil {
		return "nil"
	}
	var lit func(v reflect.Value) string
	lit = func(v reflect.Value) string {
		var parts []string
		switch v.Kind() {
		case reflect.Struct:
			for i := range v.NumField() {
				if f := v.Field(i); !f.IsZero() {
					parts = append(parts, v.Type().Field(i).Name+": "+lit(f))
				}
			}
		case reflect.Slice:
			for i := range v.Len() {
				parts = append(parts, lit(v.Index(i)))
			}
		case reflect.Map:
			for it := v.MapRange(); it.Next(); {
				parts = append(parts, lit(it.Key())+": "+lit(it.Value()))
			}
			slices.Sort(parts)
		case reflect.String:
			return strconv.Quote(v.String())
		default:
			return fmt.Sprint(v.Interface())
		}
		return v.Type().String() + "{" + strings.Join(parts, ", ") + "}"
	}
	return lit(reflect.ValueOf(x))
}

// printCalls shows a sequence as lines that can be pasted into a test.
func printCalls(calls []call) string {
	var b strings.Builder
	for _, c := range calls {
		fmt.Fprintf(&b, "c.Do(%s, %s)\n", literal(c.who), literal(c.req))
	}
	return b.String()
}

func envInt(t *testing.T, name string, def int64) int64 {
	s := os.Getenv(name)
	if s == "" {
		return def
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return n
}

func Test15_RandomCallsMatchTheModel(t *testing.T) {
	seed, runs := envInt(t, "HIDDEN_SEED", 1), envInt(t, "FUZZ_RUNS", 1500)
	calls := func(run int64) []call { return randomCalls(seed*1_000_003+run, 60) }
	// Much short-lived garbage and hardly any live memory: collect less often.
	defer debug.SetGCPercent(debug.SetGCPercent(800))

	// The runs are independent; the lowest differing one is reported, however
	// many processors share the work.
	var mu sync.Mutex
	next, bad := int64(0), runs
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for {
				mu.Lock()
				run := next
				next++
				stop := run >= bad
				mu.Unlock()
				if stop {
					return
				}
				if step, _ := compare(calls(run)); step >= 0 {
					mu.Lock()
					bad = min(bad, run)
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	if bad == runs {
		receipt(t)
		return
	}
	short := shrink(calls(bad))
	_, diff := compare(short)
	t.Fatalf("HIDDEN_SEED=%d, run %d differs; shortest sequence found:\n%s\nat the last call:\n%s", seed, bad, printCalls(short), diff)
}

// TestGeneratorStatistics shows what the generated calls reach; it needs no
// implementation and runs only when asked for.
func TestGeneratorStatistics(t *testing.T) {
	if os.Getenv("HIDDEN_STATS") == "" {
		t.Skip("set HIDDEN_STATS=1 to count")
	}
	seed := envInt(t, "HIDDEN_SEED", 1)
	total := map[string]int{}
	for run := range int64(1500) {
		m := newModel()
		m.stats = &stats{count: total, refused: map[[2]string]map[int]bool{}, seen: map[string]bool{}}
		for _, c := range randomCalls(seed*1_000_003+run, 60) {
			_, err := m.Do(c.who, deepCopy(c.req).(berth.Request))
			if err != nil {
				total["error: "+err.Error()]++
				total[fmt.Sprintf("  %v from %T", err, c.req)]++
			} else {
				total["successful calls"]++
			}
		}
	}
	keys := make([]string, 0, len(total))
	for k := range total {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		t.Logf("%7d  %s", total[k], k)
	}
}
