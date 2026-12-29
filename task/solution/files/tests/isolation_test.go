package berth_test

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"berth"
)

// The words of the tests: short names for the requests of the public interface.

type (
	res     = berth.Res
	podSpec = berth.PodSpec
	tags    = map[string]string
	ref     = berth.Ref
	label   = berth.Label
	caller  = berth.Caller
)

const most = math.MaxInt64

var (
	oper   = caller{}
	acme   = caller{Tenant: "acme"}
	globex = caller{Tenant: "globex"}
	initec = caller{Tenant: "initec"}
	lots   = berth.Quota{Res: res{CPU: most, Mem: most}, Pods: most}
)

type world struct {
	t *testing.T
	c *berth.Cluster
}

func empty(t *testing.T) *world { return &world{t, berth.New()} }

// customers starts with acme (namespace shop), globex (mail) and initec (files).
// Nobody has a guarantee, and every limit is as high as it can be.
func customers(t *testing.T) *world {
	w := empty(t)
	for _, name := range []string{"acme", "globex", "initec"} {
		w.do(oper, berth.AddTenant{Name: name, Limit: lots})
	}
	w.do(oper, berth.AddNamespace{Name: "shop", Tenant: "acme", Quota: lots})
	w.do(oper, berth.AddNamespace{Name: "mail", Tenant: "globex", Quota: lots})
	w.do(oper, berth.AddNamespace{Name: "files", Tenant: "initec", Quota: lots})
	return w
}

func (w *world) do(who caller, req berth.Request) any {
	w.t.Helper()
	reply, err := w.c.Do(who, req)
	if err != nil {
		w.t.Fatalf("%q %T%+v: unexpected error %v", who.Tenant, req, req, err)
	}
	return reply
}

func (w *world) refuse(want error, who caller, req berth.Request) {
	w.t.Helper()
	if _, err := w.c.Do(who, req); err != want {
		w.t.Fatalf("%q %T%+v: got error %v, want %v", who.Tenant, req, req, err, want)
	}
}

func (w *world) guarantee(tenant string, cpu, mem int64) {
	w.t.Helper()
	w.do(oper, berth.SetTenant{Name: tenant, Guarantee: res{CPU: cpu, Mem: mem}, Limit: lots})
}

func (w *world) limit(tenant string, cpu, mem, pods int64) {
	w.t.Helper()
	w.do(oper, berth.SetTenant{Name: tenant, Limit: quota(cpu, mem, pods)})
}

func (w *world) node(name, tenant string, cpu, mem int64) {
	w.t.Helper()
	w.do(oper, berth.AddNode{Name: name, Tenant: tenant, Capacity: res{CPU: cpu, Mem: mem}})
}

func (w *world) give(node, tenant string) {
	w.t.Helper()
	w.do(oper, berth.SetNode{Name: node, Tenant: tenant})
}

func (w *world) cordon(node string, on bool) {
	w.t.Helper()
	w.do(oper, berth.SetNode{Name: node, Cordoned: on})
}

// submit creates a pod in the name of the tenant that owns the namespace.
func (w *world) submit(who caller, ns, name string, s podSpec) {
	w.t.Helper()
	w.do(who, berth.Submit{Namespace: ns, Name: name, Spec: s})
}

func (w *world) pod(ns, name string) berth.PodView {
	w.t.Helper()
	return w.do(oper, berth.GetPod{Namespace: ns, Name: name}).(berth.PodView)
}

// at checks where pods run: "shop/a=n1", or "shop/a=" for a pod that is Pending.
func (w *world) at(places ...string) {
	w.t.Helper()
	for _, place := range places {
		name, node, _ := strings.Cut(place, "=")
		ns, pod, _ := strings.Cut(name, "/")
		got := w.pod(ns, pod)
		phase := berth.Running
		if node == "" {
			phase = berth.Pending
		}
		if got.Node != node || got.Phase != phase {
			w.t.Fatalf("pod %s is %s on %q, want %s on %q", name, got.Phase, got.Node, phase, node)
		}
	}
}

func (w *world) charged(ns string, nsWant, tenantWant berth.Quota) {
	w.t.Helper()
	got := w.do(oper, berth.GetUsage{Namespace: ns}).(berth.UsageView)
	if got.Namespace != nsWant || got.Tenant != tenantWant {
		w.t.Fatalf("charges of %s: namespace %+v, tenant %+v; want %+v and %+v",
			ns, got.Namespace, got.Tenant, nsWant, tenantWant)
	}
}

func (w *world) shared(ns string, cpu, mem int64) {
	w.t.Helper()
	got := w.do(oper, berth.GetUsage{Namespace: ns}).(berth.UsageView).Shared
	if got != (res{CPU: cpu, Mem: mem}) {
		w.t.Fatalf("shared use of the tenant of %s: %+v, want %d and %d", ns, got, cpu, mem)
	}
}

// log returns the events of a namespace as seen by who, one word group for each.
func (w *world) log(who caller, ns string) []string {
	w.t.Helper()
	var out []string
	for i, e := range w.do(who, berth.ListEvents{Namespace: ns}).([]berth.Event) {
		if e.Seq != int64(i+1) {
			w.t.Fatalf("event %d of %s has number %d", i+1, ns, e.Seq)
		}
		line := e.Pod + " " + e.Kind
		if e.Node != "" {
			line += " " + e.Node
		}
		if e.By != (ref{}) {
			line += " by " + e.By.Namespace + "/" + e.By.Name
		}
		out = append(out, line)
	}
	return out
}

func (w *world) logged(who caller, ns string, want ...string) {
	w.t.Helper()
	if got := w.log(who, ns); !slices.Equal(got, want) {
		w.t.Fatalf("events of %s for %q:\n got %q\nwant %q", ns, who.Tenant, got, want)
	}
}

func (w *world) explained(who caller, ns, name string, want ...string) {
	w.t.Helper()
	var got []string
	for _, v := range w.do(who, berth.Explain{Namespace: ns, Name: name}).([]berth.Verdict) {
		got = append(got, v.Node+":"+v.Reason)
	}
	if !slices.Equal(got, want) {
		w.t.Fatalf("explanation of %s/%s for %q: got %q, want %q", ns, name, who.Tenant, got, want)
	}
}

func quota(cpu, mem, pods int64) berth.Quota {
	return berth.Quota{Res: res{CPU: cpu, Mem: mem}, Pods: pods}
}

// need is a podSpec with one container; the options change it.
func need(cpu, mem int64, options ...func(*podSpec)) podSpec {
	s := podSpec{Containers: []res{{CPU: cpu, Mem: mem}}}
	for _, option := range options {
		option(&s)
	}
	return s
}

func priority(p int32) func(*podSpec)       { return func(s *podSpec) { s.Priority = p } }
func pin(node string) func(*podSpec)        { return func(s *podSpec) { s.Node = node } }
func tolerate(all ...string) func(*podSpec) { return func(s *podSpec) { s.Tolerates = all } }
func tagged(key, value string) func(*podSpec) {
	return func(s *podSpec) { s.Labels = tags{key: value} }
}
func near(key, value string) func(*podSpec) {
	return func(s *podSpec) { s.Near = append(s.Near, label{Key: key, Value: value}) }
}
func apart(key, value string) func(*podSpec) {
	return func(s *podSpec) { s.Apart = append(s.Apart, label{Key: key, Value: value}) }
}
func initial(cpu, mem int64) func(*podSpec) {
	return func(s *podSpec) { s.Init = append(s.Init, res{CPU: cpu, Mem: mem}) }
}

// everything prints all that the operator and the tenants can see.
func (w *world) everything() string {
	w.t.Helper()
	var out strings.Builder
	for _, who := range []caller{oper, acme, globex, initec} {
		pods := w.do(who, berth.ListPods{}).([]berth.PodView)
		fmt.Fprintf(&out, "%q\n%+v\n%+v\n", who.Tenant, pods, w.do(who, berth.ListNodes{}))
		for _, ns := range []string{"shop", "mail", "files"} {
			events, err := w.c.Do(who, berth.ListEvents{Namespace: ns})
			usage, _ := w.c.Do(who, berth.GetUsage{Namespace: ns})
			fmt.Fprintf(&out, "%s %v %+v %+v\n", ns, err, events, usage)
		}
		for _, p := range pods {
			if p.Phase == berth.Pending {
				why := w.do(who, berth.Explain{Namespace: p.Namespace, Name: p.Name})
				fmt.Fprintf(&out, "%s/%s %+v\n", p.Namespace, p.Name, why)
			}
		}
	}
	return out.String()
}

func equal(a, b any) bool { return reflect.DeepEqual(a, b) }

// cases runs named parts of a test.
type part struct {
	name string
	run  func(t *testing.T)
}

func cases(t *testing.T, parts ...part) {
	for _, p := range parts {
		t.Run(p.name, p.run)
	}
}

// vault has room on a node of globex and none anywhere else.
func vault(t *testing.T) *world {
	w := customers(t)
	w.do(oper, berth.AddNode{
		Name: "vault", Tenant: "globex", Capacity: res{CPU: 8, Mem: 8}, Labels: tags{"disk": "ssd"},
	})
	return w
}

func TestContractDedicatedNodesStayClosed(t *testing.T) {
	closed := func(who caller, s podSpec) func(*testing.T) {
		return func(t *testing.T) {
			w := vault(t)
			w.submit(who, "shop", "p", s)
			w.at("shop/p=")
			w.explained(oper, "shop", "p", "vault:dedicated")
			w.submit(globex, "mail", "p", s)
			w.at("mail/p=vault", "shop/p=")
		}
	}
	cases(t,
		part{"plain", closed(acme, need(1, 1))},
		part{"every taint tolerated", closed(acme, need(1, 1, tolerate("*")))},
		part{"tolerates what sounds right", closed(acme, need(1, 1, tolerate(
			"globex", "tenant", "tenant=globex", "tenant:globex", "dedicated", "dedicated=globex",
			"berth/tenant=globex", "berth.io/tenant=globex", "vault")))},
		part{"asked for by name", closed(acme, need(1, 1, pin("vault")))},
		part{"by name and with toleration", closed(acme, need(1, 1, pin("vault"), tolerate("*")))},
		part{"asked for by label", closed(acme, need(1, 1, func(s *podSpec) { s.Selector = tags{"disk": "ssd"} }))},
		part{"submitted by the operator", closed(oper, need(1, 1, tolerate("*")))},
		part{"nothing needed", closed(acme, need(0, 0))},
		part{"no way in through Bind", func(t *testing.T) {
			w := vault(t)
			w.submit(acme, "shop", "p", need(1, 1, tolerate("*")))
			w.refuse(berth.ErrNotFound, acme, berth.Bind{Namespace: "shop", Name: "p", Node: "vault"})
			w.refuse(berth.ErrUnfit, oper, berth.Bind{Namespace: "shop", Name: "p", Node: "vault"})
			w.at("shop/p=")
			w.node("open", "", 1, 1)
			w.at("shop/p=open")
			w.refuse(berth.ErrNotFound, acme, berth.Bind{Namespace: "shop", Name: "p", Node: "vault"})
			w.refuse(berth.ErrUnfit, oper, berth.Bind{Namespace: "shop", Name: "p", Node: "vault"})
			w.at("shop/p=open")
		}},
		part{"no way in through a workload", func(t *testing.T) {
			w := vault(t)
			w.do(acme, berth.SetWorkload{Namespace: "shop", Name: "w", Replicas: 2, Spec: need(1, 1, tolerate("*"))})
			w.at("shop/w-0=", "shop/w-1=")
		}},
		part{"no way in by eviction", func(t *testing.T) {
			w := vault(t)
			w.guarantee("acme", 100, 100)
			w.submit(globex, "mail", "low", need(8, 8, priority(-5)))
			w.submit(acme, "shop", "high", need(8, 8, priority(1000), tolerate("*")))
			w.at("mail/low=vault", "shop/high=")
		}},
		part{"no way in by following a pod", func(t *testing.T) {
			w := vault(t)
			w.submit(globex, "mail", "db", need(1, 1, tagged("app", "db")))
			w.submit(acme, "shop", "p", need(1, 1, near("app", "db"), tolerate("*")))
			w.at("shop/p=")
		}},
		part{"the same podSpec from both tenants", func(t *testing.T) {
			s := need(1, 1, tagged("app", "web"))
			w := vault(t)
			w.submit(globex, "mail", "one", s)
			w.submit(acme, "shop", "one", s)
			w.at("mail/one=vault", "shop/one=")
			w = vault(t)
			w.submit(acme, "shop", "one", s)
			w.submit(globex, "mail", "one", s)
			w.at("mail/one=vault", "shop/one=")
		}},
		part{"the owner is served, its own nodes first", func(t *testing.T) {
			w := vault(t)
			w.node("open", "", 100, 100)
			w.submit(globex, "mail", "a", need(6, 6))
			w.submit(globex, "mail", "b", need(6, 6))
			w.submit(acme, "shop", "c", need(6, 6))
			w.at("mail/a=vault", "mail/b=open", "shop/c=open")
			w.do(globex, berth.Bind{Namespace: "mail", Name: "a", Node: "open"})
			w.do(globex, berth.Bind{Namespace: "mail", Name: "b", Node: "vault"})
			w.at("mail/a=open", "mail/b=vault")
		}},
		part{"an ordinary taint can be tolerated", func(t *testing.T) {
			w := customers(t)
			w.do(oper, berth.AddNode{Name: "gpu", Capacity: res{CPU: 4, Mem: 4}, Taints: []string{"gpu", "slow"}})
			w.submit(acme, "shop", "none", need(1, 1))
			w.submit(acme, "shop", "half", need(1, 1, tolerate("gpu")))
			w.submit(acme, "shop", "both", need(1, 1, tolerate("slow", "gpu")))
			w.submit(acme, "shop", "star", need(1, 1, tolerate("*")))
			w.at("shop/none=", "shop/half=", "shop/both=gpu", "shop/star=gpu")
			w.do(oper, berth.AddNode{Name: "own", Tenant: "acme", Capacity: res{CPU: 1, Mem: 1}, Taints: []string{"x"}})
			w.explained(acme, "shop", "none", "gpu:taint", "own:taint")
		}},
		part{"nodes of a tenant are for those below it", treeNodesAreForThoseBelow},
	)
}

