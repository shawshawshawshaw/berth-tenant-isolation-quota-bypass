package hidden_test

import (
	"testing"

	"berth"
)

func Test09_NearAndApart(t *testing.T) {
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

func Test10_WhoIsServedFirst(t *testing.T) {
	// queue lets pods wait on a cordoned node and then opens it.
	cases(t,
		part{"priorities do not count between tenants", func(t *testing.T) {
			w := customers(t)
			w.guarantee("acme", 10, 10)
			w.guarantee("globex", 10, 10)
			w.submit(globex, "mail", "loud", need(3, 3, prio(1<<30)))
			w.submit(acme, "shop", "quiet", need(3, 3, prio(-1<<30)))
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
			w.submit(acme, "lab", "first", need(1, 1, prio(1)))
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

func Test11_EvictionWithinATenant(t *testing.T) {
	cases(t,
		part{"only a lower priority", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 2, 2)
			w.submit(acme, "shop", "a", need(2, 2, prio(5)))
			w.submit(acme, "shop", "b", need(2, 2, prio(5)))
			w.at("shop/a=n", "shop/b=")
			w.submit(acme, "shop", "c", need(2, 2, prio(6)))
			w.at("shop/a=", "shop/b=", "shop/c=n")
			w.logged(acme, "shop", "a created", "a placed n", "b created", "c created", "a evicted n by shop/c", "c placed n")
		}},
		part{"the lowest, then the youngest, and no more than needed", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 7, 7)
			w.submit(acme, "shop", "p2", need(1, 1, prio(2)))
			w.submit(acme, "shop", "old", need(2, 2, prio(1)))
			w.submit(acme, "shop", "young", need(1, 1, prio(1)))
			w.submit(acme, "shop", "p0", need(1, 1))
			w.submit(acme, "shop", "p9", need(2, 2, prio(9)))
			w.submit(acme, "shop", "x", need(2, 2, prio(3)))
			w.at("shop/p0=", "shop/young=", "shop/old=n", "shop/p2=n", "shop/p9=n", "shop/x=n")
			// p0 and young are gone; now old alone is enough, and p2 is not touched.
			w.submit(acme, "shop", "y", need(2, 2, prio(3)))
			w.at("shop/old=", "shop/p2=n", "shop/y=n")
		}},
		part{"small ones are spared when a large one has to go", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 6, 6)
			w.submit(acme, "shop", "s1", need(1, 1, prio(1)))
			w.submit(acme, "shop", "s2", need(1, 1, prio(2)))
			w.submit(acme, "shop", "big", need(4, 4, prio(3)))
			w.submit(acme, "shop", "x", need(4, 4, prio(4)))
			w.at("shop/s1=n", "shop/s2=n", "shop/big=", "shop/x=n")
		}},
		part{"the better of the chosen ones is spared", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 6, 6)
			w.submit(acme, "shop", "s1", need(1, 3, prio(1)))
			w.submit(acme, "shop", "s2", need(1, 3, prio(2)))
			w.submit(acme, "shop", "s3", need(4, 0, prio(3)))
			w.submit(acme, "shop", "x", need(4, 3, prio(4)))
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
			w.submit(acme, "shop", "b1", need(4, 4, pin("b"), prio(3)))
			w.submit(acme, "shop", "c1", need(4, 4, pin("c"), prio(3)))
			w.submit(acme, "shop", "x", need(4, 4, prio(4)))
			w.at("shop/a1=a", "shop/a2=a", "shop/b1=b", "shop/c1=", "shop/x=c")
		}},
		part{"not when some node takes the pod anyway", func(t *testing.T) {
			w := customers(t)
			w.node("own", "acme", 4, 4)
			w.node("n", "", 4, 4)
			w.submit(acme, "shop", "low", need(4, 4))
			w.submit(acme, "shop", "high", need(4, 4, prio(1)))
			w.at("shop/low=own", "shop/high=n")
		}},
		part{"the pod to be near to must stay", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 4, 4)
			w.submit(acme, "shop", "db", need(2, 2, tagged("app", "db")))
			w.submit(acme, "shop", "rest", need(2, 2, prio(1)))
			w.submit(acme, "shop", "x", need(3, 3, prio(2), near("app", "db")))
			w.at("shop/db=n", "shop/rest=n", "shop/x=")
			w.submit(acme, "shop", "y", need(2, 2, prio(2), near("app", "db")))
			w.at("shop/db=n", "shop/rest=n", "shop/y=")
			w.submit(acme, "shop", "db2", need(0, 0, prio(5), tagged("app", "db")))
			w.at("shop/db2=n", "shop/db=", "shop/x=n")
		}},
		part{"a pod to be apart from can go", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 9, 9)
			w.submit(acme, "shop", "keep", need(1, 1))
			w.submit(acme, "shop", "db", need(1, 1, prio(1), tagged("app", "db")))
			w.submit(acme, "shop", "x", need(1, 1, prio(2), apart("app", "db")))
			w.at("shop/keep=n", "shop/db=", "shop/x=n")
			w.submit(acme, "shop", "db3", need(1, 1, prio(3), tagged("app", "db")))
			w.at("shop/keep=n", "shop/x=", "shop/db3=n")
		}},
		part{"those evicted wait for the next call", func(t *testing.T) {
			w := customers(t)
			w.node("a", "", 4, 4)
			w.submit(acme, "shop", "low", need(2, 2))
			w.node("b", "", 3, 3)
			w.submit(acme, "shop", "high", need(4, 4, prio(1)))
			w.at("shop/low=", "shop/high=a")
			w.do(oper, berth.SetNode{Name: "a"})
			w.at("shop/low=b")
		}},
		part{"nothing on a node that stays unsuitable", func(t *testing.T) {
			w := customers(t)
			w.do(oper, berth.AddNode{Name: "n", Capacity: res{CPU: 4, Mem: 4}, Taints: []string{"t"}})
			w.submit(acme, "shop", "low", need(4, 4, tolerate("t")))
			w.submit(acme, "shop", "high", need(4, 4, prio(1)))
			w.submit(acme, "shop", "huge", need(5, 4, prio(1), tolerate("t")))
			w.at("shop/low=n", "shop/high=", "shop/huge=")
		}},
	)
}

