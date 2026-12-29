package berth_test

import (
	"testing"

	"berth"
)

// addTeam puts the tenant team, with the namespace lab, below acme.
func addTeam(t *testing.T, c *berth.Cluster) {
	t.Helper()
	wide := berth.Quota{Res: berth.Res{CPU: 1000, Mem: 1000}, Pods: 100}
	do(t, c, berth.AddTenant{Name: "team", Parent: "acme", Limit: wide})
	do(t, c, berth.AddNamespace{Name: "lab", Tenant: "team", Quota: wide})
}

func TestParentIsChargedForItsChild(t *testing.T) {
	c := newCluster(t)
	addTeam(t, c)
	addNode(t, c, "n1", 8)
	submit(t, c, "a", spec(1))
	do(t, c, berth.Submit{Namespace: "lab", Name: "b", Spec: spec(2)})
	u := do(t, c, berth.GetUsage{Namespace: "web"}).(berth.UsageView)
	if u.Namespace.Pods != 1 || u.Tenant.Pods != 2 || u.Shared.CPU != 3 {
		t.Fatalf("usage: %+v", u)
	}
}

func TestParentSeesThePodsBelow(t *testing.T) {
	c := newCluster(t)
	addTeam(t, c)
	do(t, c, berth.Submit{Namespace: "lab", Name: "b", Spec: spec(1)})
	reply, err := c.Do(berth.Caller{Tenant: "acme"}, berth.ListPods{})
	if pods, ok := reply.([]berth.PodView); err != nil || !ok || len(pods) != 1 || pods[0].Namespace != "lab" {
		t.Fatalf("pods: %+v, %v", reply, err)
	}
}

func TestChildRunsOnItsParentsNode(t *testing.T) {
	c := newCluster(t)
	addTeam(t, c)
	do(t, c, berth.AddNode{Name: "own", Tenant: "acme", Capacity: berth.Res{CPU: 4, Mem: 4}})
	do(t, c, berth.Submit{Namespace: "lab", Name: "b", Spec: spec(1)})
	v := do(t, c, berth.GetPod{Namespace: "lab", Name: "b"}).(berth.PodView)
	if v.Node != "own" {
		t.Fatalf("pod: %+v", v)
	}
}