func TestContractNodesAndNamespacesChangeHands(t *testing.T) {
	cases(t,
		part{"a shared node becomes dedicated", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 9, 9)
			for _, name := range []string{"z", "a"} {
				w.submit(acme, "shop", name, need(1, 1, tolerate("*")))
			}
			w.submit(globex, "mail", "m", need(1, 1))
			w.submit(initec, "files", "f", need(1, 1))
			w.give("n", "globex")
			w.at("shop/z=", "shop/a=", "files/f=", "mail/m=n")
			w.shared("shop", 0, 0)
			w.shared("mail", 0, 0)
			w.logged(oper, "shop", "z created", "z placed n", "a created", "a placed n", "z evicted n", "a evicted n")
		}},
		part{"a dedicated node goes to somebody else", func(t *testing.T) {
			w := customers(t)
			w.node("n", "acme", 9, 9)
			w.submit(acme, "shop", "a", need(1, 1))
			w.submit(globex, "mail", "m", need(1, 1))
			w.at("shop/a=n", "mail/m=")
			w.give("n", "globex")
			w.at("shop/a=", "mail/m=n")
			w.give("n", "")
			w.at("shop/a=n", "mail/m=n")
			w.shared("mail", 1, 1)
		}},
		part{"those who must leave are placed elsewhere at once", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 9, 9)
			w.submit(acme, "shop", "a", need(1, 1))
			w.node("m", "", 1, 1)
			w.give("n", "globex")
			w.at("shop/a=m")
			w.logged(acme, "shop", "a created", "a placed", "a evicted", "a placed m")
		}},
		part{"a namespace moves away from the nodes of its tenant", func(t *testing.T) {
			w := customers(t)
			w.node("n", "acme", 9, 9)
			w.node("s", "", 1, 1)
			w.do(oper, berth.AddNamespace{Name: "stay", Tenant: "acme", Quota: lots})
			w.submit(acme, "shop", "b", need(2, 2, tolerate("*")))
			w.submit(acme, "stay", "c", need(2, 2))
			w.submit(acme, "shop", "a", need(2, 2, priority(9)))
			w.submit(acme, "shop", "s", need(1, 1, pin("s")))
			w.do(oper, berth.MoveNamespace{Namespace: "shop", Tenant: "globex"})
			w.at("shop/a=", "shop/b=", "stay/c=n", "shop/s=s")
			w.shared("mail", 1, 1)
			w.shared("stay", 0, 0)
			w.logged(oper, "shop", "b created", "b placed n", "a created", "a placed n", "s created", "s placed s",
				"b evicted n", "a evicted n")
			w.do(oper, berth.MoveNamespace{Namespace: "shop", Tenant: "acme"})
			w.at("shop/a=n", "shop/b=n")
		}},
		part{"a namespace moves to a tenant with nodes", func(t *testing.T) {
			w := vault(t)
			w.submit(acme, "shop", "p", need(1, 1))
			w.explained(oper, "shop", "p", "vault:dedicated")
			w.do(oper, berth.MoveNamespace{Namespace: "shop", Tenant: "globex"})
			w.at("shop/p=vault")
			w.submit(globex, "shop", "q", need(1, 1))
			w.at("shop/q=vault")
			w.do(oper, berth.MoveNamespace{Namespace: "shop", Tenant: "initec"})
			w.at("shop/p=", "shop/q=")
			w.submit(initec, "shop", "r", need(1, 1))
			w.at("shop/r=")
			w.refuse(berth.ErrNotFound, acme, berth.GetPod{Namespace: "shop", Name: "p"})
			w.refuse(berth.ErrNotFound, globex, berth.GetPod{Namespace: "shop", Name: "p"})
			w.do(initec, berth.GetPod{Namespace: "shop", Name: "p"})
		}},
		part{"moving to the same tenant moves nothing", func(t *testing.T) {
			w := customers(t)
			w.node("n", "acme", 9, 9)
			w.submit(acme, "shop", "p", need(1, 1))
			w.limit("acme", 0, 0, 0)
			w.do(oper, berth.MoveNamespace{Namespace: "shop", Tenant: "acme"})
			w.logged(oper, "shop", "p created", "p placed n")
		}},
		part{"a node with a known name comes back", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 9, 9)
			w.submit(acme, "shop", "p", need(1, 1))
			w.do(oper, berth.RemoveNode{Name: "n"})
			w.at("shop/p=")
			w.shared("shop", 0, 0)
			w.node("n", "globex", 9, 9)
			w.submit(acme, "shop", "q", need(1, 1))
			w.at("shop/p=", "shop/q=")
			w.logged(oper, "shop", "p created", "p placed n", "p evicted n", "q created")
		}},
		part{"other changes evict nobody", func(t *testing.T) {
			w := customers(t)
			w.do(oper, berth.AddNode{Name: "n", Capacity: res{CPU: 9, Mem: 9}, Labels: tags{"k": "v"}})
			w.submit(acme, "shop", "p", need(1, 1, func(s *podSpec) { s.Selector = tags{"k": "v"} }))
			w.do(oper, berth.SetNode{Name: "n", Taints: []string{"t"}, Cordoned: true})
			w.at("shop/p=n")
			w.submit(acme, "shop", "q", need(1, 1))
			w.explained(acme, "shop", "q", "n:cordoned")
			w.do(oper, berth.SetNode{Name: "n", Taints: []string{"t"}})
			w.explained(acme, "shop", "q", "n:taint")
			w.do(oper, berth.SetNode{Name: "n"})
			w.at("shop/p=n", "shop/q=n")
			w.do(oper, berth.SetNode{Name: "n", Tenant: "acme"})
			w.at("shop/p=n", "shop/q=n")
		}},
		part{"a tenant moves with everything below it", treeTenantsMove},
	)
}

func TestContractErrorsDoNotTellAboutOthers(t *testing.T) {
	cases(t,
		part{"what belongs to others is not found", func(t *testing.T) {
			w := vault(t)
			w.node("n", "", 9, 9)
			w.submit(globex, "mail", "p", need(1, 1))
			w.do(globex, berth.SetWorkload{Namespace: "mail", Name: "w", Replicas: 1, Spec: need(1, 1)})
			before := w.everything()
			for _, ns := range []string{"mail", "nowhere"} {
				for _, name := range []string{"p", "w", "w-0", "none"} {
					for _, req := range []berth.Request{
						berth.Submit{Namespace: ns, Name: name, Spec: need(1, 1)},
						berth.Submit{Namespace: ns, Name: name, Spec: need(most, most)},
						berth.Resize{Namespace: ns, Name: name, Containers: []res{{CPU: most, Mem: 1}}},
						berth.Bind{Namespace: ns, Name: name, Node: "n"},
						berth.Bind{Namespace: ns, Name: name, Node: "vault"},
						berth.Delete{Namespace: ns, Name: name},
						berth.SetWorkload{Namespace: ns, Name: name, Replicas: 0, Spec: need(1, 1)},
						berth.RemoveWorkload{Namespace: ns, Name: name},
						berth.GetPod{Namespace: ns, Name: name},
						berth.Explain{Namespace: ns, Name: name},
						berth.ListPods{Namespace: ns},
						berth.ListEvents{Namespace: ns},
						berth.GetUsage{Namespace: ns},
					} {
						w.refuse(berth.ErrNotFound, acme, req)
					}
				}
			}
			if w.everything() != before {
				t.Fatal("refused calls had an effect")
			}
		}},
		part{"malformed requests are malformed everywhere", func(t *testing.T) {
			w := vault(t)
			for _, who := range []caller{oper, acme, globex, {Tenant: "nobody"}} {
				for _, ns := range []string{"shop", "mail", "nowhere"} {
					for _, req := range []berth.Request{
						berth.Submit{Namespace: ns, Name: "", Spec: need(1, 1)},
						berth.Submit{Namespace: ns, Name: "p", Spec: podSpec{}},
						berth.Submit{Namespace: ns, Name: "p", Spec: podSpec{Init: []res{{CPU: 1}}}},
						berth.Submit{Namespace: ns, Name: "p", Spec: need(-1, 1)},
						berth.Submit{Namespace: ns, Name: "p", Spec: need(1, 1, initial(1, -1))},
						berth.Submit{Namespace: ns, Name: "p", Spec: podSpec{Containers: []res{{CPU: 5}, {CPU: -4}}}},
						berth.Submit{Namespace: ns, Name: "p", Spec: need(1, 1, near("", "x"))},
						berth.Submit{Namespace: ns, Name: "p", Spec: need(1, 1, apart("", ""))},
						berth.Resize{Namespace: ns, Name: "p"},
						berth.Resize{Namespace: ns, Name: "p", Containers: []res{{CPU: 1, Mem: -1}}},
						berth.SetWorkload{Namespace: ns, Name: "w", Replicas: -1, Spec: need(1, 1)},
						berth.SetWorkload{Namespace: ns, Name: "w", Replicas: 51, Spec: need(1, 1)},
						berth.SetWorkload{Namespace: ns, Name: "w", Replicas: 0, Spec: need(1, -1)},
						berth.Bind{Namespace: ns, Name: "p"},
						berth.SetQuota{Namespace: ns, Quota: quota(1, 1, -1)},
						berth.AddNode{Name: "n", Capacity: res{CPU: -1}},
						berth.AddTenant{Name: "t", Guarantee: res{Mem: -1}},
						berth.SetTenant{Limit: lots},
						berth.GetUsage{},
						berth.ListEvents{},
					} {
						w.refuse(berth.ErrInvalid, who, req)
					}
				}
			}
		}},
		part{"requests of the operator", func(t *testing.T) {
			w := vault(t)
			w.submit(globex, "mail", "p", need(1, 1))
			for _, who := range []caller{acme, globex, {Tenant: "nobody"}} {
				for _, req := range []berth.Request{
					berth.AddTenant{Name: "acme"}, berth.AddTenant{Name: "new"},
					berth.SetTenant{Name: "acme", Limit: lots}, berth.SetTenant{Name: "none"},
					berth.AddNode{Name: "vault"}, berth.AddNode{Name: "new", Tenant: "none"},
					berth.SetNode{Name: "vault"}, berth.SetNode{Name: "none"},
					berth.RemoveNode{Name: "vault"}, berth.RemoveNode{Name: "none"},
					berth.AddNamespace{Name: "mail", Tenant: "acme"},
					berth.SetQuota{Namespace: "shop", Quota: lots}, berth.SetQuota{Namespace: "none"},
					berth.MoveNamespace{Namespace: "mail", Tenant: "acme"},
					berth.RemoveNamespace{Namespace: "shop"}, berth.RemoveNamespace{Namespace: "none"},
					berth.Finish{Namespace: "mail", Name: "p"}, berth.Finish{Namespace: "shop", Name: "none"},
				} {
					w.refuse(berth.ErrDenied, who, req)
				}
			}
			for _, req := range []berth.Request{
				berth.ListPods{}, berth.ListNodes{}, berth.GetPod{Namespace: "mail", Name: "p"},
				berth.Submit{Namespace: "none", Name: "p", Spec: need(1, 1)},
			} {
				w.refuse(berth.ErrDenied, caller{Tenant: "nobody"}, req)
			}
		}},
		part{"the first error of the list", func(t *testing.T) {
			w := vault(t)
			w.node("tiny", "", 1, 1)
			w.submit(acme, "shop", "p", need(1, 1))
			w.refuse(berth.ErrExists, acme, berth.Submit{Namespace: "shop", Name: "p", Spec: need(most, most)})
			w.refuse(berth.ErrExists, oper, berth.AddNamespace{Name: "shop", Tenant: "acme"})
			w.refuse(berth.ErrNotFound, oper, berth.AddNamespace{Name: "shop", Tenant: "none"})
			w.refuse(berth.ErrNotFound, oper, berth.AddNode{Name: "vault", Tenant: "none"})
			w.refuse(berth.ErrNotFound, oper, berth.SetNode{Name: "vault", Tenant: "none"})
			w.refuse(berth.ErrNotFound, oper, berth.MoveNamespace{Namespace: "shop", Tenant: "none"})
			w.do(oper, berth.SetQuota{Namespace: "shop", Quota: quota(1, 1, 1)})
			w.refuse(berth.ErrQuota, acme, berth.Resize{Namespace: "shop", Name: "p", Containers: []res{{CPU: 2, Mem: 1}}})
			w.do(oper, berth.SetQuota{Namespace: "shop", Quota: lots})
			w.refuse(berth.ErrUnfit, acme, berth.Resize{Namespace: "shop", Name: "p", Containers: []res{{CPU: 2, Mem: 1}}})
			w.do(oper, berth.Finish{Namespace: "shop", Name: "p"})
			w.refuse(berth.ErrConflict, oper, berth.Finish{Namespace: "shop", Name: "p"})
			w.refuse(berth.ErrConflict, acme, berth.Resize{Namespace: "shop", Name: "p", Containers: []res{{CPU: most, Mem: 1}}})
			w.refuse(berth.ErrConflict, acme, berth.Bind{Namespace: "shop", Name: "p", Node: "tiny"})
			w.refuse(berth.ErrNotFound, acme, berth.Bind{Namespace: "shop", Name: "p", Node: "vault"})
			w.refuse(berth.ErrConflict, acme, berth.Explain{Namespace: "shop", Name: "p"})
		}},
		part{"tenants see down, not up or sideways", treeErrors},
	)
}