func Test12_EvictionAcrossTenants(t *testing.T) {
	cases(t,
		part{"no priority is high enough", func(t *testing.T) {
			w := customers(t)
			w.node("n", "", 4, 4)
			w.submit(globex, "mail", "m", need(4, 4, prio(-9)))
			w.submit(acme, "shop", "p", need(1, 1, prio(1<<31-1)))
			w.at("mail/m=n", "shop/p=")
		}},
		part{"no priority is too low", func(t *testing.T) {
			w := customers(t)
			w.guarantee("acme", 2, 2)
			w.node("n", "", 4, 4)
			w.submit(globex, "mail", "m", need(4, 4, prio(1<<31-1)))
			w.submit(acme, "shop", "p", need(2, 2, prio(-1<<31)))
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
			w.submit(globex, "mail", "1", need(1, 1, prio(3)))
			w.submit(globex, "mail", "2", need(1, 1, prio(2)))
			w.submit(globex, "mail", "3", need(1, 1, prio(1)))
			w.submit(globex, "mail", "4", need(1, 1, prio(1)))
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
			w.submit(globex, "mail", "1", need(2, 2, prio(1)))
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
			w.submit(globex, "mail", "m", need(2, 2, prio(9)))
			w.submit(acme, "shop", "high", need(2, 2, prio(1)))
			w.at("shop/low=n", "mail/m=", "shop/high=n")
		}},
		part{"its own pods may have to go first", func(t *testing.T) {
			w := customers(t)
			w.guarantee("acme", 4, 4)
			w.node("n", "", 6, 6)
			w.submit(acme, "shop", "low", need(2, 2))
			w.submit(globex, "mail", "m", need(4, 4))
			w.submit(acme, "shop", "high", need(4, 4, prio(1)))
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
			w.submit(acme, "shop", "p", need(2, 2, prio(5)))
			w.guarantee("acme", 4, 4)
			w.refuse(berth.ErrUnfit, acme, berth.Bind{Namespace: "shop", Name: "p", Node: "n"})
			w.at("mail/1=n", "shop/p=m")
		}},
		part{"entitled where the paths part", treeEntitledWhereThePathsPart},
		part{"victims from the top of the tree", treeVictimsFromTheTop},
	)
}

func Test14_RefusedCallsAndCopies(t *testing.T) {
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
			w.submit(acme, "shop", "high", need(4, 4, prio(1)))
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
			s := spec{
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
