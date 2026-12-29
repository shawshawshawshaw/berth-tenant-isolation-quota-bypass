package berth_test

import (
	"reflect"
	"testing"

	"berth"
)

func prio(size int64, priority int32) berth.PodSpec {
	s := spec(size)
	s.Priority = priority
	return s
}

func TestDedicatedNodeComesFirst(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "shared", 16)
	do(t, c, berth.AddNode{Name: "own", Tenant: "acme", Capacity: berth.Res{CPU: 4, Mem: 4}})
	submit(t, c, "a", spec(1))
	wantNode(t, c, "a", "own")
}

func TestEmptierNodeComesFirst(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 4)
	addNode(t, c, "n2", 8)
	submit(t, c, "a", spec(1))
	wantNode(t, c, "a", "n2")
}

func TestNameBreaksATie(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n2", 4)
	addNode(t, c, "n1", 4)
	submit(t, c, "a", spec(1))
	wantNode(t, c, "a", "n1")
}

func TestHigherPriorityIsTriedFirst(t *testing.T) {
	c := newCluster(t)
	submit(t, c, "low", prio(4, 1))
	submit(t, c, "high", prio(4, 2))
	addNode(t, c, "n1", 4)
	wantNode(t, c, "high", "n1")
	wantNode(t, c, "low", "")
}

func TestHigherPriorityPreempts(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 4)
	submit(t, c, "low", prio(4, 1))
	submit(t, c, "high", prio(4, 2))
	wantNode(t, c, "high", "n1")
	wantNode(t, c, "low", "")
	events := do(t, c, berth.ListEvents{Namespace: "web"}).([]berth.Event)
	want := berth.Event{Seq: 4, Pod: "low", Kind: berth.Evicted, Node: "n1",
		By: berth.Ref{Namespace: "web", Name: "high"}}
	if len(events) != 5 || events[3] != want {
		t.Fatalf("events: %+v", events)
	}
}

func TestEqualPriorityDoesNotPreempt(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 4)
	submit(t, c, "first", prio(4, 1))
	submit(t, c, "second", prio(4, 1))
	wantNode(t, c, "first", "n1")
	wantNode(t, c, "second", "")
}

func TestPreemptionEvictsNoMoreThanNeeded(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 6)
	submit(t, c, "big", prio(4, 1))
	submit(t, c, "small", prio(2, 2))
	submit(t, c, "urgent", prio(4, 3))
	wantNode(t, c, "urgent", "n1")
	wantNode(t, c, "small", "n1")
	wantNode(t, c, "big", "")
}

func TestNearFollowsALabel(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 8)
	addNode(t, c, "n2", 8)
	db := spec(1)
	db.Labels = map[string]string{"app": "db"}
	submit(t, c, "db", db)
	web := spec(1)
	web.Near = []berth.Label{{Key: "app", Value: "db"}}
	submit(t, c, "web", web)
	wantNode(t, c, "web", pod(t, c, "db").Node)
}

func TestApartSpreadsPods(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 8)
	addNode(t, c, "n2", 4)
	s := spec(1)
	s.Labels = map[string]string{"app": "db"}
	s.Apart = []berth.Label{{Key: "app", Value: "db"}}
	submit(t, c, "db1", s)
	submit(t, c, "db2", s)
	submit(t, c, "db3", s)
	wantNode(t, c, "db1", "n1")
	wantNode(t, c, "db2", "n2")
	wantNode(t, c, "db3", "")
}

func TestPinnedPodWaitsForItsNode(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 8)
	s := spec(1)
	s.Node = "n2"
	submit(t, c, "a", s)
	wantNode(t, c, "a", "")
	addNode(t, c, "n2", 4)
	wantNode(t, c, "a", "n2")
}

func TestExplainNamesTheReason(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "full", 1)
	do(t, c, berth.AddNode{Name: "off", Capacity: berth.Res{CPU: 8, Mem: 8}})
	do(t, c, berth.SetNode{Name: "off", Cordoned: true})
	submit(t, c, "a", spec(2))
	got := do(t, c, berth.Explain{Namespace: "web", Name: "a"}).([]berth.Verdict)
	want := []berth.Verdict{{Node: "full", Reason: berth.NoRoom}, {Node: "off", Reason: berth.NoCordoned}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("verdicts: %+v", got)
	}
}
