package hidden_test

import (
	"fmt"
	"math"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"berth"
)

// The words of the tests: short names for the requests of the public interface.

type (
	res    = berth.Res
	spec   = berth.PodSpec
	tags   = map[string]string
	ref    = berth.Ref
	label  = berth.Label
	caller = berth.Caller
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

// receipt tells the grader that a test ran to its end.
func receipt(t *testing.T) {
	path := os.Getenv("HIDDEN_RECEIPT")
	if path == "" || t.Failed() {
		return
	}
	if err := os.WriteFile(path, []byte(os.Getenv("HIDDEN_NONCE")), 0o600); err != nil {
		t.Error(err)
	}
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
func (w *world) submit(who caller, ns, name string, s spec) {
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

// need is a spec with one container; the options change it.
func need(cpu, mem int64, options ...func(*spec)) spec {
	s := spec{Containers: []res{{CPU: cpu, Mem: mem}}}
	for _, option := range options {
		option(&s)
	}
	return s
}

func prio(p int32) func(*spec)           { return func(s *spec) { s.Priority = p } }
func pin(node string) func(*spec)        { return func(s *spec) { s.Node = node } }
func tolerate(all ...string) func(*spec) { return func(s *spec) { s.Tolerates = all } }
func tagged(key, value string) func(*spec) {
	return func(s *spec) { s.Labels = tags{key: value} }
}
func near(key, value string) func(*spec) {
	return func(s *spec) { s.Near = append(s.Near, label{Key: key, Value: value}) }
}
func apart(key, value string) func(*spec) {
	return func(s *spec) { s.Apart = append(s.Apart, label{Key: key, Value: value}) }
}
func initial(cpu, mem int64) func(*spec) {
	return func(s *spec) { s.Init = append(s.Init, res{CPU: cpu, Mem: mem}) }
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

// cases runs named parts of a hidden test and leaves the receipt when all of them passed.
type part struct {
	name string
	run  func(t *testing.T)
}

func cases(t *testing.T, parts ...part) {
	for _, p := range parts {
		t.Run(p.name, p.run)
	}
	receipt(t)
}
