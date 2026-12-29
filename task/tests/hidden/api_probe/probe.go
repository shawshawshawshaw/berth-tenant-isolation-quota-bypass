// Package apiprobe compiles only if the public interface of berth is unchanged.
package apiprobe

import (
	"io"

	"berth"
)

var (
	_ func() *berth.Cluster                                          = berth.New
	_ func(*berth.Cluster, berth.Caller, berth.Request) (any, error) = (*berth.Cluster).Do
	_ func(io.Reader, io.Writer) error                               = berth.RunScript
	_                                                                = []berth.Request{
		berth.AddTenant{}, berth.SetTenant{}, berth.AddNode{}, berth.SetNode{}, berth.RemoveNode{},
		berth.AddNamespace{}, berth.SetQuota{}, berth.MoveNamespace{}, berth.RemoveNamespace{}, berth.Finish{},
		berth.Submit{}, berth.Resize{}, berth.Bind{}, berth.Delete{}, berth.SetWorkload{}, berth.RemoveWorkload{},
		berth.GetPod{}, berth.ListPods{}, berth.ListNodes{}, berth.ListEvents{}, berth.GetUsage{}, berth.Explain{},
	}
	_ = berth.PodView{
		Namespace: "", Name: "", UID: int64(0), Workload: "", Phase: berth.Pending, Node: "", Spec: berth.PodSpec{},
	}
	_ = berth.NodeView{
		Name: "", Tenant: "", Capacity: berth.Res{}, Free: berth.Res{}, Labels: map[string]string{},
		Taints: []string{}, Cordoned: false, Pods: []berth.Ref{},
	}
	_ = berth.Event{Seq: int64(0), Pod: "", Kind: berth.Created, Node: "", By: berth.Ref{}}
	_ = berth.UsageView{Namespace: berth.Quota{}, Tenant: berth.Quota{}, Shared: berth.Res{}}
	_ = berth.Verdict{Node: "", Reason: berth.NoPin}
)