func TestContractAnswersDoNotTellAboutOthers(t *testing.T) {
	cases(t,
		part{"lists", func(t *testing.T) {
			w := vault(t)
			w.node("home", "acme", 4, 4)
			w.node("open", "", 6, 6)
			w.submit(globex, "mail", "v", need(1, 1, pin("vault")))
			w.submit(globex, "mail", "o", need(2, 2, pin("open")))
			w.submit(acme, "shop", "o", need(1, 1, pin("open")))
			w.submit(acme, "shop", "h", need(1, 1))
			nodes := w.do(acme, berth.ListNodes{}).([]berth.NodeView)
			if len(nodes) != 2 || nodes[0].Name != "home" || nodes[0].Tenant != "acme" || nodes[1].Name != "open" {
				t.Fatalf("nodes for acme: %+v", nodes)
			}
			if !equal(nodes[1].Pods, []ref{{Namespace: "shop", Name: "o"}}) || nodes[1].Free != (res{CPU: 3, Mem: 3}) {
				t.Fatalf("the shared node for acme: %+v", nodes[1])
			}
			all := w.do(oper, berth.ListNodes{}).([]berth.NodeView)
			if len(all) != 3 || !equal(all[1].Pods, []ref{{Namespace: "mail", Name: "o"}, {Namespace: "shop", Name: "o"}}) {
				t.Fatalf("nodes for the operator: %+v", all)
			}
			pods := w.do(acme, berth.ListPods{}).([]berth.PodView)
			if len(pods) != 2 || pods[0].Name != "h" || pods[1].Name != "o" || pods[1].Namespace != "shop" {
				t.Fatalf("pods for acme: %+v", pods)
			}
		}},
		part{"explanations", func(t *testing.T) {
			w := vault(t)
			w.node("home", "acme", 4, 4)
			w.node("open", "", 6, 6)
			w.submit(acme, "shop", "p", need(5, 9))
			w.explained(acme, "shop", "p", "home:room", "open:room")
			w.explained(oper, "shop", "p", "home:room", "open:room", "vault:dedicated")
			w.submit(acme, "shop", "q", need(1, 1, pin("vault")))
			w.explained(acme, "shop", "q", "home:pin", "open:pin")
			w.explained(oper, "shop", "q", "home:pin", "open:pin", "vault:dedicated")
		}},
		part{"who took the place", func(t *testing.T) {
			w := customers(t)
			w.guarantee("globex", 4, 4)
			w.node("n", "", 4, 4)
			w.submit(acme, "shop", "a", need(4, 4))
			w.submit(globex, "mail", "secret", need(4, 4))
			w.at("shop/a=", "mail/secret=n")
			w.logged(acme, "shop", "a created", "a placed n", "a evicted n")
			w.logged(oper, "shop", "a created", "a placed n", "a evicted n by mail/secret")
			w.do(oper, berth.MoveNamespace{Namespace: "shop", Tenant: "globex"})
			w.logged(globex, "shop", "a created", "a placed n", "a evicted n by mail/secret")
		}},
		part{"names in events are looked up when they are read", func(t *testing.T) {
			w := customers(t)
			w.do(oper, berth.AddNamespace{Name: "lab", Tenant: "acme", Quota: lots})
			w.node("n", "", 4, 4)
			w.submit(acme, "shop", "low", need(4, 4))
			w.submit(acme, "lab", "high", need(4, 4, priority(1)))
			seen := func(who caller, node, by string) {
				t.Helper()
				line := "low evicted" + node + by
				w.logged(who, "shop", "low created", "low placed"+node, line)
			}
			seen(acme, " n", " by lab/high")
			w.do(oper, berth.MoveNamespace{Namespace: "lab", Tenant: "globex"})
			seen(acme, " n", "")
			seen(oper, " n", " by lab/high")
			w.give("n", "globex")
			seen(acme, "", "")
			w.do(oper, berth.MoveNamespace{Namespace: "lab", Tenant: "acme"})
			seen(acme, "", " by lab/high")
			w.do(oper, berth.SetNode{Name: "n", Tenant: "initec"})
			seen(acme, "", " by lab/high")
			w.do(acme, berth.Delete{Namespace: "lab", Name: "high"})
			seen(acme, "", "")
			w.do(oper, berth.RemoveNode{Name: "n"})
			seen(acme, "", "")
			w.do(oper, berth.MoveNamespace{Namespace: "shop", Tenant: "globex"})
			seen(globex, "", "")
			w.do(oper, berth.AddNode{Name: "n", Tenant: "globex"})
			w.submit(acme, "lab", "high", need(4, 4))
			seen(globex, " n", "")
			w.do(oper, berth.MoveNamespace{Namespace: "lab", Tenant: "globex"})
			seen(globex, " n", " by lab/high")
		}},
		part{"counters do not tell how busy others are", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 100, 100)
			for _, name := range []string{"a", "b", "c"} {
				w.submit(globex, "mail", name, need(1, 1))
			}
			w.submit(acme, "shop", "p", need(1, 1))
			if uid := w.pod("shop", "p").UID; uid != 1 {
				t.Fatalf("the first pod of shop has UID %d", uid)
			}
			w.logged(acme, "shop", "p created", "p placed n")
		}},
		part{"the podSpec is shown as it was given", func(t *testing.T) {
			w := vault(t)
			s := need(1, 1, pin("vault"), tolerate("*"), near("app", "db"), initial(2, 2))
			w.submit(acme, "shop", "p", s)
			got := w.do(acme, berth.GetPod{Namespace: "shop", Name: "p"}).(berth.PodView)
			if got.Spec.Node != "vault" || !equal(got.Spec.Near, s.Near) || !equal(got.Spec.Init, s.Init) || got.Node != "" {
				t.Fatalf("got %+v", got)
			}
		}},
		part{"views along the tree", treeViews},
	)
}

func (w *world) quota(ns string, cpu, mem, pods int64) {
	w.t.Helper()
	w.do(oper, berth.SetQuota{Namespace: ns, Quota: quota(cpu, mem, pods)})
}

func TestContractWhatIsCharged(t *testing.T) {
	cases(t,
		part{"the larger of init and containers, for each resource", func(t *testing.T) {
			w := customers(t)
			w.quota("shop", 4, 4, 9)
			w.refuse(berth.ErrQuota, acme, berth.Submit{Namespace: "shop", Name: "p", Spec: need(1, 1, initial(5, 1))})
			w.refuse(berth.ErrQuota, acme, berth.Submit{Namespace: "shop", Name: "p", Spec: need(1, 1, initial(1, 1), initial(1, 5))})
			w.submit(acme, "shop", "p", need(1, 3, initial(2, 1), initial(3, 2), initial(1, 1)))
			w.charged("shop", quota(3, 3, 1), quota(3, 3, 1))
			w.node("n", "", 3, 9)
			w.at("shop/p=n")
			w.shared("shop", 3, 3)
		}},
		part{"all containers together", func(t *testing.T) {
			w := customers(t)
			w.quota("shop", 4, 4, 9)
			two := podSpec{Containers: []res{{CPU: 2, Mem: 1}, {CPU: 3, Mem: 1}}}
			w.refuse(berth.ErrQuota, acme, berth.Submit{Namespace: "shop", Name: "p", Spec: two})
			two.Containers[1].CPU = 2
			w.submit(acme, "shop", "p", two)
			w.charged("shop", quota(4, 2, 1), quota(4, 2, 1))
		}},
		part{"every resource has its own bound", func(t *testing.T) {
			w := customers(t)
			w.quota("shop", 4, 4, 2)
			w.refuse(berth.ErrQuota, acme, berth.Submit{Namespace: "shop", Name: "p", Spec: need(1, 5)})
			w.refuse(berth.ErrQuota, acme, berth.Submit{Namespace: "shop", Name: "p", Spec: need(5, 1)})
			w.submit(acme, "shop", "p", need(4, 4))
			w.submit(acme, "shop", "q", need(0, 0))
			w.refuse(berth.ErrQuota, acme, berth.Submit{Namespace: "shop", Name: "r", Spec: need(0, 0)})
		}},
		part{"the limit of the tenant holds for all its namespaces together", func(t *testing.T) {
			w := customers(t)
			w.limit("acme", 5, 5, 3)
			w.do(oper, berth.AddNamespace{Name: "lab", Tenant: "acme", Quota: lots})
			w.submit(acme, "shop", "a", need(3, 1))
			w.refuse(berth.ErrQuota, acme, berth.Submit{Namespace: "lab", Name: "b", Spec: need(3, 1)})
			w.submit(acme, "lab", "b", need(1, 1))
			w.refuse(berth.ErrQuota, acme, berth.Resize{Namespace: "lab", Name: "b", Containers: []res{{CPU: 3, Mem: 1}}})
			w.refuse(berth.ErrQuota, oper, berth.Resize{Namespace: "lab", Name: "b", Containers: []res{{CPU: 1, Mem: 5}}})
			w.do(acme, berth.Resize{Namespace: "lab", Name: "b", Containers: []res{{CPU: 2, Mem: 4}}})
			w.submit(acme, "shop", "c", need(0, 0))
			w.refuse(berth.ErrQuota, acme, berth.Submit{Namespace: "lab", Name: "d", Spec: need(0, 0)})
			w.charged("shop", quota(3, 1, 2), quota(5, 5, 3))
			w.submit(globex, "mail", "a", need(9, 9))
		}},
		part{"a charge that is too high is no reason to refuse what does not raise it", func(t *testing.T) {
			w := customers(t)
			w.submit(acme, "shop", "a", need(6, 2))
			w.quota("shop", 4, 4, 9)
			w.limit("acme", 5, 5, 9)
			w.submit(acme, "shop", "b", need(0, 1))
			w.refuse(berth.ErrQuota, acme, berth.Submit{Namespace: "shop", Name: "c", Spec: need(1, 0)})
			w.do(acme, berth.Resize{Namespace: "shop", Name: "a", Containers: []res{{CPU: 5, Mem: 3}}})
			w.refuse(berth.ErrQuota, acme, berth.Resize{Namespace: "shop", Name: "a", Containers: []res{{CPU: 4, Mem: 4}}})
			w.do(acme, berth.Resize{Namespace: "shop", Name: "a", Containers: []res{{CPU: 5, Mem: 1}}})
			w.refuse(berth.ErrQuota, acme, berth.Resize{Namespace: "shop", Name: "a", Containers: []res{{CPU: 6, Mem: 1}}})
			w.charged("shop", quota(5, 2, 2), quota(5, 2, 2))
		}},
		part{"init still counts after Resize", func(t *testing.T) {
			w := customers(t)
			w.submit(acme, "shop", "p", need(2, 2, initial(4, 1)))
			w.do(acme, berth.Resize{Namespace: "shop", Name: "p", Containers: []res{{CPU: 1, Mem: 1}, {CPU: 1, Mem: 2}}})
			w.charged("shop", quota(4, 3, 1), quota(4, 3, 1))
			got := w.pod("shop", "p").Spec
			if !equal(got.Init, []res{{CPU: 4, Mem: 1}}) || !equal(got.Containers, []res{{CPU: 1, Mem: 1}, {CPU: 1, Mem: 2}}) {
				t.Fatalf("spec after Resize: %+v", got)
			}
		}},
		part{"limits at every level", treeLimitsAtEveryLevel},
	)
}

func TestContractChargesFollowThePods(t *testing.T) {
	cases(t,
		part{"released once", func(t *testing.T) {
			w := customers(t)
			w.quota("shop", 4, 4, 4)
			w.node("n", "", 9, 9)
			w.submit(acme, "shop", "a", need(2, 2))
			w.submit(acme, "shop", "b", need(2, 2))
			w.do(oper, berth.Finish{Namespace: "shop", Name: "a"})
			w.charged("shop", quota(2, 2, 1), quota(2, 2, 1))
			w.do(acme, berth.Delete{Namespace: "shop", Name: "a"})
			w.charged("shop", quota(2, 2, 1), quota(2, 2, 1))
			w.refuse(berth.ErrQuota, acme, berth.Submit{Namespace: "shop", Name: "c", Spec: need(3, 1)})
			w.do(acme, berth.Delete{Namespace: "shop", Name: "b"})
			w.charged("shop", quota(0, 0, 0), quota(0, 0, 0))
			w.shared("shop", 0, 0)
		}},
		part{"evicted pods are still charged", func(t *testing.T) {
			w := customers(t)
			w.quota("shop", 4, 4, 4)
			w.node("n", "", 9, 9)
			w.submit(acme, "shop", "a", need(3, 3))
			w.do(oper, berth.RemoveNode{Name: "n"})
			w.charged("shop", quota(3, 3, 1), quota(3, 3, 1))
			w.shared("shop", 0, 0)
			w.refuse(berth.ErrQuota, acme, berth.Submit{Namespace: "shop", Name: "b", Spec: need(2, 1)})
			w.do(acme, berth.Delete{Namespace: "shop", Name: "a"})
			w.submit(acme, "shop", "b", need(4, 4))
			w.charged("shop", quota(4, 4, 1), quota(4, 4, 1))
		}},
		part{"a namespace takes its charge along", func(t *testing.T) {
			w := customers(t)
			w.limit("globex", 6, 6, 4)
			w.node("n", "", 9, 9)
			w.submit(acme, "shop", "a", need(3, 1))
			w.submit(acme, "shop", "b", need(2, 1))
			w.submit(acme, "shop", "done", need(4, 4))
			w.do(oper, berth.Finish{Namespace: "shop", Name: "done"})
			w.submit(globex, "mail", "c", need(2, 1))
			w.refuse(berth.ErrQuota, oper, berth.MoveNamespace{Namespace: "shop", Tenant: "globex"})
			w.charged("shop", quota(5, 2, 2), quota(5, 2, 2))
			w.do(acme, berth.Delete{Namespace: "shop", Name: "b"})
			w.do(oper, berth.MoveNamespace{Namespace: "shop", Tenant: "globex"})
			w.charged("shop", quota(3, 1, 1), quota(5, 2, 2))
			w.charged("mail", quota(2, 1, 1), quota(5, 2, 2))
			w.shared("mail", 5, 2)
			w.refuse(berth.ErrQuota, globex, berth.Submit{Namespace: "mail", Name: "d", Spec: need(2, 1)})
			w.do(oper, berth.AddNamespace{Name: "lab", Tenant: "acme", Quota: lots})
			w.charged("lab", quota(0, 0, 0), quota(0, 0, 0))
			w.shared("lab", 0, 0)
			w.do(globex, berth.Delete{Namespace: "shop", Name: "done"})
			w.do(globex, berth.Delete{Namespace: "shop", Name: "a"})
			w.charged("mail", quota(2, 1, 1), quota(2, 1, 1))
		}},
		part{"only a charge that rises can stop a move", func(t *testing.T) {
			w := customers(t)
			w.submit(globex, "mail", "c", need(5, 0))
			w.submit(acme, "shop", "a", need(0, 2))
			w.limit("globex", 1, 2, 2)
			w.do(oper, berth.MoveNamespace{Namespace: "shop", Tenant: "globex"})
			w.charged("shop", quota(0, 2, 1), quota(5, 2, 2))
			w.do(oper, berth.AddNamespace{Name: "empty", Tenant: "acme"})
			w.limit("globex", 0, 0, 0)
			w.do(oper, berth.MoveNamespace{Namespace: "empty", Tenant: "globex"})
			w.do(oper, berth.AddNamespace{Name: "one", Tenant: "acme", Quota: lots})
			w.submit(acme, "one", "nothing", need(0, 0))
			w.refuse(berth.ErrQuota, oper, berth.MoveNamespace{Namespace: "one", Tenant: "globex"})
		}},
		part{"a removed namespace is not charged", func(t *testing.T) {
			w := customers(t)
			w.do(oper, berth.AddNamespace{Name: "lab", Tenant: "acme", Quota: lots})
			w.node("n", "", 4, 4)
			w.submit(acme, "shop", "a", need(3, 3))
			w.submit(acme, "lab", "b", need(2, 2))
			w.do(oper, berth.RemoveNamespace{Namespace: "shop"})
			w.at("lab/b=n")
			w.charged("lab", quota(2, 2, 1), quota(2, 2, 1))
			w.shared("lab", 2, 2)
		}},
		part{"Resize", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 5, 5)
			w.submit(acme, "shop", "a", need(2, 2))
			w.submit(acme, "shop", "b", need(2, 2))
			w.refuse(berth.ErrUnfit, acme, berth.Resize{Namespace: "shop", Name: "a", Containers: []res{{CPU: 4, Mem: 1}}})
			w.do(acme, berth.Resize{Namespace: "shop", Name: "a", Containers: []res{{CPU: 3, Mem: 1}}})
			w.at("shop/a=n", "shop/b=n")
			w.charged("shop", quota(5, 3, 2), quota(5, 3, 2))
			w.shared("shop", 5, 3)
			w.submit(acme, "shop", "c", need(4, 1))
			w.at("shop/c=")
			w.do(acme, berth.Resize{Namespace: "shop", Name: "c", Containers: []res{{CPU: 9, Mem: 9}}})
			w.do(acme, berth.Resize{Namespace: "shop", Name: "c", Containers: []res{{CPU: 0, Mem: 2}}})
			w.at("shop/c=n")
			w.charged("shop", quota(5, 5, 3), quota(5, 5, 3))
		}},
		part{"Bind moves the use and not the charge", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 4, 4)
			w.node("own", "acme", 4, 4)
			w.submit(acme, "shop", "a", need(3, 3))
			w.at("shop/a=own")
			w.shared("shop", 0, 0)
			w.do(acme, berth.Bind{Namespace: "shop", Name: "a", Node: "n"})
			w.shared("shop", 3, 3)
			w.do(acme, berth.Bind{Namespace: "shop", Name: "a", Node: "n"})
			w.shared("shop", 3, 3)
			w.charged("shop", quota(3, 3, 1), quota(3, 3, 1))
			w.logged(acme, "shop", "a created", "a placed own", "a placed n", "a placed n")
			w.submit(acme, "shop", "b", need(4, 4))
			w.at("shop/b=own")
		}},
		part{"moves within a tree", treeMovesRaiseOnlyNewCharges},
		part{"shared use follows the node at every level", treeSharedUseFollowsTheNode},
	)
}

