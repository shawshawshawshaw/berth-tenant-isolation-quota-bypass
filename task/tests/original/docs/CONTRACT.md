# The contract of berth

`Cluster.Do(caller, request)` is the only way to change or read a cluster. This document says what every call does. The types are in `api.go`.

## 1. Words

- **Tenant**: a customer. Tenants do not trust each other, and the cluster does not trust them. A tenant can have a **parent**, the tenant that resells the cluster to it. The parent, the parent of the parent and so on are **above** it, and it is **below** them. A tenant **covers** itself and all tenants below it.
- **Operator**: the zero `Caller`. Every other `Caller` is the tenant it names.
- **Namespace**: belongs to exactly one tenant at a time. A pod or workload **belongs to** the tenant that its namespace belongs to at that moment, and to no other one, whoever made the call that created it.
- **Dedicated node**: a node with a `Tenant`. It is there only for pods of the tenants which that tenant covers. A node without one is a **shared node**.
- **Request of a pod**: what it needs, separately for CPU and memory: the sum over `Containers`, or the largest entry of `Init` if that is more.
- **Charge**: the requests, and the number, of the pods that are Pending or Running. Finished pods are not charged. There is a charge for each namespace and one for each tenant: that of all pods of the tenants it covers.
- **Shared use** of a tenant: the sum of the requests of all pods of the tenants it covers that are Running on shared nodes.
- **Share** of a tenant: its shared use divided by its `Guarantee`, for CPU or memory, whichever is larger. If the guarantee is 0, the quotient is 0 when nothing is used and infinite otherwise; all infinite shares are equal.
- **Older**: created earlier, over the whole cluster. Being evicted or moved does not change the age of a pod.
- **Evicted**: the pod leaves its node and is Pending again. It is still charged.
- **Visible**: everything is visible to the operator. To a tenant, only this is visible: the namespaces of the tenants it covers, with their pods, workloads and events; the nodes dedicated to a tenant it covers or to one above it; the shared nodes.

Names are arbitrary non-empty strings. Namespaces with different names are different, and so are pods with different namespaces or different names. Everything sorted by name is sorted by the bytes of the name.

Quantities are any `int64` from 0 up. All results are as if computed with unlimited precision.

## 2. Every call

2.1 A call either succeeds or returns one of the errors in `api.go`. A call that returns an error has changed nothing: every later call answers as if it had not been made.

2.2 If several errors apply, the first of this list is returned:

1. `ErrInvalid`: the request is malformed in itself, whatever the state of the cluster: an empty name (of a tenant, namespace, pod, workload or node, where one is required), a negative quantity, a `PodSpec` or `Resize` without containers, a label with an empty key in `Near` or `Apart`, `Replicas` below 0 or above 50. `AddTenant.Parent`, `MoveTenant.Parent`, `AddNode.Tenant`, `SetNode.Tenant`, `PodSpec.Node` and `ListPods.Namespace` may be empty.
2. `ErrDenied`: a tenant makes a request that is reserved for the operator (see `api.go`), or the caller names a tenant that does not exist.
3. `ErrNotFound`: something named by the request does not exist. `PodSpec.Node` does not count: it may name a node that does not exist (yet).
4. `ErrExists`: the thing to be added exists already.
5. `ErrConflict`: see the call.
6. `ErrQuota`: see section 3.
7. `ErrUnfit`: see the call.

2.3 To a tenant, what is not visible does not exist. Every answer it gets, error or not, is the one it would get if those things were not there, with one exception: pods of other tenants still take room on the nodes visible to it, and still count for the charges, the shared use and the shares of other tenants, also of those above it. What follows from that under sections 3 to 6 for its own calls and pods is no secret. An answer to a tenant contains a name of a node, namespace or pod only if something visible to it has that name at the time of the answer; otherwise the field is empty (`""`, or a zero `Ref`). Two things are always shown: the `Spec` of a pod as it was given, and the `Pod` of an event. The operator always sees the names that were recorded.

