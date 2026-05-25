# Harvester Client CLI Implementation Plan

## Summary
Build a small Go CLI that replaces the current dynamic-client learning example with typed Harvester generated clientset usage. The first version will be read-only and focused on learning: connect to a Harvester kubeconfig, list/get common Harvester resources, and show how typed client methods map to Kubernetes API groups.

## Key Changes
- Create `IMPLEMENTATION_PLAN.md` in the repo with this plan as the project guide.
- Refactor `main.go` from a hard-coded dynamic-client demo into a small CLI using standard `flag`/`os.Args`, keeping dependencies minimal.
- Add `github.com/harvester/harvester` as a Go module dependency and use:
  - `github.com/harvester/harvester/pkg/generated/clientset/versioned`
  - `clientset.NewForConfig(config)`
  - `client.HarvesterhciV1beta1()` for Harvester CRDs such as settings, key pairs, and VM images.
  - `client.KubevirtV1()` for KubeVirt VMs.
  - `client.CoreV1()` for Kubernetes resources such as nodes.
- Replace the hard-coded kubeconfig path with `--kubeconfig`, defaulting to `$KUBECONFIG`, then `~/.kube/config`.
- Add `--namespace`, defaulting to `default` for namespaced resources.

## CLI Commands
- `harvester-client nodes`
  - Lists Kubernetes nodes through the generated clientset `CoreV1().Nodes().List(...)`.
- `harvester-client vms list --namespace <ns>`
  - Lists VMs through `KubevirtV1().VirtualMachines(namespace).List(...)`.
- `harvester-client vms get <name> --namespace <ns>`
  - Gets one VM through `KubevirtV1().VirtualMachines(namespace).Get(...)`.
- `harvester-client images list --namespace <ns>`
  - Lists Harvester VM images through `HarvesterhciV1beta1().VirtualMachineImages(namespace).List(...)`.
- `harvester-client keypairs list --namespace <ns>`
  - Lists key pairs through `HarvesterhciV1beta1().KeyPairs(namespace).List(...)`.
- `harvester-client settings list`
  - Lists cluster settings through `HarvesterhciV1beta1().Settings().List(...)`.

## Implementation Notes
- Keep output simple text tables using `fmt.Printf`; avoid adding table-rendering libraries for v1.
- Return errors with context instead of `panic`, for example `failed to build kubeconfig`, `failed to list VMs`.
- Use `context.Background()` for v1; no timeout flag unless later needed.
- Keep all commands read-only to avoid accidentally mutating a real Harvester cluster while learning.
- Run `go mod tidy` after adding Harvester, and resolve Kubernetes dependency alignment carefully because Harvester’s module pins Kubernetes libraries and uses generated clients.

## Test Plan
- Run `go test ./...` to confirm compile success.
- Run `go run . --help` or invalid command paths to verify CLI usage output.
- With a real Harvester kubeconfig, verify:
  - `go run . nodes`
  - `go run . vms list --namespace default`
  - `go run . images list --namespace default`
  - `go run . settings list`
- Confirm missing kubeconfig, bad namespace, and missing resource names produce readable errors.

## Assumptions
- The CLI binary name will remain the module/repo default unless renamed later.
- The first implementation stays in `main.go`; package splitting can come after the learning version works.
- The user wants a learning-oriented clientset example, not a production-grade Harvester administration tool yet.
- References used for the plan: Harvester generated clientset at `github.com/harvester/harvester/pkg/generated/clientset/versioned`, Harvester typed `harvesterhci.io/v1beta1` package docs, and Harvester API docs showing VMs under `kubevirt.io/v1`.