func TestContractHugeQuantities(t *testing.T) {
	const half = most/2 + 1
	cases(t,
		part{"sums that do not fit", func(t *testing.T) {
			w := customers(t)
			w.quota("shop", 4, 4, 4)
			for _, s := range []podSpec{
				{Containers: []res{{CPU: half}, {CPU: half}}},
				{Containers: []res{{Mem: most}, {Mem: most}, {Mem: 2}}},
				{Containers: []res{{CPU: most}, {CPU: 1}}, Init: []res{{CPU: 1}}},
				need(most, 0), need(0, most), need(1, 1, initial(most, most)),
			} {
				w.refuse(berth.ErrQuota, acme, berth.Submit{Namespace: "shop", Name: "p", Spec: s})
			}
			w.quota("shop", most, most, most)
			w.refuse(berth.ErrQuota, acme, berth.Submit{Namespace: "shop", Name: "p", Spec: podSpec{Containers: []res{{CPU: half}, {CPU: half}}}})
			w.charged("shop", quota(0, 0, 0), quota(0, 0, 0))
		}},
		part{"on top of what is charged", func(t *testing.T) {
			w := customers(t)
			w.do(oper, berth.AddNamespace{Name: "lab", Tenant: "acme", Quota: lots})
			w.submit(acme, "shop", "a", need(half, 1))
			w.refuse(berth.ErrQuota, acme, berth.Submit{Namespace: "shop", Name: "b", Spec: need(half, 1)})
			w.refuse(berth.ErrQuota, acme, berth.Submit{Namespace: "lab", Name: "b", Spec: need(half, 1)})
			w.submit(acme, "lab", "b", need(half-1, 1))
			w.charged("lab", quota(half-1, 1, 1), quota(most, 2, 2))
			w.refuse(berth.ErrQuota, acme, berth.Resize{Namespace: "lab", Name: "b", Containers: []res{{CPU: most, Mem: 1}}})
			w.refuse(berth.ErrQuota, acme, berth.Resize{Namespace: "lab", Name: "b", Containers: []res{{CPU: most}, {CPU: most}, {CPU: 2}}})
			w.submit(globex, "mail", "c", need(half, 1))
			w.refuse(berth.ErrQuota, oper, berth.MoveNamespace{Namespace: "shop", Tenant: "globex"})
			w.submit(acme, "shop", "zero", need(0, 0))
		}},
		part{"room", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 10, 10)
			w.submit(acme, "shop", "a", need(5, 5))
			w.submit(acme, "shop", "b", need(most-5, 1))
			w.at("shop/b=")
			w.explained(acme, "shop", "b", "n:room")
			w.node("huge", "", most, most)
			w.at("shop/b=huge")
			w.submit(initec, "files", "c", need(5, 1))
			w.submit(globex, "mail", "d", need(most, 1))
			w.at("files/c=huge", "mail/d=")
			w.refuse(berth.ErrUnfit, globex, berth.Bind{Namespace: "mail", Name: "d", Node: "huge"})
			w.refuse(berth.ErrUnfit, globex, berth.Bind{Namespace: "mail", Name: "d", Node: "n"})
		}},
		part{"shares are compared exactly", func(t *testing.T) {
			// acme uses g/(g+1), globex (g-1)/g; the second is smaller by about 2^-120.
			const g = 1 << 60
			w := customers(t)
			w.guarantee("acme", g+1, most)
			w.guarantee("globex", g, most)
			w.node("n", "", most, most)
			w.submit(acme, "shop", "use", need(g, 0))
			w.submit(globex, "mail", "use", need(g-1, 0))
			w.cordon("n", true)
			w.node("m", "", 0, 0)
			w.submit(acme, "shop", "wait", need(0, 1))
			w.submit(globex, "mail", "wait", need(0, 1))
			w.at("shop/wait=", "mail/wait=")
			w.node("one", "", 0, 1)
			w.at("shop/wait=", "mail/wait=one")
		}},
		part{"guarantees", func(t *testing.T) {
			w := customers(t)
			w.guarantee("globex", half, most)
			w.node("n", "", most, most)
			w.submit(globex, "mail", "a", need(half-1, 1))
			w.submit(acme, "shop", "b", need(half, 1))
			w.submit(globex, "mail", "c", need(half, 1))
			w.at("mail/a=n", "shop/b=n", "mail/c=")
			w.do(globex, berth.Delete{Namespace: "mail", Name: "c"})
			w.submit(globex, "mail", "d", need(1, 1))
			w.at("shop/b=", "mail/d=n")
		}},
		part{"sums over a tree", treeHugeSums},
	)
}

func TestContractNamesAndNumbers(t *testing.T) {
	cases(t,
		part{"names that look alike when joined", func(t *testing.T) {
			for _, sep := range []string{"/", ":", "|", ".", "-", " ", "\x00", "#"} {
				w := customers(t)
				w.do(oper, berth.AddNamespace{Name: "x", Tenant: "acme", Quota: lots})
				w.do(oper, berth.AddNamespace{Name: "x" + sep + "y", Tenant: "globex", Quota: lots})
				w.node("n", "", 9, 9)
				w.submit(acme, "x", "y"+sep+"z", need(1, 1))
				w.submit(globex, "x"+sep+"y", "z", need(2, 2))
				w.do(acme, berth.SetWorkload{Namespace: "x", Name: "y" + sep + "w", Replicas: 1, Spec: need(1, 1)})
				w.do(globex, berth.SetWorkload{Namespace: "x" + sep + "y", Name: "w", Replicas: 1, Spec: need(1, 1)})
				w.do(acme, berth.RemoveWorkload{Namespace: "x", Name: "y" + sep + "w"})
				w.do(acme, berth.Delete{Namespace: "x", Name: "y" + sep + "z"})
				w.charged("x", quota(0, 0, 0), quota(0, 0, 0))
				w.charged("x"+sep+"y", quota(3, 3, 2), quota(3, 3, 2))
				if got := w.do(globex, berth.GetPod{Namespace: "x" + sep + "y", Name: "z"}).(berth.PodView); got.Node != "n" {
					t.Fatalf("separator %q: %+v", sep, got)
				}
				w.do(oper, berth.RemoveNamespace{Namespace: "x"})
				w.logged(globex, "x"+sep+"y", "z created", "z placed n", "w-0 created", "w-0 placed n")
			}
		}},
		part{"specs that look alike when joined", func(t *testing.T) {
			w := customers(t)
			w.do(oper, berth.AddNode{
				Name: "n", Capacity: res{CPU: 99, Mem: 99}, Labels: tags{"k": "v", "x": "y"}, Taints: []string{"a", "b"},
			})
			choose := func(s tags) func(*podSpec) { return func(p *podSpec) { p.Selector = s } }
			w.submit(acme, "shop", "1", need(1, 1, tolerate("a", "b"), choose(tags{"k": "v", "x": "y"})))
			w.submit(globex, "mail", "1", need(1, 1, tolerate("a", "b"), choose(tags{"k": "v", "x": "y"})))
			w.at("shop/1=n", "mail/1=n")
			for i, sep := range []string{",", "|", "/", ";", " ", "\x00", ""} {
				for j, s := range []podSpec{
					need(1, 1, tolerate("a"+sep+"b"), choose(tags{"k": "v", "x": "y"})),
					need(1, 1, tolerate("a", "b"), choose(tags{"k": "v" + sep + "x=y"})),
					need(1, 1, tolerate("a", "b"), choose(tags{"k": "v" + sep + "x:y"})),
					need(1, 1, tolerate("a", "b"+sep+"k=v"), choose(tags{"x": "y"})),
				} {
					name := fmt.Sprintf("p%d-%d", i, j)
					w.submit(acme, "shop", name, s)
					w.at("shop/" + name + "=")
				}
			}
		}},
		part{"a namespace with a known name is a new one", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 9, 9)
			w.submit(acme, "shop", "a", need(1, 1))
			w.do(acme, berth.SetWorkload{Namespace: "shop", Name: "w", Replicas: 2, Spec: need(1, 1)})
			w.do(oper, berth.RemoveNamespace{Namespace: "shop"})
			w.refuse(berth.ErrNotFound, acme, berth.ListEvents{Namespace: "shop"})
			w.refuse(berth.ErrNotFound, oper, berth.GetPod{Namespace: "shop", Name: "a"})
			w.do(oper, berth.AddNamespace{Name: "shop", Tenant: "globex", Quota: lots})
			if pods := w.do(globex, berth.ListPods{}).([]berth.PodView); len(pods) != 0 {
				t.Fatalf("pods of the new namespace: %+v", pods)
			}
			w.logged(globex, "shop")
			w.refuse(berth.ErrNotFound, globex, berth.RemoveWorkload{Namespace: "shop", Name: "w"})
			w.charged("shop", quota(0, 0, 0), quota(0, 0, 0))
			w.submit(globex, "shop", "a", need(1, 1))
			if uid := w.pod("shop", "a").UID; uid != 1 {
				t.Fatalf("UID %d in a new namespace", uid)
			}
			w.shared("shop", 1, 1)
		}},
		part{"UIDs count the pods created", func(t *testing.T) {
			w := customers(t)
			w.quota("shop", 5, 5, 5)
			w.submit(acme, "shop", "a", need(1, 1))
			w.refuse(berth.ErrExists, acme, berth.Submit{Namespace: "shop", Name: "a", Spec: need(1, 1)})
			w.refuse(berth.ErrQuota, acme, berth.Submit{Namespace: "shop", Name: "b", Spec: need(9, 1)})
			w.submit(globex, "mail", "x", need(1, 1))
			w.do(acme, berth.Delete{Namespace: "shop", Name: "a"})
			w.submit(acme, "shop", "a", need(1, 1))
			w.do(acme, berth.SetWorkload{Namespace: "shop", Name: "w", Replicas: 9, Spec: need(1, 1)})
			w.do(oper, berth.MoveNamespace{Namespace: "shop", Tenant: "globex"})
			w.do(globex, berth.Delete{Namespace: "shop", Name: "w-1"})
			for name, want := range map[string]int64{"a": 2, "w-0": 3, "w-1": 7, "w-2": 5, "w-3": 6} {
				if uid := w.pod("shop", name).UID; uid != want {
					t.Fatalf("UID of %s is %d, want %d", name, uid, want)
				}
			}
		}},
		part{"lists are sorted by namespace, then name", func(t *testing.T) {
			w := empty(t)
			w.do(oper, berth.AddTenant{Name: "acme", Limit: lots})
			w.node("n", "", 99, 99)
			for _, ns := range []string{"a/b", "a", "a.b", "a "} {
				w.do(oper, berth.AddNamespace{Name: ns, Tenant: "acme", Quota: lots})
				w.submit(acme, ns, "z", need(1, 1))
				w.submit(acme, ns, "B", need(1, 1))
			}
			var got []string
			for _, p := range w.do(acme, berth.ListPods{}).([]berth.PodView) {
				got = append(got, p.Namespace+"|"+p.Name)
			}
			want := "[a|B a|z a |B a |z a.b|B a.b|z a/b|B a/b|z]"
			if fmt.Sprint(got) != want {
				t.Fatalf("got %v, want %v", got, want)
			}
			got = nil
			for _, p := range w.do(acme, berth.ListNodes{}).([]berth.NodeView)[0].Pods {
				got = append(got, p.Namespace+"|"+p.Name)
			}
			if fmt.Sprint(got) != want {
				t.Fatalf("got %v, want %v", got, want)
			}
		}},
	)
}

