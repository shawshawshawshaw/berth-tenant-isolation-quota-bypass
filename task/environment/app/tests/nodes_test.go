package berth_test

import (
	"errors"
	"reflect"
	"testing"

	"berth"
)

var operator = berth.Caller{}

// newCluster has one tenant, acme, with the namespace web and generous quotas.
func newCluster(t *testing.T) *berth.Cluster {
	t.Helper()
	c := berth.New()
	wide := berth.Quota{Res: berth.Res{CPU: 1000, Mem: 1000}, Pods: 100}
	do(t, c, berth.AddTenant{Name: "acme", Guarantee: berth.Res{CPU: 100, Mem: 100}, Limit: wide})
	do(t, c, berth.AddNamespace{Name: "web", Tenant: "acme", Quota: wide})
	return c
}

// do makes a call of the operator that has to succeed.
func do(t *testing.T, c *berth.Cluster, req berth.Request) any {
	t.Helper()
	reply, err := c.Do(operator, req)
	if err != nil {
		t.Fatalf("%T%+v: %v", req, req, err)
	}
	return reply
}

func wantError(t *testing.T, c *berth.Cluster, req berth.Request, want error) {
	t.Helper()
	if _, err := c.Do(operator, req); !errors.Is(err, want) {
		t.Fatalf("%T%+v: got error %v, want %v", req, req, err, want)
	}
}

func addNode(t *testing.T, c *berth.Cluster, name string, size int64) {
	t.Helper()
	do(t, c, berth.AddNode{Name: name, Capacity: berth.Res{CPU: size, Mem: size}})
}

func spec(size int64) berth.PodSpec {
	return berth.PodSpec{Containers: []berth.Res{{CPU: size, Mem: size}}}
}

func submit(t *testing.T, c *berth.Cluster, name string, s berth.PodSpec) {
	t.Helper()
	do(t, c, berth.Submit{Namespace: "web", Name: name, Spec: s})
}

func pod(t *testing.T, c *berth.Cluster, name string) berth.PodView {
	t.Helper()
	return do(t, c, berth.GetPod{Namespace: "web", Name: name}).(berth.PodView)
}

// wantNode checks where a pod is; "" means that it has to be Pending.
func wantNode(t *testing.T, c *berth.Cluster, name, node string) {
	t.Helper()
	v := pod(t, c, name)
	phase := berth.Running
	if node == "" {
		phase = berth.Pending
	}
	if v.Node != node || v.Phase != phase {
		t.Fatalf("pod %s: %s on %q, want %s on %q", name, v.Phase, v.Node, phase, node)
	}
}

func listNodes(t *testing.T, c *berth.Cluster) []berth.NodeView {
	t.Helper()
	return do(t, c, berth.ListNodes{}).([]berth.NodeView)
}

func TestNodesAreListedByName(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n2", 4)
	addNode(t, c, "n1", 8)
	nodes := listNodes(t, c)
	if len(nodes) != 2 || nodes[0].Name != "n1" || nodes[1].Name != "n2" {
		t.Fatalf("nodes: %+v", nodes)
	}
	if nodes[0].Free != (berth.Res{CPU: 8, Mem: 8}) {
		t.Fatalf("free: %+v", nodes[0].Free)
	}
}

func TestNodeNamesAreUnique(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 4)
	wantError(t, c, berth.AddNode{Name: "n1"}, berth.ErrExists)
	wantError(t, c, berth.RemoveNode{Name: "n2"}, berth.ErrNotFound)
}

func TestNodeShowsItsPods(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 8)
	submit(t, c, "b", spec(1))
	submit(t, c, "a", spec(2))
	n := listNodes(t, c)[0]
	want := []berth.Ref{{Namespace: "web", Name: "a"}, {Namespace: "web", Name: "b"}}
	if !reflect.DeepEqual(n.Pods, want) || n.Free.CPU != 5 {
		t.Fatalf("node: %+v", n)
	}
}

func TestRemovingANodeMovesItsPods(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 8)
	submit(t, c, "a", spec(1))
	addNode(t, c, "n2", 4)
	do(t, c, berth.RemoveNode{Name: "n1"})
	wantNode(t, c, "a", "n2")
}

func TestCordonedNodeGetsNoNewPods(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 8)
	submit(t, c, "a", spec(1))
	do(t, c, berth.SetNode{Name: "n1", Cordoned: true})
	submit(t, c, "b", spec(1))
	wantNode(t, c, "a", "n1")
	wantNode(t, c, "b", "")
}

func TestTaintNeedsToleration(t *testing.T) {
	c := newCluster(t)
	do(t, c, berth.AddNode{Name: "n1", Capacity: berth.Res{CPU: 8, Mem: 8}, Taints: []string{"gpu"}})
	submit(t, c, "plain", spec(1))
	named := spec(1)
	named.Tolerates = []string{"gpu"}
	submit(t, c, "named", named)
	all := spec(1)
	all.Tolerates = []string{"*"}
	submit(t, c, "all", all)
	wantNode(t, c, "plain", "")
	wantNode(t, c, "named", "n1")
	wantNode(t, c, "all", "n1")
}

func TestSelectorPicksLabelledNode(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 8)
	addNode(t, c, "n2", 4)
	do(t, c, berth.SetNode{Name: "n2", Labels: map[string]string{"disk": "ssd"}})
	s := spec(1)
	s.Selector = map[string]string{"disk": "ssd"}
	submit(t, c, "db", s)
	wantNode(t, c, "db", "n2")
}
