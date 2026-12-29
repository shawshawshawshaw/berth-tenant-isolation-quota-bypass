package berth_test

import (
	"testing"

	"berth"
)

func TestReportedSamples(t *testing.T) {
	c := berth.New()
	lots := berth.Quota{Res: berth.Res{CPU: 9, Mem: 9}, Pods: 9}
	for _, r := range []berth.Request{
		berth.AddTenant{Name: "acme", Limit: lots},
		berth.AddTenant{Name: "globex", Limit: lots},
		berth.AddNamespace{Name: "shop", Tenant: "acme", Quota: berth.Quota{Res: berth.Res{CPU: 4, Mem: 4}, Pods: 9}},
		berth.AddNode{Name: "vault", Tenant: "globex", Capacity: berth.Res{CPU: 9, Mem: 9}},
	} {
		if _, err := c.Do(berth.Caller{}, r); err != nil {
			t.Fatal(err)
		}
	}
	acme := berth.Caller{Tenant: "acme"}
	one := []berth.Res{{CPU: 1, Mem: 1}}
	c.Do(acme, berth.Submit{Namespace: "shop", Name: "two", Spec: berth.PodSpec{Containers: one, Tolerates: []string{"*"}}})
	got, err := c.Do(acme, berth.GetPod{Namespace: "shop", Name: "two"})
	if err != nil || got.(berth.PodView).Phase != berth.Pending {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := c.Do(acme, berth.Bind{Namespace: "shop", Name: "two", Node: "vault"}); err != berth.ErrNotFound {
		t.Fatalf("Bind: %v", err)
	}
	big := berth.PodSpec{Containers: one, Init: []berth.Res{{CPU: 8, Mem: 1}}}
	if _, err := c.Do(acme, berth.Submit{Namespace: "shop", Name: "big", Spec: big}); err != berth.ErrQuota {
		t.Fatalf("Submit: %v", err)
	}
}
