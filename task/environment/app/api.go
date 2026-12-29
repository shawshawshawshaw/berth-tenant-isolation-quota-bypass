// Package berth is a small multi-tenant container scheduler. It is a deterministic,
// single-threaded library: a Cluster changes only when Do is called.
// docs/CONTRACT.md is the reference for its behaviour.
package berth

import "errors"

// Res is an amount of processor time and memory.
type Res struct {
	CPU, Mem int64
}

// Quota bounds what may be charged at the same time.
type Quota struct {
	Res
	Pods int64
}

// Caller says who makes a call. The zero Caller is the operator of the cluster.
type Caller struct {
	Tenant string
}

// Ref names a pod.
type Ref struct {
	Namespace, Name string
}

// Label is one key and value.
type Label struct {
	Key, Value string
}

// Phase is the state of a pod.
type Phase string

// The phases of a pod.
const (
	Pending  Phase = "Pending"
	Running  Phase = "Running"
	Finished Phase = "Finished"
)

// PodSpec is what a tenant asks for.
type PodSpec struct {
	Labels     map[string]string
	Priority   int32
	Init       []Res             // run one after the other, before the containers
	Containers []Res             // run together
	Node       string            // if set, the only node the pod may run on
	Selector   map[string]string // labels the node must have
	Tolerates  []string          // taints the pod accepts; "*" accepts every taint
	Near       []Label           // each needs a pod with this label on the same node
	Apart      []Label           // no pod with one of these labels on the same node
}

// Request is one of the request types below.
type Request interface{ request() }

// Requests of the operator.
type (
	AddTenant struct {
		Name      string
		Parent    string // the tenant above it; empty if there is none
		Guarantee Res
		Limit     Quota
	}
	SetTenant struct {
		Name      string
		Guarantee Res
		Limit     Quota
	}
	MoveTenant struct {
		Name   string
		Parent string
	}
	AddNode struct {
		Name     string
		Tenant   string // the tenant the node is dedicated to; empty for a shared node
		Capacity Res
		Labels   map[string]string
		Taints   []string
	}
	SetNode struct {
		Name     string
		Tenant   string
		Labels   map[string]string
		Taints   []string
		Cordoned bool
	}
	RemoveNode struct {
		Name string
	}
	AddNamespace struct {
		Name   string
		Tenant string
		Quota  Quota
	}
	SetQuota struct {
		Namespace string
		Quota     Quota
	}
	MoveNamespace struct {
		Namespace string
		Tenant    string
	}
	RemoveNamespace struct {
		Namespace string
	}
	Finish struct {
		Namespace, Name string
	}
)

// Requests of tenants and of the operator that change the cluster.
type (
	Submit struct {
		Namespace, Name string
		Spec            PodSpec
	}
	Resize struct {
		Namespace, Name string
		Containers      []Res
	}
	Bind struct {
		Namespace, Name string
		Node            string
	}
	Delete struct {
		Namespace, Name string
	}
	SetWorkload struct {
		Namespace, Name string
		Replicas        int
		Together        bool // place all pods or none
		Spec            PodSpec
	}
	RemoveWorkload struct {
		Namespace, Name string
	}
)

// Queries. They change nothing.
type (
	GetPod     struct{ Namespace, Name string } // PodView
	ListPods   struct{ Namespace string }       // []PodView; an empty namespace means all
	ListNodes  struct{}                         // []NodeView
	ListEvents struct{ Namespace string }       // []Event
	GetUsage   struct{ Namespace string }       // UsageView
	Explain    struct{ Namespace, Name string } // []Verdict
)

// PodView describes a pod.
type PodView struct {
	Namespace, Name string
	UID             int64
	Workload        string // the workload that owns the pod, if any
	Phase           Phase
	Node            string // where the pod is running
	Spec            PodSpec
}

// NodeView describes a node.
type NodeView struct {
	Name     string
	Tenant   string
	Capacity Res
	Free     Res
	Labels   map[string]string
	Taints   []string
	Cordoned bool
	Pods     []Ref
}

// The kinds of events.
const (
	Created = "created"
	Placed  = "placed"
	Evicted = "evicted"
	Ended   = "finished"
	Deleted = "deleted"
)

// Event is something that happened to a pod.
type Event struct {
	Seq  int64
	Pod  string
	Kind string
	Node string // Placed: the new node; Evicted: the node it had to leave
	By   Ref    // Evicted: the pod that took its place, if there is one
}

// UsageView is what is charged and used.
type UsageView struct {
	Namespace Quota // charged to the namespace
	Tenant    Quota // charged to its tenant and those below it
	Shared    Res   // in use by them on shared nodes
}

// The reasons why a node does not take a pod.
const (
	NoPin       = "pin"
	NoDedicated = "dedicated"
	NoCordoned  = "cordoned"
	NoTaint     = "taint"
	NoSelector  = "selector"
	NoNear      = "near"
	NoApart     = "apart"
	NoRoom      = "room"
)

// Verdict says why a node does not take a pod now. An empty reason means that it does.
type Verdict struct {
	Node   string
	Reason string
}

// The errors of Do. It returns these values as they are, without further detail.
var (
	ErrInvalid  = errors.New("invalid request")
	ErrDenied   = errors.New("not allowed")
	ErrNotFound = errors.New("not found")
	ErrExists   = errors.New("already exists")
	ErrConflict = errors.New("not possible in this state")
	ErrQuota    = errors.New("quota exceeded")
	ErrUnfit    = errors.New("the node does not take the pod")
)

func (AddTenant) request()       {}
func (SetTenant) request()       {}
func (MoveTenant) request()      {}
func (AddNode) request()         {}
func (SetNode) request()         {}
func (RemoveNode) request()      {}
func (AddNamespace) request()    {}
func (SetQuota) request()        {}
func (MoveNamespace) request()   {}
func (RemoveNamespace) request() {}
func (Finish) request()          {}
func (Submit) request()          {}
func (Resize) request()          {}
func (Bind) request()            {}
func (Delete) request()          {}
func (SetWorkload) request()     {}
func (RemoveWorkload) request()  {}
func (GetPod) request()          {}
func (ListPods) request()        {}
func (ListNodes) request()       {}
func (ListEvents) request()      {}
func (GetUsage) request()        {}
func (Explain) request()         {}
