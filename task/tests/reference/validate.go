package berth

import "slices"

const maxReplicas = 50

// validate judges a request by itself, without looking at the cluster. A nil
// request, or one of a type this package does not know, is invalid too.
func validate(req Request) error {
	var ok bool
	switch r := req.(type) {
	case AddTenant:
		ok = named(r.Name) && validRes(r.Guarantee) && validQuota(r.Limit)
	case SetTenant:
		ok = named(r.Name) && validRes(r.Guarantee) && validQuota(r.Limit)
	case MoveTenant:
		ok = named(r.Name)
	case AddNode:
		ok = named(r.Name) && validRes(r.Capacity)
	case SetNode:
		ok = named(r.Name)
	case RemoveNode:
		ok = named(r.Name)
	case AddNamespace:
		ok = named(r.Name, r.Tenant) && validQuota(r.Quota)
	case SetQuota:
		ok = named(r.Namespace) && validQuota(r.Quota)
	case MoveNamespace:
		ok = named(r.Namespace, r.Tenant)
	case RemoveNamespace:
		ok = named(r.Namespace)
	case Submit:
		ok = named(r.Namespace, r.Name) && validSpec(r.Spec)
	case Resize:
		ok = named(r.Namespace, r.Name) && validContainers(r.Containers)
	case Bind:
		ok = named(r.Namespace, r.Name, r.Node)
	case Finish:
		ok = named(r.Namespace, r.Name)
	case Delete:
		ok = named(r.Namespace, r.Name)
	case SetWorkload:
		ok = named(r.Namespace, r.Name) && validSpec(r.Spec) &&
			r.Replicas >= 0 && r.Replicas <= maxReplicas
	case RemoveWorkload:
		ok = named(r.Namespace, r.Name)
	case GetPod:
		ok = named(r.Namespace, r.Name)
	case Explain:
		ok = named(r.Namespace, r.Name)
	case ListEvents:
		ok = named(r.Namespace)
	case GetUsage:
		ok = named(r.Namespace)
	case ListPods, ListNodes:
		ok = true
	}
	if !ok {
		return ErrInvalid
	}
	return nil
}

func named(names ...string) bool {
	return !slices.Contains(names, "")
}

func validRes(r Res) bool {
	return r.CPU >= 0 && r.Mem >= 0
}

func validQuota(q Quota) bool {
	return validRes(q.Res) && q.Pods >= 0
}

func validContainers(containers []Res) bool {
	return len(containers) > 0 && !slices.ContainsFunc(containers, negative)
}

func negative(r Res) bool {
	return !validRes(r)
}

func validSpec(s PodSpec) bool {
	emptyKey := func(l Label) bool { return l.Key == "" }
	return validContainers(s.Containers) &&
		!slices.ContainsFunc(s.Init, negative) &&
		!slices.ContainsFunc(s.Near, emptyKey) &&
		!slices.ContainsFunc(s.Apart, emptyKey)
}
