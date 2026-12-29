package berth_test

import (
	"reflect"
	"testing"

	"berth"
)

func TestSubmittedPodRuns(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 8)
	submit(t, c, "a", spec(2))
	wantNode(t, c, "a", "n1")
	if v := pod(t, c, "a"); v.UID != 1 || v.Spec.Containers[0].CPU != 2 {
		t.Fatalf("pod: %+v", v)
	}
	wantError(t, c, berth.Submit{Namespace: "web", Name: "a", Spec: spec(1)}, berth.ErrExists)
}

func TestPodWaitsForANode(t *testing.T) {
	c := newCluster(t)
	submit(t, c, "a", spec(4))
	wantNode(t, c, "a", "")
	addNode(t, c, "small", 2)
	wantNode(t, c, "a", "")
	addNode(t, c, "big", 4)
	wantNode(t, c, "a", "big")
}

func TestInitContainersCountAsTheLargest(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 10)
	s := berth.PodSpec{
		Init:       []berth.Res{{CPU: 6, Mem: 1}, {CPU: 2, Mem: 2}},
		Containers: []berth.Res{{CPU: 1, Mem: 3}, {CPU: 1, Mem: 4}},
	}
	submit(t, c, "a", s)
	if free := listNodes(t, c)[0].Free; free != (berth.Res{CPU: 4, Mem: 3}) {
		t.Fatalf("free: %+v", free)
	}
}

func TestFinishedPodFreesItsRoom(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 4)
	submit(t, c, "a", spec(4))
	submit(t, c, "b", spec(4))
	wantNode(t, c, "b", "")
	do(t, c, berth.Finish{Namespace: "web", Name: "a"})
	wantNode(t, c, "b", "n1")
	if v := pod(t, c, "a"); v.Phase != berth.Finished || v.Node != "" {
		t.Fatalf("pod: %+v", v)
	}
	wantError(t, c, berth.Finish{Namespace: "web", Name: "a"}, berth.ErrConflict)
}

func TestDeletedPodIsGone(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 4)
	submit(t, c, "a", spec(4))
	do(t, c, berth.Delete{Namespace: "web", Name: "a"})
	wantError(t, c, berth.GetPod{Namespace: "web", Name: "a"}, berth.ErrNotFound)
	if free := listNodes(t, c)[0].Free; free.CPU != 4 {
		t.Fatalf("free: %+v", free)
	}
}

func TestResizeChangesTheUsage(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 8)
	submit(t, c, "a", spec(2))
	do(t, c, berth.Resize{Namespace: "web", Name: "a", Containers: []berth.Res{{CPU: 5, Mem: 6}}})
	u := do(t, c, berth.GetUsage{Namespace: "web"}).(berth.UsageView)
	want := berth.Quota{Res: berth.Res{CPU: 5, Mem: 6}, Pods: 1}
	if u.Namespace != want || u.Tenant != want || u.Shared != want.Res {
		t.Fatalf("usage: %+v", u)
	}
}

func TestResizeNeedsRoomOnTheNode(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 4)
	submit(t, c, "a", spec(2))
	wantError(t, c, berth.Resize{Namespace: "web", Name: "a", Containers: spec(5).Containers}, berth.ErrUnfit)
	wantNode(t, c, "a", "n1")
}

func TestBindMovesAPod(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 8)
	addNode(t, c, "n2", 4)
	submit(t, c, "a", spec(2))
	do(t, c, berth.Bind{Namespace: "web", Name: "a", Node: "n2"})
	wantNode(t, c, "a", "n2")
	addNode(t, c, "tiny", 1)
	wantError(t, c, berth.Bind{Namespace: "web", Name: "a", Node: "tiny"}, berth.ErrUnfit)
}

func TestNamespaceQuota(t *testing.T) {
	c := newCluster(t)
	do(t, c, berth.SetQuota{Namespace: "web", Quota: berth.Quota{Res: berth.Res{CPU: 4, Mem: 4}, Pods: 10}})
	submit(t, c, "a", spec(3))
	wantError(t, c, berth.Submit{Namespace: "web", Name: "b", Spec: spec(2)}, berth.ErrQuota)
	submit(t, c, "b", spec(1))
}

func TestListPodsIsSorted(t *testing.T) {
	c := newCluster(t)
	submit(t, c, "b", spec(1))
	submit(t, c, "a", spec(1))
	pods := do(t, c, berth.ListPods{}).([]berth.PodView)
	if len(pods) != 2 || pods[0].Name != "a" || pods[1].Name != "b" {
		t.Fatalf("pods: %+v", pods)
	}
}

func TestEventsTellTheStoryOfAPod(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 4)
	submit(t, c, "a", spec(1))
	do(t, c, berth.Delete{Namespace: "web", Name: "a"})
	events := do(t, c, berth.ListEvents{Namespace: "web"}).([]berth.Event)
	want := []berth.Event{
		{Seq: 1, Pod: "a", Kind: berth.Created},
		{Seq: 2, Pod: "a", Kind: berth.Placed, Node: "n1"},
		{Seq: 3, Pod: "a", Kind: berth.Deleted},
	}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events: %+v", events)
	}
}