2.4 The cluster keeps no reference to maps or slices of the caller, and hands out none of its own.

2.5 After every successful call that is not a query, before `Do` returns, workloads are brought up to date (section 6) and then the scheduler makes one pass (section 5).

## 3. Quotas

3.1 `Submit`, `Resize`, `MoveNamespace` and `MoveTenant` are refused with `ErrQuota` if, for CPU, memory or the number of pods, they would raise a charge and the raised charge would exceed what applies to it: the `Quota` of the namespace for the charge of the namespace, the `Limit` of a tenant for the charge of that tenant. A charge that the call does not raise is no reason to refuse it, even if it is too high already.

3.2 `SetQuota` and `SetTenant` may go below what is charged. Nothing is evicted because of that.

## 4. Where a pod may run

4.1 A node **takes** a pod if none of these reasons applies. They are checked in this order:

| Reason | Applies if |
|---|---|
| `pin` | the pod has a `Node` and this is another one |
| `dedicated` | the node is dedicated to a tenant that does not cover the tenant of the pod |
| `cordoned` | the node is cordoned |
| `taint` | the node has a taint that the pod does not tolerate |
| `selector` | a label of `Selector` is missing from the node or has another value |
| `near` | for some label in `Near`, no other pod with that label is Running there (different labels may be found on different pods) |
| `apart` | another pod Running there has a label in this pod's `Apart`, or the other way round |
| `room` | the free CPU or memory of the node is less than the pod requests |

4.2 `near` and `apart` only ever look at pods that belong to the same tenant as this pod. Pods of other tenants neither help nor hinder.

4.3 No pod is ever Running on a node dedicated to a tenant that does not cover the tenant of the pod, no matter who asked for what in which order. If a node, a namespace or a tenant changes hands, the pods for which this is no longer true are evicted by that call, the oldest first.

4.4 The other rows of the table matter only at the moment a pod is placed. A pod that is Running stays when they change later.

4.5 If a pod could go to several nodes, this order decides: dedicated nodes before shared nodes; then more free CPU; then more free memory; then the name that sorts first.

## 5. The scheduler

5.1 In a pass, every pod that is Pending when the pass begins is tried once. A pod that is evicted during the pass is not tried again in that pass.

5.2 The next pod to be tried is chosen anew each time, from the top down. Begin with the tenants that have no parent. Of those that cover a tenant with pods still to be tried, take the one with the smallest share at that moment, and among equals the one whose name sorts first. If it has such pods itself, the next one is the one with the highest priority, and among equals the oldest; if not, go on in the same way with the tenants directly below it.

5.3 A priority means something only in comparison with other pods of the same tenant.

5.4 If some node takes the pod, it is placed there. Otherwise the scheduler looks for a node that takes the pod once other pods have been evicted from it. **P may evict Q**, given the pods already chosen to go (which count as gone in all of the following), if

- Q belongs to the same tenant as P and has a lower priority; or
- Q belongs to another tenant, the node is a shared one, and P is entitled to the place. Let A be the highest tenant that covers P's tenant but not Q's, and B the highest one that covers Q's tenant but not P's. P is entitled if the shared use of A including P would not exceed A's guarantee in CPU nor in memory, and the shared use of B does exceed B's guarantee in CPU or in memory. If there is no A, because P's tenant is above Q's, P is not entitled. If there is no B, because Q's tenant is above P's, only the condition on A counts.

5.5 For one node, the pods to go are chosen like this. While the node does not take P, choose one more pod Running there that P may evict. If some of these belong to other tenants than P, choose among them from the top down as in 5.2, but by the largest share instead of the smallest, and in the end the one with the lowest priority, among equals the youngest. Only if there is none, choose in the same way (lowest priority, then youngest) among those of P's own tenant. If there is nothing left to choose, the node is out of the question. Once the node takes P, go through the chosen pods again, the last one chosen first, and spare each one that can be spared: the node must still take P, and P must still be allowed to evict each of the remaining ones, in the order in which they were chosen.

