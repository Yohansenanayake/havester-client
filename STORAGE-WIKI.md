# Harvester Storage Wiki

This note explains how storage fits together when creating VMs in Harvester,
especially for this learning CLI.

## The Big Picture

Harvester runs VMs using KubeVirt, but VM disks are still Kubernetes storage.
That means a VM disk is usually a `PersistentVolumeClaim` (PVC), provisioned by
a `StorageClass`, and then attached to a `kubevirt.io/v1 VirtualMachine`.

The simple chain looks like this:

```text
Storage hardware on Harvester nodes
  -> Longhorn or another CSI storage provider
  -> Kubernetes StorageClass
  -> PersistentVolumeClaim
  -> KubeVirt VM volume
  -> Disk visible inside the guest VM
```

For a boot disk created from an image, add one more concept:

```text
Harvester VirtualMachineImage
  -> image-backed StorageClass or CDI source
  -> PVC initialized from that image
  -> VM root disk
```

## Core Storage Objects

### StorageClass

A `StorageClass` describes how Kubernetes should create volumes. In Harvester,
the default storage provider is usually Longhorn.

A StorageClass answers questions like:

- Which provisioner creates the volume?
- How many Longhorn replicas should each volume have?
- Which nodes or disks are eligible for scheduling?
- Is volume binding immediate or delayed until a VM uses the volume?
- What volume mode and access modes are supported?

Harvester docs describe StorageClasses as the way Harvester tells Longhorn how
to provision volumes. The default `harvester-longhorn` StorageClass commonly
uses 3 replicas for high availability, which matters on single-node clusters
because 3 replicas cannot all be placed.

For our CLI, the StorageClass matters because every VM disk PVC must choose one.

### PersistentVolumeClaim

A `PersistentVolumeClaim` is the request for a real disk volume.

For a VM disk, the PVC usually says:

```yaml
spec:
  accessModes:
    - ReadWriteMany
  resources:
    requests:
      storage: 10Gi
  storageClassName: some-storage-class
  volumeMode: Block
```

The PVC is the Kubernetes object the VM volume points to. Longhorn or another
CSI provider sees the PVC and creates the actual backend volume.

In Harvester UI terms, a "Volume" is often a PVC with Harvester-friendly
metadata.

### PersistentVolume

A `PersistentVolume` is the actual Kubernetes-bound storage object created for
the PVC. In normal Harvester usage, we do not manually create PVs. The
StorageClass provisioner creates them dynamically.

For the CLI, we usually care about PVCs, not PVs.

### VolumeMode: Block vs Filesystem

VM disks usually use `Block` mode because the guest VM expects a block device,
like a virtual hard drive.

Some external storage systems require `Filesystem` mode. Harvester docs call
this out for external CSI storage such as NFS. That means the CLI should not
hard-code `Block` forever, but `Block` is a good v1 default for Longhorn-backed
VM root disks.

## How VM Images Relate To Storage

A Harvester image is represented by:

```text
harvesterhci.io/v1beta1 VirtualMachineImage
```

A VM image is not the VM disk itself. Think of it as a source or template for a
future disk.

So yes, a `VirtualMachineImage` often represents something familiar like an
Ubuntu Server qcow2/raw image. But in Harvester it is more than only that image
file. It is a Kubernetes custom resource that tracks the guest OS image plus the
import, storage, backend, and readiness state around that image.

Mental model:

```text
Ubuntu qcow2/raw file
  -> imported/uploaded into Harvester
  -> represented as a VirtualMachineImage CR
  -> used later as a source/template for VM root disks
```

When you upload or download an image in Harvester:

1. Harvester stores/imports the image using Longhorn backing image logic or CDI.
2. The image object records information such as backend, size, virtual size, and
   storage class.
3. Later, when a VM is created from that image, Harvester creates a PVC for the
   VM root disk and initializes that PVC from the image.

Important fields on `VirtualMachineImage`:

- `metadata.name`: image name used by users and the CLI.
- `metadata.namespace`: image namespace.
- `spec.backend`: usually `backingimage` or `cdi`.
- `spec.targetStorageClassName`: important for CDI-backed images.
- `status.storageClassName`: often the StorageClass to use for image-backed
  Longhorn volumes.
