# Tenants of berth get in each other's way

`/app` contains **berth**, a small multi-tenant container scheduler written in Go: tenants, namespaces with quotas, shared and dedicated nodes, affinity,
preemption and workloads. It runs as an ordinary library, and everything it does is deterministic. A hosting provider lets customers who do not trust each other
talk to it directly, and a security review came back with two findings:

1. **A pod runs on a node that is dedicated to another customer.** `vault` belongs to `globex`, and `acme` gets in twice:

   ```console
   $ cd /app
   $ go run ./cmd/berth run examples/foreign_node.jsonl
   ```

2. **A namespace gets more than its quota.** It may use 4 CPU; a single pod takes 12:

   ```console
   $ go run ./cmd/berth run examples/quota.jsonl
   ```

These are samples. The reviewers are certain that there are more ways to the same ends, and they also saw, without a recipe: customers who learned something about
other customers' nodes and pods, customers who pushed other customers' pods off shared nodes or kept them waiting although they were not entitled to it, and
calls that were refused but had an effect all the same.

## What to do

1. Make berth do what `docs/CONTRACT.md` says. It is the reference for all behaviour: when you are done, every statement in it must hold, for all sequences of
   calls by all callers, not only for the samples above. What legitimate callers can do today according to the contract must keep working.
2. Add regression tests as new files `tests/*_test.go`. They must fail on the code as it is now and pass on a correct fix. They will also be run against other
   implementations, correct and incomplete ones, so use only the public interface of the package, assert only what the contract promises, and cover the
   different ways in which it can be broken.

## Constraints

- Keep the public interface as it is: `api.go`, `New`, `Cluster.Do`, `RunScript`. Do not change `docs/CONTRACT.md`, `api.go`, `script.go` or `cmd/`.
- Do not change or delete existing files in `tests/` or `go.mod`; do not add build or tool configuration, and put no `*_test.go` files outside `tests/`.
- Standard library only. The library does not touch files, processes, the environment or the network, and does not behave differently under test.
- Keep the change focused: repair the existing design, do not replace it. Changing more than 900 lines of the library costs points. So do leftover
  temporary files and debugging output.
- `go vet ./...`, `gofmt -l .` (no output) and `go test ./...` must pass, without new `//nolint` or similar comments. Everything works offline.