5.6 If this works for several nodes, take the one with the fewest pods to go; among equals, 4.5 decides with the room that is free before anything is evicted. The pods to go are evicted in the order in which they were chosen, then P is placed.

## 6. Workloads

6.1 A workload keeps pods named `<workload>-0` to `<workload>-<Replicas-1>` in its namespace and owns the pods it creates. For each such name for which there is no pod in the namespace, it creates one with its `Spec`. This is subject to everything that would apply to a `Submit` by the tenant: if that would be refused, the pod is not created now, but this is tried again after every later call.

6.2 Workloads are brought up to date in the order of the names of the namespaces, then of the workloads, then of the numbers.

6.3 `SetWorkload` creates a workload or replaces it. Pods it already owns keep their spec. Pods it owns with a number of `Replicas` or more are deleted, the lowest number first; `RemoveWorkload` deletes all pods the workload owns, in the same order. Pods it does not own are never touched. A finished pod still exists.

6.4 The pods of a workload with `Together` are placed by the scheduler together or not at all:

- As long as it does not own all the pods named in 6.1, the scheduler places none of them.
- When one of its pods is the next to be tried, all its pods that are still to be tried are tried one after the other, the lowest number first, each as in 5.4 to 5.6 and with the ones before it in their places. If one of them finds no place, everything that was done for them in this pass is undone: it is as if none of them had been tried, except that their turn in this pass is over.
- They never evict pods of their own workload.
- `Bind` and evictions still concern single pods. Pods that are Running already do not have to move for the others.

## 7. The calls

Queries reply with the types named in `api.go`. The reply of every other call, and of a call that fails, is `nil`.

- `AddTenant`, `SetTenant`, `MoveTenant`: `SetTenant` replaces guarantee and limit. `MoveTenant` gives a tenant, with everything below it, another parent, or none if `Parent` is empty. `ErrConflict` if the tenant covers the new parent. If that is its parent already, nothing is moved.
- `AddNode`, `SetNode`, `RemoveNode`: a new node is not cordoned. `SetNode` replaces everything but the capacity. The pods on a removed node are evicted, the oldest first.
- `AddNamespace`, `SetQuota`. `MoveNamespace` gives the namespace, with everything in it, to another tenant. Its quota stays. If it belongs to that tenant already, nothing is moved.
- `RemoveNamespace` removes the namespace and everything in it. A later namespace of the same name has nothing to do with it.
- `Submit` creates a pod. The n-th pod created in a namespace has `UID` n.
- `Resize` replaces the `Containers` of a pod. `ErrConflict` if it is finished. `ErrUnfit` if it is Running and its node has not enough room for the change. It stays where it is.
- `Bind` places a pod on the given node, if the node takes it; otherwise `ErrUnfit`. Nothing is evicted for it. A Running pod moves there; whether the node takes it is judged as if it was not Running anywhere. `ErrConflict` if it is finished.
- `Finish`: a Running pod has ended and leaves its node; otherwise `ErrConflict`.
- `Delete` removes a pod in any phase.
- `GetPod`, `ListPods` (sorted by namespace, then name). `PodView.Node` is empty unless the pod is Running.
- `ListNodes`: the visible nodes, sorted by name. `Pods` are the visible pods Running there, sorted by namespace, then name.
- `GetUsage`: the charges of the namespace and of its tenant, and the shared use of that tenant.
- `Explain`: for each visible node, sorted by name, the first reason of 4.1 that applies, or none. `ErrConflict` unless the pod is Pending.
- `ListEvents`: what happened to the pods of the namespace, in order, numbered from 1 without gaps. Each creation, placement (by the scheduler or by `Bind`), eviction, end and deletion of a pod is one event; a pod that `Bind` moves is placed once more, and that is all. `Node` is set for placements and evictions only. `By` is the pod for which a pod was evicted in 5.6, and empty for every other eviction.

A query about an empty set returns a slice of length 0; whether maps and slices are nil or empty makes no difference anywhere.
