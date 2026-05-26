# Kubernetes And Harvester Annotation Wiki

This note explains annotations using the VM creation flow in this project.

## What Is An Annotation?

An annotation is key-value metadata stored on a Kubernetes resource:

```yaml
metadata:
  annotations:
    some.key/example: some value
```

Annotations do not usually identify or select resources. They are mostly used
to attach extra information that controllers, tools, UIs, or humans can read.

For example:

```yaml
metadata:
  annotations:
    description: "Created during clientset learning"
```

That annotation does not change the object's type. It just adds extra metadata.

## Annotation vs Label

Labels and annotations both live under `metadata`, but they are used
differently.

Labels are for identity and selection:

```yaml
metadata:
  labels:
    harvesterhci.io/creator: harvester-client
    harvesterhci.io/vmName: demo-vm
```

You can query/select by labels:

```text
kubectl get vm -l harvesterhci.io/creator=harvester-client
```

Annotations are for extra data:

```yaml
metadata:
  annotations:
    harvesterhci.io/volumeClaimTemplates: "[...]"
```

You normally do not select resources by annotation. A controller reads the
annotation and decides what to do.

Quick mental model:

```text
labels      -> who/what is this resource?
annotations -> extra instructions or extra information
```

## Why Annotations Matter In Our VM Create Flow

In our CLI, we create a KubeVirt `VirtualMachine`. But the VM also needs a root
disk PVC.

We could create the PVC ourselves, but Harvester has an established pattern:

1. Put a PVC template in a VM annotation.
2. Create the KubeVirt VM.
3. Harvester's VM controller reads the annotation.
4. Harvester creates the actual PVC or CDI DataVolume.
5. KubeVirt attaches that PVC as the VM's root disk.

The important annotation is:

```text
harvesterhci.io/volumeClaimTemplates
```

That annotation stores JSON. The JSON describes one or more PVC templates.

## The Two Harvester Annotations We Use

### `harvesterhci.io/volumeClaimTemplates`

This annotation is placed on the `VirtualMachine` object.

It tells Harvester:

```text
Please create these PVCs for this VM.
```

Example:

```yaml
metadata:
  annotations:
    harvesterhci.io/volumeClaimTemplates: |
      [
        {
          "metadata": {
            "name": "demo-vm-rootdisk",
            "annotations": {
              "harvesterhci.io/imageId": "default/ubuntu-image"
            }
          },
          "spec": {
            "accessModes": ["ReadWriteMany"],
            "resources": {
              "requests": {
                "storage": "10Gi"
              }
            },
            "storageClassName": "longhorn-image-abc123",
            "volumeMode": "Block"
          }
        }
      ]
```

The value is a string, but the string contains JSON.

### `harvesterhci.io/imageId`

This annotation is placed inside the PVC template, not directly on the VM.

It tells Harvester:

```text
Create this PVC from this VirtualMachineImage.
```

Example:

```yaml
metadata:
  name: demo-vm-rootdisk
  annotations:
    harvesterhci.io/imageId: default/ubuntu-image
```

The value format is:

```text
<image-namespace>/<image-name>
```

So:

```text
default/ubuntu-image
```

means:

```text
Use VirtualMachineImage named ubuntu-image in namespace default.
```

## What The Created VM Resource Looks Like

This is a simplified version of the VM object our CLI is building.

```yaml
apiVersion: kubevirt.io/v1
kind: VirtualMachine
metadata:
  name: demo-vm
  namespace: default
  labels:
    harvesterhci.io/creator: harvester-client
    harvesterhci.io/vmName: demo-vm
  annotations:
    harvesterhci.io/volumeClaimTemplates: |
      [
        {
          "metadata": {
            "name": "demo-vm-rootdisk",
            "annotations": {
              "harvesterhci.io/imageId": "default/ubuntu-image"
            }
          },
          "spec": {
            "accessModes": ["ReadWriteMany"],
            "resources": {
              "requests": {
                "storage": "10Gi"
              }
            },
            "storageClassName": "longhorn-image-abc123",
            "volumeMode": "Block"
          }
        }
      ]
spec:
  runStrategy: Halted
  template:
    metadata:
      labels:
        harvesterhci.io/creator: harvester-client
        harvesterhci.io/vmName: demo-vm
    spec:
      domain:
        devices:
          disks:
            - name: rootdisk
              disk:
                bus: virtio
              bootOrder: 1
            - name: cloudinitdisk
              disk:
                bus: virtio
          interfaces:
            - name: default
              model: virtio
              masquerade: {}
        resources:
          limits:
            cpu: "1"
            memory: 1Gi
      networks:
        - name: default
          pod: {}
      volumes:
        - name: rootdisk
          persistentVolumeClaim:
            claimName: demo-vm-rootdisk
        - name: cloudinitdisk
          cloudInitNoCloud:
            userData: |
              #cloud-config
```

Notice the relationship:

```text
metadata.annotations["harvesterhci.io/volumeClaimTemplates"]
  contains PVC template named demo-vm-rootdisk

spec.template.spec.volumes[rootdisk]
  points to PVC claimName demo-vm-rootdisk

spec.template.spec.domain.devices.disks[rootdisk]
  exposes that volume as a disk inside the guest VM
```

The annotation is how the PVC gets created. The VM volume is how KubeVirt uses
that PVC.

## Flow Visualization

```text
CLI builds VirtualMachine object
  |
  | metadata.annotations["harvesterhci.io/volumeClaimTemplates"]
  v
Harvester VM controller reads PVC template JSON
  |
  | sees "harvesterhci.io/imageId": "default/ubuntu-image"
  v
Harvester creates PVC demo-vm-rootdisk from VirtualMachineImage
  |
  | VM spec volume points at claimName demo-vm-rootdisk
  v
KubeVirt attaches PVC as rootdisk
  |
  v
Guest OS boots from that disk
```

## What Happens If The Annotation Is Missing?

If the VM references a PVC like this:

```yaml
volumes:
  - name: rootdisk
    persistentVolumeClaim:
      claimName: demo-vm-rootdisk
```

but no PVC exists and there is no `volumeClaimTemplates` annotation, Harvester
has no template to create the PVC from.

Result:

```text
VM exists, but the root disk PVC is missing.
The VM cannot boot correctly.
```

That is why our CLI must create both:

```text
VM volume reference
volumeClaimTemplates annotation
```

## How This Appears In Go

In `main.go`, the annotation keys are constants:

```go
const (
	annotationImageID              = "harvesterhci.io/imageId"
	annotationVolumeClaimTemplates = "harvesterhci.io/volumeClaimTemplates"
)
```

The VM annotation is added here conceptually:

```go
ObjectMeta: metav1.ObjectMeta{
	Name:      opts.name,
	Namespace: opts.namespace,
	Annotations: map[string]string{
		annotationVolumeClaimTemplates: volumeClaimTemplates,
	},
}
```

The PVC template annotation is added here conceptually:

```go
pvc := corev1.PersistentVolumeClaim{
	ObjectMeta: metav1.ObjectMeta{
		Name: rootPVCName,
		Annotations: map[string]string{
			annotationImageID: "default/ubuntu-image",
		},
	},
}
```

Then the PVC template is marshaled to JSON and stored as the VM annotation
value.

## Important Takeaway

Annotations are not decoration here.

For Harvester VM creation, annotations are part of the controller contract:

```text
The CLI writes annotations.
Harvester controllers read annotations.
Controllers create or manage the supporting resources.
```

In this project, the most important example is:

```text
harvesterhci.io/volumeClaimTemplates
```

because it tells Harvester how to create the VM's root disk PVC.