- `status.virtualSize`: the guest-visible size of the image.
- `status.conditions`: whether the image is imported and ready.

The practical rule:

```text
A VM image helps create the first PVC for the VM root disk.
The VM does not boot directly from the VirtualMachineImage object.
```

Another way to say it:

```text
VirtualMachineImage: reusable OS image source/template
PVC: actual writable disk used by one VM
```

## How A VM Uses Storage

A KubeVirt VM has two related pieces for each disk:

1. A disk device:

```yaml
spec:
  template:
    spec:
      domain:
        devices:
          disks:
            - name: rootdisk
              disk:
                bus: virtio
              bootOrder: 1
```

2. A volume source with the same name:

```yaml
spec:
  template:
    spec:
      volumes:
        - name: rootdisk
          persistentVolumeClaim:
            claimName: demo-vm-rootdisk
```

The `disk` says, "show a disk device to the VM." The `volume` says, "back that
disk using this PVC."

Both names must match:

```text
disk.name == volume.name
```

## Harvester's `volumeClaimTemplates` Annotation

Harvester commonly uses this annotation on the VM:

```text
harvesterhci.io/volumeClaimTemplates
```

The value is JSON containing PVC templates. Harvester's VM controller reads that
annotation and creates or updates the actual PVCs.

For a root disk from a VM image, the PVC template includes:

```yaml
metadata:
  name: demo-vm-rootdisk
  annotations:
    harvesterhci.io/imageId: default/ubuntu-image
spec:
  accessModes:
    - ReadWriteMany
  resources:
    requests:
      storage: 10Gi
  storageClassName: <resolved-image-storage-class>
  volumeMode: Block
```

This is the important Harvester-specific bridge:

```text
VirtualMachineImage + volumeClaimTemplates annotation
  -> Harvester controller creates image-initialized PVC
  -> KubeVirt attaches PVC as VM root disk
```

## Root Disk vs Blank Data Disk

The root disk and a blank data disk use the same broad Harvester mechanism, but
they are not the same kind of PVC template.

The root disk is image-backed:

```text
VirtualMachineImage
  -> PVC template with harvesterhci.io/imageId
  -> Harvester creates a PVC initialized from the image
  -> KubeVirt attaches it as the boot disk
```

A blank data disk is not image-backed:

```text
blank disk size + data StorageClass
  -> PVC template without harvesterhci.io/imageId
  -> Harvester creates an empty PVC
  -> KubeVirt attaches it as an extra disk
```

In YAML, the difference is visible inside the
`harvesterhci.io/volumeClaimTemplates` annotation.

Root disk template:

```json
{
  "metadata": {
    "name": "demo-vm-rootdisk",
    "annotations": {
      "harvesterhci.io/imageId": "default/ubuntu-2404-server"
    }
  },
  "spec": {
    "accessModes": ["ReadWriteMany"],
    "resources": {
      "requests": {
        "storage": "20Gi"
      }
    },
    "volumeMode": "Block",
    "storageClassName": "longhorn-ubuntu-2404-server"
  }
}
```

Blank data disk template:

```json
{
  "metadata": {
    "name": "demo-vm-datadisk"
  },
  "spec": {
    "accessModes": ["ReadWriteMany"],
    "resources": {
      "requests": {
        "storage": "20Gi"
      }
    },
    "volumeMode": "Block",
    "storageClassName": "harvester-longhorn"
  }
}
```

The data disk must also appear in the KubeVirt VM spec as both a disk and a
volume:

```yaml
spec:
  template:
    spec:
      domain:
        devices:
          disks:
            - name: datadisk
              bootOrder: 2
              disk:
                bus: virtio
      volumes:
        - name: datadisk
          persistentVolumeClaim:
            claimName: demo-vm-datadisk
```

The important relationship is:

```text
disk.name == volume.name
volume.persistentVolumeClaim.claimName == PVC template metadata.name
```

Harvester's UI-created VM follows exactly this shape. In the manual UI YAML we
debugged, the UI created:

```text
disk-os   -> manual-vm-disk-os-xxxxx    -> image-backed PVC template
disk-data -> manual-vm-disk-data-yyyyy  -> blank PVC template
```

Our CLI now mirrors that same model:

