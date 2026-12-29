package hidden_test

import (
	"testing"

	"berth"
)

// vault has room on a node of globex and none anywhere else.
func vault(t *testing.T) *world {
	w := customers(t)
	w.do(oper, berth.AddNode{
		Name: "vault", Tenant: "globex", Capacity: res{CPU: 8, Mem: 8}, Labels: tags{"disk": "ssd"},
	})
	return w
}

func Test01_DedicatedNodesStayClosed(t *testing.T) {
	closed := func(who caller, s spec) func(*testing.T) {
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
		part{"asked for by label", closed(acme, need(1, 1, func(s *spec) { s.Selector = tags{"disk": "ssd"} }))},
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
			w.submit(globex, "mail", "low", need(8, 8, prio(-5)))
			w.submit(acme, "shop", "high", need(8, 8, prio(1000), tolerate("*")))
			w.at("mail/low=vault", "shop/high=")
		}},
		part{"no way in by following a pod", func(t *testing.T) {
			w := vault(t)
			w.submit(globex, "mail", "db", need(1, 1, tagged("app", "db")))
			w.submit(acme, "shop", "p", need(1, 1, near("app", "db"), tolerate("*")))
			w.at("shop/p=")
		}},
		part{"the same spec from both tenants", func(t *testing.T) {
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

func Test02_NodesAndNamespacesChangeHands(t *testing.T) {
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
			w.submit(acme, "shop", "a", need(2, 2, prio(9)))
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
			w.submit(acme, "shop", "p", need(1, 1, func(s *spec) { s.Selector = tags{"k": "v"} }))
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

func Test07_ErrorsDoNotTellAboutOthers(t *testing.T) {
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
						berth.Submit{Namespace: ns, Name: "p", Spec: spec{}},
						berth.Submit{Namespace: ns, Name: "p", Spec: spec{Init: []res{{CPU: 1}}}},
						berth.Submit{Namespace: ns, Name: "p", Spec: need(-1, 1)},
						berth.Submit{Namespace: ns, Name: "p", Spec: need(1, 1, initial(1, -1))},
						berth.Submit{Namespace: ns, Name: "p", Spec: spec{Containers: []res{{CPU: 5}, {CPU: -4}}}},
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

func Test08_AnswersDoNotTellAboutOthers(t *testing.T) {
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
			w.submit(acme, "lab", "high", need(4, 4, prio(1)))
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
		part{"the spec is shown as it was given", func(t *testing.T) {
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