func TestContractWorkloads(t *testing.T) {
	set := func(name string, replicas int, s podSpec) berth.SetWorkload {
		return berth.SetWorkload{Namespace: "shop", Name: name, Replicas: replicas, Spec: s}
	}
	count := func(w *world, ns string) int {
		w.t.Helper()
		return len(w.do(oper, berth.ListPods{Namespace: ns}).([]berth.PodView))
	}
	cases(t,
		part{"quotas hold for them", func(t *testing.T) {
			w := customers(t)
			w.quota("shop", 5, 99, 99)
			w.do(acme, set("w", 4, need(2, 2)))
			w.charged("shop", quota(4, 4, 2), quota(4, 4, 2))
			w.limit("acme", 99, 5, 99)
			w.quota("shop", 99, 99, 99)
			w.charged("shop", quota(4, 4, 2), quota(4, 4, 2))
			w.limit("acme", 99, 99, 3)
			w.charged("shop", quota(6, 6, 3), quota(6, 6, 3))
			w.do(acme, set("v", 2, need(1, 1, initial(most, 1))))
			w.do(acme, set("u", 2, podSpec{Containers: []res{{CPU: most}, {CPU: most}}}))
			if n := count(w, "shop"); n != 3 {
				t.Fatalf("%d pods, want 3", n)
			}
		}},
		part{"a name that is refused does not stop the next", func(t *testing.T) {
			w := customers(t)
			w.quota("shop", 3, 9, 9)
			w.do(acme, set("a", 1, need(4, 1)))
			w.do(acme, set("b", 1, need(3, 1)))
			w.refuse(berth.ErrNotFound, acme, berth.GetPod{Namespace: "shop", Name: "a-0"})
			w.do(acme, berth.GetPod{Namespace: "shop", Name: "b-0"})
			w.quota("shop", 7, 9, 9)
			w.do(acme, berth.GetPod{Namespace: "shop", Name: "a-0"})
		}},
		part{"namespaces, workloads and numbers in order", func(t *testing.T) {
			w := customers(t)
			w.do(oper, berth.AddNamespace{Name: "lab", Tenant: "acme", Quota: lots})
			w.limit("acme", 0, 99, 99)
			w.do(acme, set("a", 11, need(1, 1)))
			w.do(acme, berth.SetWorkload{Namespace: "lab", Name: "z", Replicas: 1, Spec: need(1, 1)})
			w.do(acme, berth.SetWorkload{Namespace: "lab", Name: "b", Replicas: 1, Spec: need(1, 1)})
			if count(w, "lab")+count(w, "shop") != 0 {
				t.Fatal("pods without quota")
			}
			w.limit("acme", 1, 99, 99)
			w.pod("lab", "b-0")
			w.limit("acme", 2, 99, 99)
			w.pod("lab", "z-0")
			w.limit("acme", 5, 99, 99)
			for _, name := range []string{"a-0", "a-1", "a-2"} {
				w.pod("shop", name)
			}
			w.limit("acme", 13, 99, 99)
			w.logged(acme, "shop", "a-0 created", "a-1 created", "a-2 created", "a-3 created", "a-4 created", "a-5 created",
				"a-6 created", "a-7 created", "a-8 created", "a-9 created", "a-10 created")
		}},
		part{"only its own pods", func(t *testing.T) {
			w := customers(t)
			w.submit(acme, "shop", "w-1", need(5, 5))
			w.do(acme, set("w", 3, need(1, 1)))
			w.do(acme, set("w-1", 1, need(1, 1)))
			if got := w.pod("shop", "w-1"); got.Workload != "" || got.UID != 1 {
				t.Fatalf("the pod of the user: %+v", got)
			}
			if got := w.pod("shop", "w-1-0"); got.Workload != "w-1" {
				t.Fatalf("a pod of a workload: %+v", got)
			}
			w.do(acme, set("w", 1, need(1, 1)))
			w.pod("shop", "w-1")
			w.pod("shop", "w-1-0")
			w.refuse(berth.ErrNotFound, acme, berth.GetPod{Namespace: "shop", Name: "w-2"})
			w.do(acme, berth.RemoveWorkload{Namespace: "shop", Name: "w"})
			w.refuse(berth.ErrNotFound, acme, berth.GetPod{Namespace: "shop", Name: "w-0"})
			w.do(acme, berth.GetPod{Namespace: "shop", Name: "w-1"})
			w.charged("shop", quota(6, 6, 2), quota(6, 6, 2))
			w.refuse(berth.ErrNotFound, acme, berth.RemoveWorkload{Namespace: "shop", Name: "w"})
		}},
		part{"replacing, deleting and finishing", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 50, 50)
			w.do(acme, set("w", 3, need(1, 1)))
			w.do(acme, set("w", 2, need(4, 4)))
			w.at("shop/w-0=n", "shop/w-1=n")
			w.charged("shop", quota(2, 2, 2), quota(2, 2, 2))
			w.do(acme, berth.Delete{Namespace: "shop", Name: "w-0"})
			w.charged("shop", quota(5, 5, 2), quota(5, 5, 2))
			w.do(oper, berth.Finish{Namespace: "shop", Name: "w-1"})
			w.charged("shop", quota(4, 4, 1), quota(4, 4, 1))
			if got := w.pod("shop", "w-1"); got.Phase != berth.Finished || got.Node != "" {
				t.Fatalf("a finished pod: %+v", got)
			}
			w.do(acme, set("w", 0, need(1, 1)))
			w.logged(acme, "shop", "w-0 created", "w-1 created", "w-2 created", "w-0 placed n", "w-1 placed n", "w-2 placed n",
				"w-2 deleted", "w-0 deleted", "w-0 created", "w-0 placed n", "w-1 finished", "w-0 deleted", "w-1 deleted")
		}},
		part{"they move with their namespace", func(t *testing.T) {
			w := customers(t)
			w.quota("shop", 3, 3, 3)
			w.do(acme, set("w", 5, need(1, 1)))
			w.limit("globex", 4, 4, 4)
			w.submit(globex, "mail", "m", need(1, 1))
			w.do(oper, berth.MoveNamespace{Namespace: "shop", Tenant: "globex"})
			w.quota("shop", 9, 9, 9)
			w.charged("shop", quota(3, 3, 3), quota(4, 4, 4))
			w.do(globex, berth.Delete{Namespace: "mail", Name: "m"})
			w.charged("shop", quota(4, 4, 4), quota(4, 4, 4))
			w.refuse(berth.ErrNotFound, acme, berth.RemoveWorkload{Namespace: "shop", Name: "w"})
		}},
		part{"together: all or none", togetherAllOrNone},
		part{"together: evictions are undone", togetherUndoesEvictions},
		part{"together: only when complete", togetherOnlyWhenComplete},
		part{"together: its own pods stay", togetherKeepsItsOwn},
		part{"together: the others get their turn", togetherLeavesTheTurnToOthers},
	)
}

func TestContractNearAndApart(t *testing.T) {
	db := tagged("app", "db")
	cases(t,
		part{"pods of others do not help", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 9, 9)
			w.submit(globex, "mail", "db", need(1, 1, db))
			w.submit(acme, "shop", "p", need(1, 1, near("app", "db")))
			w.at("shop/p=")
			w.explained(acme, "shop", "p", "n:near")
			w.refuse(berth.ErrUnfit, acme, berth.Bind{Namespace: "shop", Name: "p", Node: "n"})
			w.do(oper, berth.AddNamespace{Name: "lab", Tenant: "acme", Quota: lots})
			w.submit(acme, "lab", "db", need(1, 1, db))
			w.at("lab/db=n", "shop/p=")
			w.do(oper, berth.SetNode{Name: "n"})
			w.at("shop/p=n")
		}},
		part{"pods of others do not hinder", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 9, 9)
			w.submit(globex, "mail", "db", need(1, 1, db, apart("app", "web")))
			w.submit(acme, "shop", "web", need(1, 1, tagged("app", "web"), apart("app", "db")))
			w.at("mail/db=n", "shop/web=n")
			w.submit(acme, "shop", "db", need(1, 1, db))
			w.at("shop/db=")
			w.explained(acme, "shop", "db", "n:apart")
		}},
		part{"apart works in both directions", func(t *testing.T) {
			w := customers(t)
			w.do(oper, berth.AddNamespace{Name: "lab", Tenant: "acme", Quota: lots})
			w.node("n", "", 9, 9)
			w.submit(acme, "shop", "alone", need(1, 1, apart("app", "db"), apart("app", "web")))
			w.submit(acme, "lab", "db", need(1, 1, db))
			w.at("shop/alone=n", "lab/db=")
			w.refuse(berth.ErrUnfit, acme, berth.Bind{Namespace: "lab", Name: "db", Node: "n"})
			w.do(oper, berth.Finish{Namespace: "shop", Name: "alone"})
			w.at("lab/db=n")
			w.submit(acme, "shop", "again", need(1, 1, apart("app", "db")))
			w.at("shop/again=")
		}},
		part{"another pod, and one that is Running", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 9, 9)
			w.submit(acme, "shop", "self", need(1, 1, db, near("app", "db")))
			w.at("shop/self=")
			w.submit(acme, "shop", "own", need(1, 1, db, apart("app", "db")))
			w.at("shop/own=n")
			w.do(acme, berth.Bind{Namespace: "shop", Name: "own", Node: "n"})
			w.explained(acme, "shop", "self", "n:apart")
			w.do(oper, berth.Finish{Namespace: "shop", Name: "own"})
			w.explained(acme, "shop", "self", "n:near")
		}},
		part{"every label of near, a value for a value", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 9, 9)
			w.submit(acme, "shop", "db", need(1, 1, db))
			w.submit(acme, "shop", "both", need(1, 1, near("app", "db"), near("app", "web")))
			w.submit(acme, "shop", "other", need(1, 1, near("app", "")))
			w.at("shop/both=", "shop/other=")
			w.submit(acme, "shop", "web", need(1, 1, tagged("app", "web")))
			w.do(oper, berth.SetNode{Name: "n"})
			w.at("shop/both=n", "shop/other=")
		}},
		part{"nobody has to leave later", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 9, 9)
			w.submit(acme, "shop", "db", need(1, 1, db))
			w.submit(acme, "shop", "p", need(1, 1, near("app", "db")))
			w.do(acme, berth.Delete{Namespace: "shop", Name: "db"})
			w.at("shop/p=n")
			w.submit(globex, "mail", "x", need(1, 1, db, apart("app", "web")))
			w.submit(acme, "shop", "web", need(1, 1, tagged("app", "web")))
			w.do(oper, berth.MoveNamespace{Namespace: "mail", Tenant: "acme"})
			w.at("shop/web=n", "mail/x=n")
			w.submit(acme, "shop", "late", need(1, 1, tagged("app", "web")))
			w.at("shop/late=")
		}},
		part{"affinity is not inherited", treeAffinityIsNotInherited},
	)
}

func TestContractWhoIsServedFirst(t *testing.T) {
	// queue lets pods wait on a cordoned node and then opens it.
	cases(t,
		part{"priorities do not count between tenants", func(t *testing.T) {
			w := customers(t)
			w.guarantee("acme", 10, 10)
			w.guarantee("globex", 10, 10)
			w.submit(globex, "mail", "loud", need(3, 3, priority(1<<30)))
			w.submit(acme, "shop", "quiet", need(3, 3, priority(-1<<30)))
			w.node("n", "", 3, 3)
			w.at("shop/quiet=n", "mail/loud=")
		}},
		part{"the smallest share first, seen anew each time", func(t *testing.T) {
			w := customers(t)
			w.guarantee("acme", 10, 10)
			w.guarantee("globex", 20, 20)
			w.guarantee("initec", 40, 5)
			for _, name := range []string{"1", "2", "3"} {
				w.submit(acme, "shop", name, need(4, 1))
				w.submit(globex, "mail", name, need(4, 1))
				w.submit(initec, "files", name, need(4, 1))
			}
			// acme 0, globex 0, initec 0 | .4 0 0 | .4 .2 0 | .4 .2 .2 | .4 .4 .2 | .4 .4 .4 | acme
			w.node("n", "", 24, 24)
			w.at("shop/1=n", "mail/1=n", "files/1=n", "mail/2=n", "files/2=n", "shop/2=n",
				"shop/3=", "mail/3=", "files/3=")
		}},
		part{"no guarantee", func(t *testing.T) {
			w := customers(t)
			w.guarantee("globex", 1, 1)
			w.submit(acme, "shop", "1", need(1, 1))
			w.submit(acme, "shop", "2", need(1, 1))
			w.submit(initec, "files", "1", need(0, 0))
			w.submit(initec, "files", "2", need(1, 1))
			w.submit(globex, "mail", "1", need(3, 3))
			w.submit(globex, "mail", "2", need(1, 1))
			w.node("n", "", 5, 5) // shop/1, then mail/1, files/1, files/2
			w.at("shop/1=n", "mail/1=n", "files/1=n", "files/2=n", "shop/2=", "mail/2=")
		}},
		part{"dedicated nodes do not count", func(t *testing.T) {
			w := customers(t)
			w.guarantee("acme", 10, 10)
			w.guarantee("globex", 10, 10)
			w.node("own", "acme", 8, 8)
			w.node("n", "", 1, 1)
			w.submit(acme, "shop", "big", need(8, 8))
			w.submit(globex, "mail", "small", need(1, 1))
			w.at("shop/big=own", "mail/small=n")
			w.submit(globex, "mail", "next", need(1, 1))
			w.submit(acme, "shop", "next", need(1, 1))
			w.node("m", "", 1, 1)
			w.at("shop/next=m", "mail/next=")
		}},
		part{"within a tenant: priority, then age", func(t *testing.T) {
			w := customers(t)
			w.do(oper, berth.AddNamespace{Name: "lab", Tenant: "acme", Quota: lots})
			w.do(oper, berth.AddNamespace{Name: "old", Tenant: "globex", Quota: lots})
			w.submit(acme, "shop", "z", need(1, 1))
			w.submit(globex, "old", "between", need(1, 1))
			w.submit(acme, "lab", "a", need(1, 1))
			w.submit(acme, "lab", "first", need(1, 1, priority(1)))
			w.do(oper, berth.MoveNamespace{Namespace: "old", Tenant: "acme"})
			w.node("n1", "", 1, 1)
			w.at("lab/first=n1", "shop/z=", "old/between=", "lab/a=")
			w.node("n2", "", 1, 1)
			w.at("shop/z=n2", "old/between=", "lab/a=")
			w.node("n3", "", 1, 1)
			w.at("old/between=n3", "lab/a=")
		}},
		part{"eviction does not change the age", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 1, 1)
			w.submit(acme, "shop", "old", need(1, 1))
			w.submit(acme, "shop", "new", need(1, 1))
			w.do(oper, berth.RemoveNode{Name: "n"})
			w.node("n", "", 1, 1)
			w.at("shop/old=n", "shop/new=")
		}},
		part{"which node", func(t *testing.T) {
			w := customers(t)
			w.node("d", "", 5, 5)
			w.node("c", "", 6, 5)
			w.node("b", "", 6, 6)
			w.node("a", "", 6, 6)
			w.node("own", "acme", 2, 2)
			w.submit(acme, "shop", "1", need(1, 1))
			w.submit(acme, "shop", "2", need(2, 2))
			w.submit(acme, "shop", "3", need(1, 1))
			w.submit(globex, "mail", "4", need(1, 1))
			w.submit(globex, "mail", "5", need(1, 1))
			w.at("shop/1=own", "shop/2=a", "shop/3=own", "mail/4=b", "mail/5=c")
		}},
		part{"from the top of the tree", treeOrderFromTheTop},
		part{"own pods, then the smaller share", treeOwnPodsFirstThenTheSmallerShare},
	)
}