```text
rootdisk -> <vm-name>-rootdisk  -> image-backed PVC template
datadisk -> <vm-name>-datadisk  -> blank PVC template
```

## Debugging Lesson: Why The Data Disk Was Missing

The issue we hit was not a storage backend failure. The VM YAML created by the
CLI only had the root disk pieces:

- one disk in `spec.template.spec.domain.devices.disks`
- one volume in `spec.template.spec.volumes`
- one entry in `harvesterhci.io/volumeClaimTemplates`

That means Harvester had no second PVC template to create and no second volume
to show under the VM in the UI.

The fix was to make the VM object include all three data-disk pieces:

- add a `datadisk` disk device
- add a `datadisk` volume pointing to `<vm-name>-datadisk`
- add a second blank PVC template in `harvesterhci.io/volumeClaimTemplates`

We also learned an important distinction about CDI `DataVolume`.

CDI `DataVolume` is involved when CDI is used to populate a PVC, especially for
CDI-backed VM images. But the Harvester UI-created blank data disk did not use a
KubeVirt `dataVolumeTemplate`. It used a normal PVC template in Harvester's
`volumeClaimTemplates` annotation. For matching Harvester UI behavior, a blank
data disk should therefore be modeled as a PVC-backed VM disk, not as a CDI
`DataVolume`.

## What Storage A Simple VM Needs

For the first CLI-created VM, we need:

### Required

- A namespace for the VM.
- An imported Harvester `VirtualMachineImage`.
- A usable StorageClass for the root disk.
- One root disk PVC template.
- A KubeVirt VM volume that points at the root disk PVC.

### Optional

- Extra data disk PVCs.
- Cloud-init disk.
- EFI/TPM persistent state PVCs for advanced VM firmware features.
- Snapshot and backup related storage resources.
- VolumeSnapshotClass if snapshots/backups are needed.

For our first VM create command, the minimum storage plan is:

```text
image name + disk size
  -> resolve image storage class
  -> create VM with root PVC template annotation
  -> Harvester creates PVC
  -> KubeVirt boots VM from that PVC
```

## Why Disk Size Matters

When creating a volume from a VM image, the volume must be at least as large as
the image's virtual size. Harvester docs warn that a smaller volume can corrupt
the resulting volume, especially with qcow2 images where the physical file size
may be smaller than the virtual disk size.

Harvester's UI defaults to the larger of:

```text
10 GiB
image virtual size
```

For our CLI, a safe later improvement is:

```text
if --disk-size is smaller than image.status.virtualSize:
  reject it or automatically raise it
```

For the first implementation, we should at least print a clear warning or fail
fast when the image reports a larger virtual size.

## Longhorn Backing Image vs CDI Backend

Harvester images can use different backends.

The backend answers this question:

```text
When I create a VM disk from this image, what machinery prepares the PVC?
```

The VM still ends up with a PVC as its disk either way. The backend only changes
how Harvester gets the image contents into that PVC.

### Backing Image Backend

With the `backingimage` backend, Harvester/Longhorn can create volumes using a
Longhorn backing image. In this path, the StorageClass may be image-specific.
Harvester code derives names from the image UID or legacy image naming.

Mental model:

```text
VirtualMachineImage
  -> Longhorn BackingImage
  -> image-backed StorageClass
  -> VM root PVC
```

In practice, for our CLI:

```text
prefer image.status.storageClassName
```

### CDI Backend

With the `cdi` backend, Harvester uses KubeVirt Containerized Data Importer
(CDI) to populate PVCs. This is important for Longhorn V2, LVM, and third-party
storage.

Mental model:

```text
VirtualMachineImage
  -> CDI DataVolume/import source
  -> PVC
  -> VM root disk
```

In practice, for our CLI:

```text
if image.spec.backend == "cdi":
  use image.spec.targetStorageClassName when status.storageClassName is empty
```

Harvester docs say CDI settings are configured through StorageClass annotations
for supported storage classes.

## Access Modes And Migration

Access modes affect how volumes can attach:

- `ReadWriteOnce`: one node can mount the volume for writing.
- `ReadWriteMany`: multiple nodes may mount the volume for writing if supported.

For Harvester VMs, migration matters. A VM can only live migrate if its disks
can be used safely on the target node. Harvester docs note that a volume created
with a single-replica StorageClass can make an attached VM non-migratable.

