package hidden_test

import (
	"fmt"
	"testing"

	"berth"
)

func (w *world) quota(ns string, cpu, mem, pods int64) {
	w.t.Helper()
	w.do(oper, berth.SetQuota{Namespace: ns, Quota: quota(cpu, mem, pods)})
}

func Test03_WhatIsCharged(t *testing.T) {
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
			two := spec{Containers: []res{{CPU: 2, Mem: 1}, {CPU: 3, Mem: 1}}}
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

func Test04_ChargesFollowThePods(t *testing.T) {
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

func Test05_HugeQuantities(t *testing.T) {
	const half = most/2 + 1
	cases(t,
		part{"sums that do not fit", func(t *testing.T) {
			w := customers(t)
			w.quota("shop", 4, 4, 4)
			for _, s := range []spec{
				{Containers: []res{{CPU: half}, {CPU: half}}},
				{Containers: []res{{Mem: most}, {Mem: most}, {Mem: 2}}},
				{Containers: []res{{CPU: most}, {CPU: 1}}, Init: []res{{CPU: 1}}},
				need(most, 0), need(0, most), need(1, 1, initial(most, most)),
			} {
				w.refuse(berth.ErrQuota, acme, berth.Submit{Namespace: "shop", Name: "p", Spec: s})
			}
			w.quota("shop", most, most, most)
			w.refuse(berth.ErrQuota, acme, berth.Submit{Namespace: "shop", Name: "p", Spec: spec{Containers: []res{{CPU: half}, {CPU: half}}}})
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

func Test06_NamesAndNumbers(t *testing.T) {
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
			choose := func(s tags) func(*spec) { return func(p *spec) { p.Selector = s } }
			w.submit(acme, "shop", "1", need(1, 1, tolerate("a", "b"), choose(tags{"k": "v", "x": "y"})))
			w.submit(globex, "mail", "1", need(1, 1, tolerate("a", "b"), choose(tags{"k": "v", "x": "y"})))
			w.at("shop/1=n", "mail/1=n")
			for i, sep := range []string{",", "|", "/", ";", " ", "\x00", ""} {
				for j, s := range []spec{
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

func Test13_Workloads(t *testing.T) {
	set := func(name string, replicas int, s spec) berth.SetWorkload {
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
			w.do(acme, set("u", 2, spec{Containers: []res{{CPU: most}, {CPU: most}}}))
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