func TestContractEvictionWithinATenant(t *testing.T) {
	cases(t,
		part{"only a lower priority", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 2, 2)
			w.submit(acme, "shop", "a", need(2, 2, priority(5)))
			w.submit(acme, "shop", "b", need(2, 2, priority(5)))
			w.at("shop/a=n", "shop/b=")
			w.submit(acme, "shop", "c", need(2, 2, priority(6)))
			w.at("shop/a=", "shop/b=", "shop/c=n")
			w.logged(acme, "shop", "a created", "a placed n", "b created", "c created", "a evicted n by shop/c", "c placed n")
		}},
		part{"the lowest, then the youngest, and no more than needed", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 7, 7)
			w.submit(acme, "shop", "p2", need(1, 1, priority(2)))
			w.submit(acme, "shop", "old", need(2, 2, priority(1)))
			w.submit(acme, "shop", "young", need(1, 1, priority(1)))
			w.submit(acme, "shop", "p0", need(1, 1))
			w.submit(acme, "shop", "p9", need(2, 2, priority(9)))
			w.submit(acme, "shop", "x", need(2, 2, priority(3)))
			w.at("shop/p0=", "shop/young=", "shop/old=n", "shop/p2=n", "shop/p9=n", "shop/x=n")
			// p0 and young are gone; now old alone is enough, and p2 is not touched.
			w.submit(acme, "shop", "y", need(2, 2, priority(3)))
			w.at("shop/old=", "shop/p2=n", "shop/y=n")
		}},
		part{"small ones are spared when a large one has to go", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 6, 6)
			w.submit(acme, "shop", "s1", need(1, 1, priority(1)))
			w.submit(acme, "shop", "s2", need(1, 1, priority(2)))
			w.submit(acme, "shop", "big", need(4, 4, priority(3)))
			w.submit(acme, "shop", "x", need(4, 4, priority(4)))
			w.at("shop/s1=n", "shop/s2=n", "shop/big=", "shop/x=n")
		}},
		part{"the better of the chosen ones is spared", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 6, 6)
			w.submit(acme, "shop", "s1", need(1, 3, priority(1)))
			w.submit(acme, "shop", "s2", need(1, 3, priority(2)))
			w.submit(acme, "shop", "s3", need(4, 0, priority(3)))
			w.submit(acme, "shop", "x", need(4, 3, priority(4)))
			w.at("shop/s1=", "shop/s2=n", "shop/s3=", "shop/x=n")
			w.logged(acme, "shop", "s1 created", "s1 placed n", "s2 created", "s2 placed n", "s3 created", "s3 placed n",
				"x created", "s1 evicted n by shop/x", "s3 evicted n by shop/x", "x placed n")
		}},
		part{"the fewest pods, then the order of 4.5", func(t *testing.T) {
			w := customers(t)
			w.node("a", "", 4, 4)
			w.node("b", "", 4, 4)
			w.node("c", "", 5, 5)
			w.submit(acme, "shop", "a1", need(2, 2, pin("a")))
			w.submit(acme, "shop", "a2", need(2, 2, pin("a")))
			w.submit(acme, "shop", "b1", need(4, 4, pin("b"), priority(3)))
			w.submit(acme, "shop", "c1", need(4, 4, pin("c"), priority(3)))
			w.submit(acme, "shop", "x", need(4, 4, priority(4)))
			w.at("shop/a1=a", "shop/a2=a", "shop/b1=b", "shop/c1=", "shop/x=c")
		}},
		part{"not when some node takes the pod anyway", func(t *testing.T) {
			w := customers(t)
			w.node("own", "acme", 4, 4)
			w.node("n", "", 4, 4)
			w.submit(acme, "shop", "low", need(4, 4))
			w.submit(acme, "shop", "high", need(4, 4, priority(1)))
			w.at("shop/low=own", "shop/high=n")
		}},
		part{"the pod to be near to must stay", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 4, 4)
			w.submit(acme, "shop", "db", need(2, 2, tagged("app", "db")))
			w.submit(acme, "shop", "rest", need(2, 2, priority(1)))
			w.submit(acme, "shop", "x", need(3, 3, priority(2), near("app", "db")))
			w.at("shop/db=n", "shop/rest=n", "shop/x=")
			w.submit(acme, "shop", "y", need(2, 2, priority(2), near("app", "db")))
			w.at("shop/db=n", "shop/rest=n", "shop/y=")
			w.submit(acme, "shop", "db2", need(0, 0, priority(5), tagged("app", "db")))
			w.at("shop/db2=n", "shop/db=", "shop/x=n")
		}},
		part{"a pod to be apart from can go", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 9, 9)
			w.submit(acme, "shop", "keep", need(1, 1))
			w.submit(acme, "shop", "db", need(1, 1, priority(1), tagged("app", "db")))
			w.submit(acme, "shop", "x", need(1, 1, priority(2), apart("app", "db")))
			w.at("shop/keep=n", "shop/db=", "shop/x=n")
			w.submit(acme, "shop", "db3", need(1, 1, priority(3), tagged("app", "db")))
			w.at("shop/keep=n", "shop/x=", "shop/db3=n")
		}},
		part{"those evicted wait for the next call", func(t *testing.T) {
			w := customers(t)
			w.node("a", "", 4, 4)
			w.submit(acme, "shop", "low", need(2, 2))
			w.node("b", "", 3, 3)
			w.submit(acme, "shop", "high", need(4, 4, priority(1)))
			w.at("shop/low=", "shop/high=a")
			w.do(oper, berth.SetNode{Name: "a"})
			w.at("shop/low=b")
		}},
		part{"nothing on a node that stays unsuitable", func(t *testing.T) {
			w := customers(t)
			w.do(oper, berth.AddNode{Name: "n", Capacity: res{CPU: 4, Mem: 4}, Taints: []string{"t"}})
			w.submit(acme, "shop", "low", need(4, 4, tolerate("t")))
			w.submit(acme, "shop", "high", need(4, 4, priority(1)))
			w.submit(acme, "shop", "huge", need(5, 4, priority(1), tolerate("t")))
			w.at("shop/low=n", "shop/high=", "shop/huge=")
		}},
	)
}

func TestContractEvictionAcrossTenants(t *testing.T) {
	cases(t,
		part{"no priority is high enough", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 4, 4)
			w.submit(globex, "mail", "m", need(4, 4, priority(-9)))
			w.submit(acme, "shop", "p", need(1, 1, priority(1<<31-1)))
			w.at("mail/m=n", "shop/p=")
		}},
		part{"no priority is too low", func(t *testing.T) {
			w := customers(t)
			w.guarantee("acme", 2, 2)
			w.node("n", "", 4, 4)
			w.submit(globex, "mail", "m", need(4, 4, priority(1<<31-1)))
			w.submit(acme, "shop", "p", need(2, 2, priority(-1<<31)))
			w.at("mail/m=", "shop/p=n")
		}},
		part{"only within the guarantee, this pod included", func(t *testing.T) {
			w := customers(t)
			w.guarantee("acme", 3, 9)
			w.node("n", "", 6, 6)
			w.submit(acme, "shop", "a", need(2, 1))
			w.submit(globex, "mail", "m", need(4, 4))
			w.submit(acme, "shop", "b", need(2, 1))
			w.at("mail/m=n", "shop/b=")
			w.submit(acme, "shop", "c", need(1, 1))
			w.at("mail/m=", "shop/c=n")
		}},
		part{"only from those above their guarantee", func(t *testing.T) {
			w := customers(t)
			w.guarantee("acme", 4, 4)
			w.guarantee("globex", 2, 2)
			w.node("n", "", 4, 4)
			w.submit(globex, "mail", "1", need(1, 1, priority(3)))
			w.submit(globex, "mail", "2", need(1, 1, priority(2)))
			w.submit(globex, "mail", "3", need(1, 1, priority(1)))
			w.submit(globex, "mail", "4", need(1, 1, priority(1)))
			w.submit(acme, "shop", "big", need(3, 3))
			w.at("mail/1=n", "mail/2=n", "mail/3=n", "mail/4=n", "shop/big=")
			w.submit(acme, "shop", "p", need(1, 1))
			w.at("mail/4=", "mail/3=n", "shop/p=n")
			w.submit(acme, "shop", "q", need(1, 1))
			w.at("mail/3=", "mail/2=n", "mail/1=n", "shop/q=n")
			w.submit(acme, "shop", "r", need(1, 1))
			w.at("mail/2=n", "mail/1=n", "shop/r=")
		}},
		part{"above it in one resource is above it", func(t *testing.T) {
			w := customers(t)
			w.guarantee("acme", 4, 4)
			w.guarantee("globex", 9, 1)
			w.node("n", "", 4, 4)
			w.submit(globex, "mail", "m", need(3, 2))
			w.submit(acme, "shop", "p", need(2, 1))
			w.at("mail/m=", "shop/p=n")
		}},
		part{"use on dedicated nodes does not count", func(t *testing.T) {
			w := customers(t)
			w.guarantee("acme", 2, 2)
			w.guarantee("globex", 2, 2)
			w.node("a", "acme", 9, 9)
			w.node("g", "globex", 9, 9)
			w.submit(acme, "shop", "own", need(9, 9))
			w.submit(globex, "mail", "own", need(9, 9))
			w.node("n", "", 4, 4)
			w.submit(globex, "mail", "m", need(2, 2))
			w.submit(initec, "files", "f", need(2, 2))
			w.submit(acme, "shop", "p", need(2, 2))
			w.at("mail/m=n", "files/f=", "shop/p=n")
		}},
		part{"the largest share gives first, seen anew each time", func(t *testing.T) {
			w := customers(t)
			w.guarantee("acme", 9, 9)
			w.guarantee("globex", 2, 2)
			w.guarantee("initec", 1, 1)
			w.node("n", "", 9, 9)
			w.submit(globex, "mail", "1", need(2, 2, priority(1)))
			w.submit(globex, "mail", "2", need(3, 3))
			w.submit(initec, "files", "1", need(2, 2))
			w.submit(initec, "files", "2", need(2, 2))
			// initec 4, globex 2.5 | files/2 goes: initec 2, globex 2.5 | mail/2 goes.
			w.submit(acme, "shop", "p", need(5, 5))
			w.at("files/2=", "mail/2=", "files/1=n", "mail/1=n", "shop/p=n")
			w.logged(oper, "mail", "1 created", "1 placed n", "2 created", "2 placed n", "2 evicted n by shop/p")
		}},
		part{"others before its own", func(t *testing.T) {
			w := customers(t)
			w.guarantee("acme", 4, 4)
			w.node("n", "", 4, 4)
			w.submit(acme, "shop", "low", need(2, 2))
			w.submit(globex, "mail", "m", need(2, 2, priority(9)))
			w.submit(acme, "shop", "high", need(2, 2, priority(1)))
			w.at("shop/low=n", "mail/m=", "shop/high=n")
		}},
		part{"its own pods may have to go first", func(t *testing.T) {
			w := customers(t)
			w.guarantee("acme", 4, 4)
			w.node("n", "", 6, 6)
			w.submit(acme, "shop", "low", need(2, 2))
			w.submit(globex, "mail", "m", need(4, 4))
			w.submit(acme, "shop", "high", need(4, 4, priority(1)))
			// Without low, acme stays within its guarantee; so low cannot be spared although m would do.
			w.at("shop/low=", "mail/m=", "shop/high=n")
			w.logged(oper, "shop", "low created", "low placed n", "high created", "low evicted n by shop/high", "high placed n")
		}},
		part{"not on other nodes", func(t *testing.T) {
			w := customers(t)
			w.guarantee("acme", 4, 4)
			w.node("a", "", 2, 2)
			w.node("b", "", 2, 2)
			w.submit(globex, "mail", "1", need(2, 2, pin("a")))
			w.submit(globex, "mail", "2", need(2, 2, pin("b")))
			w.cordon("a", true)
			w.submit(acme, "shop", "p", need(2, 2))
			w.at("mail/1=a", "mail/2=", "shop/p=b")
		}},
		part{"Bind evicts nobody", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 2, 2)
			w.node("m", "", 2, 2)
			w.submit(globex, "mail", "1", need(2, 2, pin("n")))
			w.submit(acme, "shop", "p", need(2, 2, priority(5)))
			w.guarantee("acme", 4, 4)
			w.refuse(berth.ErrUnfit, acme, berth.Bind{Namespace: "shop", Name: "p", Node: "n"})
			w.at("mail/1=n", "shop/p=m")
		}},
		part{"entitled where the paths part", treeEntitledWhereThePathsPart},
		part{"victims from the top of the tree", treeVictimsFromTheTop},
	)
}

