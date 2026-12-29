package hidden_test

import (
	"testing"

	"berth"
)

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
	w.submit(us, "us", "0", need(2, 2, prio(9)))
	w.submit(us, "us", "x", need(1, 1, prio(9)))
	w.submit(de, "de", "x", need(1, 1))
	w.submit(acme, "shop", "x", need(1, 1, prio(-9)))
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
			w.submit(c.running, c.ranOn, "q", need(c.size, c.size, prio(-5)))
			w.submit(c.asks, c.asksOn, "p", need(c.ask, c.ask, prio(5)))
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
		w.submit(acme, "shop", "o", need(1, 1, prio(9)))
		w.submit(de, "de", "d", need(3, 3, prio(9)))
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

func together(name string, replicas int, s spec) berth.SetWorkload {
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
	w.do(acme, together("w", 3, need(2, 2, prio(1))))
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
	w.do(acme, together("w", 2, need(2, 2, prio(5))))
	w.at("shop/w-0=a", "shop/w-1=")
	w.submit(acme, "shop", "x", need(2, 2, prio(1)))
	w.at("shop/w-0=", "shop/x=a", "shop/w-1=")
}

func togetherLeavesTheTurnToOthers(t *testing.T) {
	w := customers(t)
	w.do(acme, together("w", 2, need(2, 2, prio(5))))
	w.submit(acme, "shop", "single", need(3, 3))
	w.submit(globex, "mail", "m", need(1, 1))
	w.node("a", "", 3, 3)
	w.at("shop/w-0=", "shop/w-1=", "shop/single=a", "mail/m=")
}
