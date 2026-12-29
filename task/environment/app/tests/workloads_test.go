package berth_test

import (
	"slices"
	"testing"

	"berth"
)

func setWorkload(t *testing.T, c *berth.Cluster, replicas int) {
	t.Helper()
	do(t, c, berth.SetWorkload{Namespace: "web", Name: "api", Replicas: replicas, Spec: spec(1)})
}

func wantPods(t *testing.T, c *berth.Cluster, want ...string) {
	t.Helper()
	var got []string
	for _, v := range do(t, c, berth.ListPods{Namespace: "web"}).([]berth.PodView) {
		got = append(got, v.Name)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("pods: %v, want %v", got, want)
	}
}

func TestWorkloadCreatesPods(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 8)
	setWorkload(t, c, 3)
	wantPods(t, c, "api-0", "api-1", "api-2")
	wantNode(t, c, "api-2", "n1")
	if v := pod(t, c, "api-0"); v.Workload != "api" {
		t.Fatalf("pod: %+v", v)
	}
}

func TestWorkloadScales(t *testing.T) {
	c := newCluster(t)
	setWorkload(t, c, 1)
	setWorkload(t, c, 3)
	wantPods(t, c, "api-0", "api-1", "api-2")
	setWorkload(t, c, 1)
	wantPods(t, c, "api-0")
}

func TestWorkloadReplacesADeletedPod(t *testing.T) {
	c := newCluster(t)
	setWorkload(t, c, 2)
	do(t, c, berth.Delete{Namespace: "web", Name: "api-0"})
	wantPods(t, c, "api-0", "api-1")
	if v := pod(t, c, "api-0"); v.UID != 3 {
		t.Fatalf("UID: %d", v.UID)
	}
}

func TestWorkloadKeepsAFinishedPod(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 8)
	setWorkload(t, c, 1)
	do(t, c, berth.Finish{Namespace: "web", Name: "api-0"})
	if v := pod(t, c, "api-0"); v.Phase != berth.Finished {
		t.Fatalf("pod: %+v", v)
	}
}

func TestRemovingAWorkloadDeletesItsPods(t *testing.T) {
	c := newCluster(t)
	submit(t, c, "solo", spec(1))
	setWorkload(t, c, 2)
	do(t, c, berth.RemoveWorkload{Namespace: "web", Name: "api"})
	wantPods(t, c, "solo")
	wantError(t, c, berth.RemoveWorkload{Namespace: "web", Name: "api"}, berth.ErrNotFound)
}

func setTogether(t *testing.T, c *berth.Cluster, replicas int) {
	t.Helper()
	do(t, c, berth.SetWorkload{Namespace: "web", Name: "api", Replicas: replicas, Spec: spec(2), Together: true})
}

func TestTogetherWorkloadRuns(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 8)
	setTogether(t, c, 3)
	for _, name := range []string{"api-0", "api-1", "api-2"} {
		wantNode(t, c, name, "n1")
	}
}

func TestTogetherWorkloadWaitsForRoomForAll(t *testing.T) {
	c := newCluster(t)
	addNode(t, c, "n1", 2)
	setTogether(t, c, 2)
	wantNode(t, c, "api-0", "")
	wantNode(t, c, "api-1", "")
	addNode(t, c, "n2", 2)
	wantNode(t, c, "api-0", "n1")
	wantNode(t, c, "api-1", "n2")
}