For our simple VM, use:

```text
ReadWriteMany + Block
```

This matches the common Harvester image volume examples and avoids making the
first learning step too storage-provider-specific.

## How This Maps To The CLI

When we implement `vm create`, the storage flow should be:

1. User provides:

```text
--image ubuntu
--image-namespace default
--disk-size 10Gi
--data-disk-size 20Gi        # optional
--data-storage-class harvester-longhorn # optional
```

2. CLI fetches the image:

```go
client.HarvesterhciV1beta1().
  VirtualMachineImages(imageNamespace).
  Get(ctx, imageName, metav1.GetOptions{})
```

3. CLI resolves StorageClass:

```text
image.status.storageClassName
or image.spec.targetStorageClassName for CDI
```

4. CLI validates StorageClass exists:

```go
client.StorageV1().
  StorageClasses().
  Get(ctx, storageClassName, metav1.GetOptions{})
```

5. CLI creates a KubeVirt VM:

```go
client.KubevirtV1().
  VirtualMachines(namespace).
  Create(ctx, vm, metav1.CreateOptions{})
```

6. VM includes:

- `spec.template.spec.domain.devices.disks[]`
- `spec.template.spec.volumes[]`
- `metadata.annotations["harvesterhci.io/volumeClaimTemplates"]`
- PVC template annotation containing `harvesterhci.io/imageId`

For the root disk, the PVC template contains `harvesterhci.io/imageId` because
the disk is created from a `VirtualMachineImage`.

For a blank data disk, the PVC template does not contain `imageId`. It is just a
normal blank PVC request using the data disk StorageClass.

Example shape for a VM with both disks:

```text
spec.template.spec.domain.devices.disks:
  - rootdisk
  - datadisk
  - cloudinitdisk

spec.template.spec.volumes:
  - rootdisk -> PVC <vm-name>-rootdisk
  - datadisk -> PVC <vm-name>-datadisk
  - cloudinitdisk -> cloud-init source

metadata.annotations["harvesterhci.io/volumeClaimTemplates"]:
  - <vm-name>-rootdisk with harvesterhci.io/imageId
  - <vm-name>-datadisk without harvesterhci.io/imageId
```

## What To Watch After Creating A VM

After creating the VM, inspect:

```text
kubectl get vm -n default
kubectl get pvc -n default
kubectl describe pvc demo-vm-rootdisk -n default
kubectl describe pvc demo-vm-datadisk -n default
kubectl get dv -n default   # useful for CDI-backed images
```

In our CLI, useful follow-up commands would list:

- VM `PrintableStatus`
- root PVC name and phase
- data PVC name and phase
- DataVolume phase when CDI is used
- image backend and storage class

## Common Mistakes

- Treating `VirtualMachineImage` as the VM disk. It is not; it is a source for a
  PVC.
- Creating a VM volume that references a PVC name but forgetting to create the
  PVC or provide Harvester's `volumeClaimTemplates` annotation.
- Adding a PVC template but forgetting the matching VM disk and volume entries.
- Adding a VM disk and volume but forgetting the matching PVC template.
- Expecting a blank Harvester UI-style data disk to show up as a CDI
  `DataVolume`. It usually shows up as a PVC.
- Choosing a disk size smaller than the image virtual size.
- Using the wrong StorageClass for the image backend.
- Reusing the image-backed StorageClass for a blank data disk when the cluster's
  normal VM volume StorageClass, such as `harvester-longhorn`, is intended.
- Using `Filesystem` vs `Block` incorrectly for the storage provider.
- Forgetting that changing a StorageClass later does not rewrite existing
  volumes.
- Expecting live migration when the storage class or replica count cannot
  support it.

## Useful Sources

- Harvester StorageClass docs: https://docs.harvesterhci.io/v1.8/advanced/storageclass/
- Harvester Volume docs: https://docs.harvesterhci.io/v1.7/volume/
- Harvester VM creation docs: https://docs.harvesterhci.io/v1.7/vm/
- Harvester third-party CSI docs: https://docs.harvesterhci.io/v1.7/advanced/csidriver/
- KubeVirt VM creation docs: https://kubevirt.io/user-guide/user_workloads/creating_vms/
