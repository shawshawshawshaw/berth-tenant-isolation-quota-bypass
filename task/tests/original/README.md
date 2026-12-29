# berth

A small multi-tenant container scheduler: a deterministic, single-threaded Go
library with no dependencies. Tenants get namespaces, quotas and guarantees;
pods are placed on shared or dedicated nodes, with affinity, preemption and
workloads. `docs/CONTRACT.md` describes what every call does, `api.go` holds the
types.

A tenant can have a parent that resells the cluster to it, and the parent's
limit, guarantee, dedicated nodes and view cover all the tenants below it. A
workload with `Together` has its pods placed by the scheduler all at once or not
at all.

## Layout

| File | Content |
|---|---|
| `api.go` | requests, views and errors |
| `cluster.go`, `validate.go`, `clone.go` | dispatch, checks, copies |
| `tree.go` | parents of tenants and the walk from the roots down |
| `tenants.go`, `namespaces.go`, `nodes.go`, `pods.go`, `workloads.go` | the calls, by what they act on |
| `quota.go` | requests, charges and running totals |
| `filter.go`, `affinity.go`, `cache.go`, `score.go` | which node takes a pod, and which is best |
| `scheduler.go`, `queue.go`, `share.go`, `preempt.go` | the scheduling pass |
| `together.go` | workloads placed all or none, and taking an attempt back |
| `events.go`, `views.go` | history, queries and what a tenant may see |
| `script.go`, `cmd/berth` | running calls from a file |
| `tests/` | tests of the public interface |

## Scripts

A script has one call per line; `as` names the tenant that calls, and leaving it
out means the operator. Lines starting with `#` are comments.

```
{"do":"AddTenant","args":{"Name":"acme","Limit":{"CPU":8,"Mem":8,"Pods":8}}}
{"do":"AddNamespace","args":{"Name":"web","Tenant":"acme","Quota":{"CPU":8,"Mem":8,"Pods":8}}}
{"do":"AddNode","args":{"Name":"n1","Capacity":{"CPU":4,"Mem":4}}}
{"as":"acme","do":"Submit","args":{"Namespace":"web","Name":"a","Spec":{"Containers":[{"CPU":1,"Mem":1}]}}}
{"as":"acme","do":"ListPods"}
```

```
go run ./cmd/berth run FILE
```

## Tests

```
go test ./...
```