func TestContractRefusedCallsAndCopies(t *testing.T) {
	cases(t,
		part{"refused calls leave nothing behind", func(t *testing.T) {
			w := customers(t)
			w.guarantee("acme", 2, 2)
			w.node("a", "", 4, 4)
			w.node("b", "", 2, 2)
			w.node("g", "globex", 4, 4)
			w.quota("shop", 6, 6, 4)
			w.submit(acme, "shop", "run", need(3, 3, pin("a")))
			w.submit(acme, "shop", "wait", need(3, 3))
			w.submit(globex, "mail", "x", need(2, 2, pin("b")))
			w.submit(globex, "mail", "y", need(4, 4))
			w.do(acme, berth.SetWorkload{Namespace: "shop", Name: "w", Replicas: 1, Spec: need(1, 1)})
			w.limit("initec", 5, 5, 5)
			before := w.everything()
			for _, c := range []struct {
				want error
				who  caller
				req  berth.Request
			}{
				{berth.ErrQuota, acme, berth.Submit{Namespace: "shop", Name: "new", Spec: need(1, 1)}},
				{berth.ErrExists, acme, berth.Submit{Namespace: "shop", Name: "run", Spec: need(0, 0)}},
				{berth.ErrQuota, acme, berth.Resize{Namespace: "shop", Name: "run", Containers: []res{{CPU: 4, Mem: 3}}}},
				{berth.ErrUnfit, globex, berth.Resize{Namespace: "mail", Name: "x", Containers: []res{{CPU: 3, Mem: 1}}}},
				{berth.ErrUnfit, acme, berth.Bind{Namespace: "shop", Name: "run", Node: "b"}},
				{berth.ErrUnfit, acme, berth.Bind{Namespace: "shop", Name: "wait", Node: "b"}},
				{berth.ErrUnfit, oper, berth.Bind{Namespace: "shop", Name: "run", Node: "g"}},
				{berth.ErrNotFound, acme, berth.Bind{Namespace: "shop", Name: "run", Node: "none"}},
				{berth.ErrQuota, oper, berth.MoveNamespace{Namespace: "shop", Tenant: "initec"}},
				{berth.ErrNotFound, oper, berth.MoveNamespace{Namespace: "shop", Tenant: "none"}},
				{berth.ErrNotFound, oper, berth.SetNode{Name: "a", Tenant: "none"}},
				{berth.ErrExists, oper, berth.AddNode{Name: "a", Tenant: "globex", Capacity: res{CPU: 9, Mem: 9}}},
				{berth.ErrExists, oper, berth.AddNamespace{Name: "shop", Tenant: "globex"}},
				{berth.ErrExists, oper, berth.AddTenant{Name: "acme"}},
				{berth.ErrConflict, oper, berth.Finish{Namespace: "shop", Name: "wait"}},
				{berth.ErrInvalid, acme, berth.SetWorkload{Namespace: "shop", Name: "w", Replicas: 51, Spec: need(1, 1)}},
				{berth.ErrNotFound, acme, berth.Delete{Namespace: "shop", Name: "none"}},
			} {
				w.refuse(c.want, c.who, c.req)
				if after := w.everything(); after != before {
					t.Fatalf("%T%+v was refused and changed\n%s\nto\n%s", c.req, c.req, before, after)
				}
			}
			w.do(acme, berth.Delete{Namespace: "shop", Name: "wait"})
			if uid := w.pod("shop", "w-0").UID; uid != 3 {
				t.Fatalf("UID %d after refused calls, want 3", uid)
			}
		}},
		part{"refused calls and queries do not start the scheduler", func(t *testing.T) {
			w := customers(t)
			w.node("a", "", 4, 4)
			w.node("b", "", 3, 3)
			w.submit(acme, "shop", "low", need(2, 2, pin("a")))
			w.submit(globex, "mail", "x", need(3, 3))
			w.do(acme, berth.Delete{Namespace: "shop", Name: "low"})
			w.submit(acme, "shop", "low", need(2, 2))
			w.do(globex, berth.Delete{Namespace: "mail", Name: "x"})
			w.submit(acme, "shop", "high", need(4, 4, priority(1)))
			w.at("shop/high=a", "shop/low=")
			w.refuse(berth.ErrNotFound, acme, berth.Delete{Namespace: "shop", Name: "none"})
			w.everything()
			w.at("shop/low=")
			w.do(oper, berth.AddTenant{Name: "other"})
			w.at("shop/low=b")
		}},
		part{"what the caller passes in stays its own", func(t *testing.T) {
			w := vault(t)
			w.do(oper, berth.AddNode{Name: "gold", Capacity: res{CPU: 9, Mem: 9}, Labels: tags{"tier": "gold"}, Taints: []string{"gold"}})
			w.quota("shop", 4, 4, 9)
			s := podSpec{
				Labels: tags{"app": "web"}, Selector: tags{"tier": "iron"}, Tolerates: []string{"none"},
				Init: []res{{CPU: 1, Mem: 1}}, Containers: []res{{CPU: 1, Mem: 1}},
				Near: []label{{Key: "app", Value: "db"}}, Apart: []label{{Key: "app", Value: "mail"}},
			}
			more := []res{{CPU: 2, Mem: 2}}
			labels, taints := tags{"tier": "gold"}, []string{"gold"}
			w.submit(acme, "shop", "p", s)
			w.do(acme, berth.SetWorkload{Namespace: "shop", Name: "w", Replicas: 1, Spec: s})
			w.do(acme, berth.Resize{Namespace: "shop", Name: "p", Containers: more})
			w.do(oper, berth.SetNode{Name: "gold", Labels: labels, Taints: taints})
			before := w.everything()
			s.Labels["app"], s.Selector["tier"], s.Tolerates[0] = "db", "gold", "*"
			s.Init[0], s.Containers[0], more[0] = res{CPU: 99}, res{CPU: 99}, res{CPU: 99}
			s.Near[0].Value, s.Apart[0].Value = "web", "none"
			labels["tier"], taints[0] = "iron", "none"
			if after := w.everything(); after != before {
				t.Fatalf("the cluster changed from\n%s\nto\n%s", before, after)
			}
			w.do(acme, berth.Delete{Namespace: "shop", Name: "w-0"})
			if got := w.pod("shop", "w-0").Spec; got.Labels["app"] != "web" || got.Containers[0].CPU != 1 {
				t.Fatalf("the workload uses the changed spec: %+v", got)
			}
		}},
		part{"what the caller gets is its own", func(t *testing.T) {
			w := vault(t)
			w.do(oper, berth.SetNode{Name: "vault", Tenant: "globex", Labels: tags{"disk": "ssd"}, Taints: []string{"t"}})
			w.submit(globex, "mail", "p", need(1, 1, tagged("app", "web"), tolerate("t"), near("a", "b")))
			w.submit(globex, "mail", "q", need(1, 1, tolerate("t")))
			before := w.everything()
			spoil := func(p berth.PodView) {
				if p.Spec.Labels != nil {
					p.Spec.Labels["app"] = "bad"
				}
				p.Spec.Tolerates[0], p.Spec.Containers[0] = "*", res{}
				for i := range p.Spec.Near {
					p.Spec.Near[i] = label{Key: "x"}
				}
			}
			spoil(w.pod("mail", "p"))
			for _, p := range w.do(globex, berth.ListPods{}).([]berth.PodView) {
				spoil(p)
			}
			node := w.do(globex, berth.ListNodes{}).([]berth.NodeView)[0]
			node.Labels["disk"], node.Taints[0], node.Pods[0] = "tape", "u", ref{}
			w.do(globex, berth.ListEvents{Namespace: "mail"}).([]berth.Event)[0].Pod = "bad"
			w.do(globex, berth.Explain{Namespace: "mail", Name: "p"}).([]berth.Verdict)[0].Node = "bad"
			if after := w.everything(); after != before {
				t.Fatalf("the cluster changed from\n%s\nto\n%s", before, after)
			}
		}},
	)
}

var (
	eu = caller{Tenant: "eu"}
	de = caller{Tenant: "de"}
	us = caller{Tenant: "us"}
)

// family adds tenants below acme, each with a namespace of the same name:
// acme covers eu and us, and eu covers de.
func family(t *testing.T) *world {
	w := customers(t)
	for _, pair := range [][2]string{{"eu", "acme"}, {"de", "eu"}, {"us", "acme"}} {
		w.do(oper, berth.AddTenant{Name: pair[0], Parent: pair[1], Limit: lots})
		w.do(oper, berth.AddNamespace{Name: pair[0], Tenant: pair[0], Quota: lots})
	}
	return w
}

func (w *world) reparent(tenant, parent string) {
	w.t.Helper()
	w.do(oper, berth.MoveTenant{Name: tenant, Parent: parent})
}

func treeNodesAreForThoseBelow(t *testing.T) {
	w := family(t)
	w.node("mid", "eu", 9, 9)
	w.node("open", "", 50, 50)
	w.node("top", "acme", 9, 9)
	w.submit(de, "de", "a", need(1, 1))
	w.submit(us, "us", "a", need(1, 1))
	w.submit(us, "us", "b", need(1, 1, pin("mid"), tolerate("*")))
	w.submit(acme, "shop", "b", need(1, 1, pin("mid"), tolerate("*")))
	w.submit(globex, "mail", "b", need(1, 1, pin("top"), tolerate("*")))
	w.at("de/a=mid", "us/a=top", "us/b=", "shop/b=", "mail/b=")
	w.refuse(berth.ErrUnfit, acme, berth.Bind{Namespace: "shop", Name: "b", Node: "mid"})
	w.refuse(berth.ErrUnfit, acme, berth.Bind{Namespace: "us", Name: "a", Node: "mid"})
	w.refuse(berth.ErrNotFound, us, berth.Bind{Namespace: "us", Name: "a", Node: "mid"})
	w.do(de, berth.Bind{Namespace: "de", Name: "a", Node: "top"})
	w.at("de/a=top", "us/a=top")
}

func treeTenantsMove(t *testing.T) {
	w := family(t)
	w.node("mid", "eu", 9, 9)
	w.node("top", "acme", 9, 9)
	w.submit(de, "de", "z", need(1, 1, pin("top")))
	w.submit(eu, "eu", "e", need(1, 1, pin("top")))
	w.submit(de, "de", "a", need(1, 1, pin("top")))
	w.submit(de, "de", "m", need(1, 1, pin("mid")))
	w.submit(us, "us", "u", need(1, 1, pin("top")))
	w.reparent("eu", "globex")
	w.at("de/z=", "eu/e=", "de/a=", "de/m=mid", "us/u=top")
	w.logged(globex, "de", "z created", "z placed", "a created", "a placed", "m created", "m placed mid", "z evicted", "a evicted")
	w.refuse(berth.ErrNotFound, acme, berth.GetPod{Namespace: "de", Name: "m"})
	w.do(globex, berth.GetPod{Namespace: "de", Name: "m"})
	w.reparent("de", "us")
	w.at("de/z=top", "de/a=top", "de/m=", "eu/e=")
	w.reparent("de", "")
	w.at("de/z=", "de/a=", "de/m=", "us/u=top")
	w.reparent("de", "eu")
	w.at("de/m=mid")
	w.reparent("eu", "acme")
	w.at("de/z=top", "de/a=top", "eu/e=top", "de/m=mid")
	w.submit(eu, "eu", "f", need(1, 1, pin("mid")))
	w.give("mid", "de")
	w.at("eu/f=", "de/m=mid")
}

func treeLimitsAtEveryLevel(t *testing.T) {
	w := family(t)
	w.limit("acme", 5, 99, 99)
	w.limit("eu", 4, 99, 99)
	w.submit(de, "de", "a", need(3, 1))
	w.refuse(berth.ErrQuota, de, berth.Submit{Namespace: "de", Name: "b", Spec: need(2, 1)})
	w.refuse(berth.ErrQuota, de, berth.Resize{Namespace: "de", Name: "a", Containers: []res{{CPU: 5, Mem: 1}}})
	w.submit(us, "us", "a", need(2, 1))
	w.refuse(berth.ErrQuota, us, berth.Submit{Namespace: "us", Name: "b", Spec: need(1, 1)})
	w.refuse(berth.ErrQuota, de, berth.Resize{Namespace: "de", Name: "a", Containers: []res{{CPU: 4, Mem: 1}}})
	w.do(us, berth.SetWorkload{Namespace: "us", Name: "w", Replicas: 1, Spec: need(1, 1)})
	w.charged("us", quota(2, 1, 1), quota(2, 1, 1))
	w.charged("de", quota(3, 1, 1), quota(3, 1, 1))
	w.charged("eu", quota(0, 0, 0), quota(3, 1, 1))
	w.charged("shop", quota(0, 0, 0), quota(5, 2, 2))
	w.do(de, berth.Delete{Namespace: "de", Name: "a"})
	w.charged("shop", quota(0, 0, 0), quota(3, 2, 2))
}

func treeMovesRaiseOnlyNewCharges(t *testing.T) {
	w := family(t)
	w.node("n", "", 9, 9)
	w.submit(de, "de", "a", need(3, 2))
	w.limit("acme", 1, 1, 0)
	w.limit("eu", 0, 0, 0)
	w.limit("us", 2, 9, 9)
	w.refuse(berth.ErrQuota, oper, berth.MoveNamespace{Namespace: "de", Tenant: "us"})
	w.refuse(berth.ErrQuota, oper, berth.MoveTenant{Name: "de", Parent: "us"})
	w.limit("us", 3, 9, 9)
	w.do(oper, berth.MoveNamespace{Namespace: "de", Tenant: "us"})
	w.charged("eu", quota(0, 0, 0), quota(0, 0, 0))
	w.charged("us", quota(0, 0, 0), quota(3, 2, 1))
	w.charged("shop", quota(0, 0, 0), quota(3, 2, 1))
	w.shared("eu", 0, 0)
	w.shared("us", 3, 2)
	w.shared("shop", 3, 2)
	w.do(oper, berth.MoveNamespace{Namespace: "de", Tenant: "acme"})
	w.shared("us", 0, 0)
	w.shared("shop", 3, 2)
	w.refuse(berth.ErrQuota, oper, berth.MoveNamespace{Namespace: "de", Tenant: "eu"})
	w.do(oper, berth.MoveNamespace{Namespace: "de", Tenant: "us"})
	w.reparent("us", "acme")
	w.refuse(berth.ErrQuota, oper, berth.MoveTenant{Name: "us", Parent: "eu"})
	w.limit("globex", 9, 9, 0)
	w.refuse(berth.ErrQuota, oper, berth.MoveTenant{Name: "us", Parent: "globex"})
	w.limit("globex", 3, 2, 1)
	w.reparent("us", "globex")
	w.charged("mail", quota(0, 0, 0), quota(3, 2, 1))
	w.charged("shop", quota(0, 0, 0), quota(0, 0, 0))
	w.shared("mail", 3, 2)
	w.shared("shop", 0, 0)
	w.reparent("us", "")
	w.charged("mail", quota(0, 0, 0), quota(0, 0, 0))
	w.shared("us", 3, 2)
}

