# Plan: Create A Simple Harvester VM With The Generated Clientset

## Summary
Add a guided, minimal `vm create` flow to the CLI. The CLI will create a `kubevirt.io/v1 VirtualMachine` through Harvester’s generated clientset: `client.KubevirtV1().VirtualMachines(namespace).Create(...)`.

For v1, keep the VM simple and safe:
- Boot from an existing imported Harvester `VirtualMachineImage`.
- Use one root disk backed by a Harvester-managed PVC.
- Use the default pod network first.
- Add optional inline cloud-init user data for SSH access.
- Default to creating the VM stopped, then add start behavior later.

References:
- Harvester creates VMs through `POST /apis/kubevirt.io/v1/namespaces/:namespace/virtualmachines`: https://docs.harvesterhci.io/v1.7/api/create-namespaced-virtual-machine/
- KubeVirt VM creation model and cloud-init/access credential concepts: https://kubevirt.io/user-guide/user_workloads/creating_vms/
- Harvester generated VM client interface: `github.com/harvester/harvester/pkg/generated/clientset/versioned/typed/kubevirt.io/v1/virtualmachine.go`
- Harvester VM builder/controller patterns: `pkg/builder/*`, `pkg/controller/master/virtualmachine/vm_controller.go`

## Needed Supporting Resources
- **Namespace**: target namespace must exist, default `default`.
- **VM Image**: an existing `harvesterhci.io/v1beta1 VirtualMachineImage`, already imported and ready.
  - Validate with `client.HarvesterhciV1beta1().VirtualMachineImages(imageNS).Get(...)`.
  - Require imported condition/status and a usable storage class.
- **StorageClass**: the image-backed storage class must exist.
  - Prefer `image.Status.StorageClassName`.
  - For CDI-backed images, use `image.Spec.TargetStorageClassName`.
  - Validate with `client.StorageV1().StorageClasses().Get(...)`.
- **Root Disk PVC**: not created directly by the CLI in v1.
  - The VM will include `harvesterhci.io/volumeClaimTemplates`.
  - Harvester’s VM controller reads that annotation and creates the PVC or CDI DataVolume.
- **Network**: use KubeVirt pod network for the first VM.
  - No `NetworkAttachmentDefinition` is required for v1.
  - VLAN/Multus support can come later using existing NADs and `network.harvesterhci.io` resources.
- **Cloud-init**: use an inline `cloudInitNoCloud` volume for v1.
  - No Secret is required unless we later add `--cloud-init-secret`.
- **SSH access**: optional `--ssh-public-key-file` injected into inline cloud-init.
  - Harvester KeyPair integration can be added later after the basic VM create path works.

## CLI Design
Add a new command shape:

```text
harvester-client vm create \
  --name demo-vm \
  --namespace default \
  --image ubuntu-image \
  --image-namespace default \
  --cpu 1 \
  --memory 1Gi \
  --disk-size 10Gi \
  --ssh-public-key-file ~/.ssh/id_rsa.pub \
  --dry-run
```

Flags:
- `--name`: required VM name.
- `--namespace`: VM namespace, default `default`.
- `--image`: required Harvester VM image name.
- `--image-namespace`: image namespace, default same as `--namespace`.
- `--cpu`: default `1`.
- `--memory`: default `1Gi`.
- `--disk-size`: default `10Gi`.
- `--start`: default `false`; when true use `RunStrategyRerunOnFailure`, otherwise `RunStrategyHalted`.
- `--ssh-public-key-file`: optional.
- `--dry-run`: default `false`; when true print the VM object and do not create it.

## Implementation Tasks
1. **Command routing**
   - Add `vm create` parsing under the existing `run(args)` flow.
   - Keep current `nodes`, `vmimages`, and `clusterNetworks` commands working.
   - Add usage text for `vm create`.

2. **Input validation**
   - Require `--name` and `--image`.
   - Validate CPU is `>= 1`.
   - Validate `--memory` and `--disk-size` using `resource.ParseQuantity`.
   - If `--ssh-public-key-file` is provided, read it and reject empty content.

3. **Discover supporting resources**
   - Fetch the `VirtualMachineImage`.
   - Confirm it is imported/usable.
   - Resolve storage class:
     - Use `image.Status.StorageClassName` when present.
     - Use `image.Spec.TargetStorageClassName` for CDI images when status is empty.
     - Fail with a clear message if no storage class can be resolved.
   - Fetch the `StorageClass` to confirm it exists.

4. **Build the VM object**
   - Use `kubevirt.io/api/core/v1.VirtualMachine`.
   - Set metadata:
     - `Name`, `Namespace`.
     - Labels: `harvesterhci.io/creator: harvester-client`, `harvesterhci.io/vmName: <name>`.
     - Annotation `harvesterhci.io/volumeClaimTemplates`.
   - Add root disk:
     - Disk name `rootdisk`.
     - Bus `virtio`.
     - Boot order `1`.
     - Volume references PVC name `<vm-name>-rootdisk`.
   - Add `volumeClaimTemplates` annotation with one PVC:
     - Name `<vm-name>-rootdisk`.
     - Access mode `ReadWriteMany`.
     - Volume mode `Block`.
     - Storage request from `--disk-size`.
     - StorageClassName from the resolved image storage class.
     - Annotation `harvesterhci.io/imageId: <image-namespace>/<image-name>`.
   - Add default pod network:
     - Interface `default` with masquerade binding.
     - Network `default` with pod source.
   - Add cloud-init disk:
     - Volume name `cloudinitdisk`.
     - `cloudInitNoCloud.userData` containing a minimal `#cloud-config`.
     - Include `ssh_authorized_keys` only when `--ssh-public-key-file` is set.
   - Set resources:
     - CPU cores from `--cpu`.
     - Memory limit from `--memory`.
   - Set run strategy:
     - `Halted` by default.
     - `RerunOnFailure` when `--start=true`.

5. **Create or dry-run**
   - If `--dry-run`, print the VM object as formatted JSON.
   - Otherwise call:
     - `client.KubevirtV1().VirtualMachines(namespace).Create(ctx, vm, metav1.CreateOptions{})`
   - Print the created VM name, namespace, run strategy, root PVC name, and image ID.

6. **Post-create learning command**
   - Add or reuse `vms get/list` after creation.
   - Show status fields:
     - `Status.PrintableStatus`
     - `Status.Ready`
     - `Status.Created`
   - This helps observe how Harvester/KubeVirt controllers reconcile the VM.

## Test Plan
- Run `GOCACHE=/tmp/go-build-cache go test ./...`.
- Run `go run . vm create --help`.
- Run dry-run:
  ```text
  go run . vm create --name demo-vm --image <image> --namespace default --dry-run
  ```
  Confirm JSON contains:
  - `apiVersion: kubevirt.io/v1`
  - `kind: VirtualMachine`
  - `harvesterhci.io/volumeClaimTemplates`
  - `harvesterhci.io/imageId`
  - root disk, root PVC volume, pod network, and cloud-init volume.
- Against a Harvester cluster:
  - Verify `vmimages` shows an imported image.
  - Create VM stopped first.
  - Verify the VM appears through `vms list/get`.
  - Verify Harvester creates the root PVC/DataVolume from the annotation.
  - Start support can be tested only after stopped VM creation is reliable.

## Later Chunks
- Add `vm start`, `vm stop`, and `vm delete`.
- Add Multus/VLAN network selection with `--network <namespace>/<nad-name>`.
- Add cloud-init Secret support.
- Add Harvester KeyPair support.
- Add VM creation from an existing PVC.
- Add a `--wait` option that watches VM/PVC/DataVolume readiness.