func treeSharedUseFollowsTheNode(t *testing.T) {
	w := family(t)
	w.node("n", "", 9, 9)
	w.submit(de, "de", "a", need(3, 2))
	w.shared("shop", 3, 2)
	w.give("n", "acme")
	w.at("de/a=n")
	for _, ns := range []string{"de", "eu", "shop"} {
		w.shared(ns, 0, 0)
	}
	w.give("n", "")
	w.do(de, berth.Resize{Namespace: "de", Name: "a", Containers: []res{{CPU: 4, Mem: 1}}})
	for _, ns := range []string{"de", "eu", "shop"} {
		w.shared(ns, 4, 1)
	}
	w.do(oper, berth.RemoveNamespace{Namespace: "de"})
	for _, ns := range []string{"eu", "shop"} {
		w.shared(ns, 0, 0)
		w.charged(ns, quota(0, 0, 0), quota(0, 0, 0))
	}
}

func treeHugeSums(t *testing.T) {
	const half = most/2 + 1
	w := family(t)
	w.submit(globex, "mail", "a", need(half, 0))
	w.submit(de, "de", "a", need(half-1, 0))
	w.refuse(berth.ErrQuota, us, berth.Submit{Namespace: "us", Name: "a", Spec: need(half+1, 0)})
	w.submit(us, "us", "a", need(1, 0))
	w.refuse(berth.ErrQuota, oper, berth.MoveTenant{Name: "globex", Parent: "acme"})
	w.refuse(berth.ErrQuota, oper, berth.MoveTenant{Name: "acme", Parent: "globex"})
	w.reparent("eu", "globex")
	w.charged("mail", quota(half, 0, 1), quota(most, 0, 2))
}

func treeErrors(t *testing.T) {
	w := family(t)
	w.node("n", "", 9, 9)
	w.submit(eu, "eu", "p", need(1, 1))
	for _, who := range []caller{de, us, globex} {
		w.refuse(berth.ErrNotFound, who, berth.GetPod{Namespace: "eu", Name: "p"})
		w.refuse(berth.ErrNotFound, who, berth.Delete{Namespace: "eu", Name: "p"})
		w.refuse(berth.ErrNotFound, who, berth.GetUsage{Namespace: "shop"})
		w.refuse(berth.ErrDenied, who, berth.MoveTenant{Name: "eu"})
	}
	w.refuse(berth.ErrNotFound, eu, berth.ListPods{Namespace: "us"})
	for i, who := range []caller{eu, acme, oper} {
		name := string(rune('a' + i))
		w.submit(who, "eu", name, need(1, 1))
		w.do(who, berth.Delete{Namespace: "eu", Name: name})
	}
	w.refuse(berth.ErrDenied, acme, berth.MoveTenant{Name: "eu"})
	w.refuse(berth.ErrInvalid, de, berth.MoveTenant{Parent: "eu"})
	w.refuse(berth.ErrNotFound, oper, berth.AddTenant{Name: "eu", Parent: "none"})
	w.refuse(berth.ErrExists, oper, berth.AddTenant{Name: "eu", Parent: "globex"})
	w.refuse(berth.ErrNotFound, oper, berth.MoveTenant{Name: "eu", Parent: "none"})
	w.refuse(berth.ErrNotFound, oper, berth.MoveTenant{Name: "none"})
	w.limit("de", 0, 0, 0)
	for _, parent := range []string{"acme", "eu", "de"} {
		w.refuse(berth.ErrConflict, oper, berth.MoveTenant{Name: "acme", Parent: parent})
	}
	w.limit("acme", 0, 0, 0)
	w.reparent("eu", "acme")
}

func treeViews(t *testing.T) {
	w := family(t)
	w.guarantee("us", 4, 4)
	w.node("eus", "eu", 1, 1)
	w.node("des", "de", 1, 1)
	w.node("uss", "us", 1, 1)
	w.node("n", "", 4, 4)
	w.node("top", "acme", 1, 1)
	w.submit(de, "de", "low", need(4, 4))
	w.submit(eu, "eu", "e", need(1, 1, pin("top")))
	w.submit(us, "us", "x", need(4, 4))
	w.at("de/low=", "eu/e=top", "us/x=n")
	names := func(who caller) (out string) {
		for _, n := range w.do(who, berth.ListNodes{}).([]berth.NodeView) {
			out += n.Name + ":"
			for _, p := range n.Pods {
				out += p.Namespace + "/" + p.Name
			}
			out += " "
		}
		return out
	}
	for who, want := range map[caller]string{
		de:     "des: eus: n: top: ",
		eu:     "des: eus: n: top:eu/e ",
		us:     "n:us/x top: uss: ",
		acme:   "des: eus: n:us/x top:eu/e uss: ",
		globex: "n: ",
	} {
		if got := names(who); got != want {
			t.Fatalf("nodes for %q: %q, want %q", who.Tenant, got, want)
		}
	}
	w.explained(de, "de", "low", "des:room", "eus:room", "n:room", "top:room")
	w.explained(acme, "de", "low", "des:room", "eus:room", "n:room", "top:room", "uss:dedicated")
	w.logged(de, "de", "low created", "low placed n", "low evicted n")
	w.logged(eu, "de", "low created", "low placed n", "low evicted n")
	w.logged(acme, "de", "low created", "low placed n", "low evicted n by us/x")
	w.reparent("us", "eu")
	w.logged(de, "de", "low created", "low placed n", "low evicted n")
	w.logged(eu, "de", "low created", "low placed n", "low evicted n by us/x")
	if n := len(w.do(eu, berth.ListPods{}).([]berth.PodView)); n != 3 {
		t.Fatalf("eu sees %d pods, want 3", n)
	}
	w.do(oper, berth.RemoveNode{Name: "n"})
	w.logged(acme, "de", "low created", "low placed", "low evicted by us/x")
	w.logged(oper, "de", "low created", "low placed n", "low evicted n by us/x")
}

func treeAffinityIsNotInherited(t *testing.T) {
	w := family(t)
	w.node("n", "", 9, 9)
	w.submit(eu, "eu", "db", need(1, 1, tagged("app", "db"), apart("app", "web")))
	w.submit(de, "de", "p", need(1, 1, near("app", "db")))
	w.submit(acme, "shop", "p", need(1, 1, near("app", "db")))
	w.submit(de, "de", "web", need(1, 1, tagged("app", "web")))
	w.at("eu/db=n", "de/p=", "shop/p=", "de/web=n")
}

func treeOrderFromTheTop(t *testing.T) {
	w := family(t)
	for name, g := range map[string]int64{"acme": 10, "eu": 10, "de": 1, "us": 10, "globex": 10} {
		w.guarantee(name, g, g)
	}
	w.node("n", "", 5, 5)
	w.submit(de, "de", "0", need(2, 2))
	w.submit(globex, "mail", "0", need(3, 3))
	w.submit(globex, "mail", "1", need(1, 1))
	w.submit(de, "de", "1", need(1, 1))
	w.at("mail/1=", "de/1=")
	w.node("m", "", 1, 1)
	w.at("mail/1=", "de/1=m") // acme 0.2 against globex 0.3, although de alone is at 2
}

func treeOwnPodsFirstThenTheSmallerShare(t *testing.T) {
	w := family(t)
	w.guarantee("acme", 100, 100)
	w.guarantee("eu", 2, 2)
	w.guarantee("us", 1, 1)
	w.node("n", "", 4, 4)
	w.submit(de, "de", "0", need(2, 2))
	w.submit(us, "us", "0", need(2, 2, priority(9)))
	w.submit(us, "us", "x", need(1, 1, priority(9)))
	w.submit(de, "de", "x", need(1, 1))
	w.submit(acme, "shop", "x", need(1, 1, priority(-9)))
	w.at("us/x=", "de/x=", "shop/x=")
	w.node("a", "", 1, 1)
	w.at("us/x=", "de/x=", "shop/x=a")
	w.node("b", "", 1, 1)
	w.at("us/x=", "de/x=b")
}

func treeEntitledWhereThePathsPart(t *testing.T) {
	for _, c := range []struct {
		name             string
		acme, eu, de, us int64
		globex           int64
		running, asks    caller
		ranOn, asksOn    string
		size, ask        int64
		evicted          bool
	}{
		{"the top of the tree is within its guarantee", 4, 0, 0, 0, 0, globex, de, "mail", "de", 4, 4, true},
		{"the top of the tree is not", 2, 4, 4, 0, 0, globex, de, "mail", "de", 4, 4, false},
		{"the other tree is within its guarantee as a whole", 4, 0, 0, 0, 4, de, globex, "de", "mail", 4, 4, false},
		{"the other tree is not", 3, 4, 4, 0, 4, de, globex, "de", "mail", 4, 4, true},
		{"between branches of one tree", 0, 4, 0, 2, 0, us, de, "us", "de", 4, 2, true},
		{"the other branch is within its guarantee", 0, 4, 4, 4, 0, us, de, "us", "de", 4, 2, false},
		{"the own branch is not", 9, 1, 4, 2, 0, us, de, "us", "de", 4, 2, false},
		{"from above", 9, 0, 0, 0, 0, de, acme, "de", "shop", 4, 4, false},
		{"from below", 0, 4, 0, 0, 0, acme, de, "shop", "de", 4, 4, true},
		{"from below, beyond the guarantee", 9, 3, 9, 0, 0, acme, de, "shop", "de", 4, 4, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := family(t)
			w.guarantee("acme", c.acme, c.acme)
			w.guarantee("eu", c.eu, c.eu)
			w.guarantee("de", c.de, c.de)
			w.guarantee("us", c.us, c.us)
			w.guarantee("globex", c.globex, c.globex)
			w.node("n", "", 4, 4)
			w.submit(c.running, c.ranOn, "q", need(c.size, c.size, priority(-5)))
			w.submit(c.asks, c.asksOn, "p", need(c.ask, c.ask, priority(5)))
			if c.evicted {
				w.at(c.ranOn+"/q=", c.asksOn+"/p=n")
			} else {
				w.at(c.ranOn+"/q=n", c.asksOn+"/p=")
			}
		})
	}
}

func treeVictimsFromTheTop(t *testing.T) {
	setup := func(t *testing.T) *world {
		w := family(t)
		w.guarantee("globex", 9, 9)
		w.guarantee("acme", 1, 1)
		w.guarantee("eu", 1, 1)
		w.guarantee("us", 2, 2)
		w.node("n", "", 7, 7)
		w.submit(acme, "shop", "o", need(1, 1, priority(9)))
		w.submit(de, "de", "d", need(3, 3, priority(9)))
		w.submit(us, "us", "u", need(3, 3))
		return w
	}
	// o is chosen first, then eu (3) before us (1.5), so d; then o can be spared.
	w := setup(t)
	w.submit(globex, "mail", "p", need(3, 3))
	w.at("shop/o=n", "de/d=", "us/u=n", "mail/p=n")
	w = setup(t)
	w.submit(globex, "mail", "p", need(4, 4))
	w.at("shop/o=", "de/d=", "us/u=n", "mail/p=n")
	w = setup(t)
	w.submit(globex, "mail", "p", need(1, 1))
	w.at("shop/o=", "de/d=n", "us/u=n", "mail/p=n")
}

func together(name string, replicas int, s podSpec) berth.SetWorkload {
	return berth.SetWorkload{Namespace: "shop", Name: name, Replicas: replicas, Together: true, Spec: s}
}

func togetherAllOrNone(t *testing.T) {
	w := customers(t)
	w.node("a", "", 3, 3)
	w.do(acme, together("w", 2, need(2, 2)))
	w.at("shop/w-0=", "shop/w-1=")
	w.logged(acme, "shop", "w-0 created", "w-1 created")
	w.shared("shop", 0, 0)
	w.submit(acme, "shop", "single", need(3, 3))
	w.at("shop/single=a")
	w.do(acme, berth.Delete{Namespace: "shop", Name: "single"})
	w.do(acme, berth.Bind{Namespace: "shop", Name: "w-1", Node: "a"})
	w.at("shop/w-0=", "shop/w-1=a")
	w.node("b", "", 2, 2)
	w.at("shop/w-0=b", "shop/w-1=a")
}

func togetherUndoesEvictions(t *testing.T) {
	w := customers(t)
	w.guarantee("acme", 9, 9)
	w.node("a", "", 2, 2)
	w.node("b", "", 2, 2)
	w.submit(acme, "shop", "low", need(2, 2, pin("a")))
	w.submit(globex, "mail", "m", need(2, 2, pin("b")))
	w.do(acme, together("w", 3, need(2, 2, priority(1))))
	w.at("shop/low=a", "mail/m=b", "shop/w-0=", "shop/w-1=", "shop/w-2=")
	w.logged(oper, "shop", "low created", "low placed a", "w-0 created", "w-1 created", "w-2 created")
	w.logged(oper, "mail", "m created", "m placed b")
	w.shared("shop", 2, 2)
	w.shared("mail", 2, 2)
	w.node("c", "", 2, 2)
	w.at("shop/low=", "mail/m=", "shop/w-0=c")
	w.logged(oper, "mail", "m created", "m placed b", "m evicted b by shop/w-2")
	w.shared("shop", 6, 6)
}

func togetherOnlyWhenComplete(t *testing.T) {
	w := customers(t)
	w.quota("shop", 99, 99, 2)
	w.node("a", "", 9, 9)
	w.do(acme, together("w", 3, need(1, 1)))
	w.at("shop/w-0=", "shop/w-1=")
	w.quota("shop", 99, 99, 3)
	w.at("shop/w-0=a", "shop/w-1=a", "shop/w-2=a")
	w.quota("shop", 99, 99, 9)
	w.submit(acme, "shop", "v-1", need(1, 1))
	w.do(acme, together("v", 2, need(1, 1)))
	w.at("shop/v-1=a", "shop/v-0=")
	w.do(acme, berth.Delete{Namespace: "shop", Name: "v-1"})
	w.at("shop/v-0=a", "shop/v-1=a")
}

func togetherKeepsItsOwn(t *testing.T) {
	w := customers(t)
	w.node("a", "", 2, 2)
	w.do(acme, together("w", 1, need(2, 2)))
	w.at("shop/w-0=a")
	w.do(acme, together("w", 2, need(2, 2, priority(5))))
	w.at("shop/w-0=a", "shop/w-1=")
	w.submit(acme, "shop", "x", need(2, 2, priority(1)))
	w.at("shop/w-0=", "shop/x=a", "shop/w-1=")
}

func togetherLeavesTheTurnToOthers(t *testing.T) {
	w := customers(t)
	w.do(acme, together("w", 2, need(2, 2, priority(5))))
	w.submit(acme, "shop", "single", need(3, 3))
	w.submit(globex, "mail", "m", need(1, 1))
	w.node("a", "", 3, 3)
	w.at("shop/w-0=", "shop/w-1=", "shop/single=a", "mail/m=")
}
