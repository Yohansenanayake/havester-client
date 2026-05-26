# Harvester Client

A small learning CLI for using Harvester's generated Kubernetes clientset from
Go. The goal is to understand how typed clients interact with Harvester,
KubeVirt, storage, images, annotations, and VM networks.

This is not intended to be a production Harvester administration tool.

## Build

```bash
go build -o havester-client .
```

The examples below use the current binary name:

```bash
./havester-client
```

## Kubeconfig

By default the CLI uses:

1. `$KUBECONFIG`
2. `~/.kube/config`

You can also pass a kubeconfig explicitly:

```bash
./havester-client --kubeconfig /path/to/kubeconfig nodes
```

## List Nodes

```bash
./havester-client nodes
```

This uses:

```go
client.CoreV1().Nodes().List(...)
```

## List VM Images

```bash
./havester-client vmimages
```

Use the `metadata.name` value from this output as `--image` when creating a VM.

Example:

```bash
./havester-client vm create \
  --name demo-ubuntu \
  --namespace default \
  --image ubuntu-2404-server \
  --image-namespace default \
  --dry-run
```

## List Cluster Networks

```bash
./havester-client clusterNetworks
```

This lists Harvester `ClusterNetwork` resources through the generated clientset.

## Create A VM: Dry Run First

Dry-run prints the generated KubeVirt `VirtualMachine` object as formatted JSON.
It still checks that the image and storage class exist.

```bash
./havester-client vm create \
  --name demo-ubuntu \
  --namespace default \
  --image ubuntu-2404-server \
  --image-namespace default \
  --cpu 1 \
  --memory 1Gi \
  --disk-size 20Gi \
  --dry-run
```

## Create A VM Stopped

By default, the VM is created with KubeVirt run strategy `Halted`.

```bash
./havester-client vm create \
  --name demo-ubuntu \
  --namespace default \
  --image ubuntu-2404-server \
  --image-namespace default \
  --cpu 1 \
  --memory 1Gi \
  --disk-size 20Gi
```

## Create And Start A VM

Use `--start` to create the VM with run strategy `RerunOnFailure`.

```bash
./havester-client vm create \
  --name demo-ubuntu \
  --namespace default \
  --image ubuntu-2404-server \
  --image-namespace default \
  --cpu 1 \
  --memory 1Gi \
  --disk-size 20Gi \
  --start
```

## Create A VM With A Blank Data Disk

Use `--data-disk-size` to add a second blank PVC-backed disk to the VM. This
matches the Harvester UI shape: the VM gets a second disk, a second volume, and
a second entry in `harvesterhci.io/volumeClaimTemplates`. The root disk uses the
StorageClass resolved from the `VirtualMachineImage`; the data disk uses
`--data-storage-class`, or the cluster default StorageClass when that flag is
omitted.

```bash
./havester-client vm create \
  --name demo-ubuntu-data \
  --namespace default \
  --image ubuntu-2404-server \
  --image-namespace default \
  --cpu 1 \
  --memory 1Gi \
  --disk-size 20Gi \
  --data-disk-size 50Gi \
  --start
```

This creates:

```text
rootdisk -> <vm-name>-rootdisk, created from the VM image
datadisk -> <vm-name>-datadisk, blank PVC-backed data disk
```

If your cluster does not have a default StorageClass, pass one explicitly:

```bash
./havester-client vm create \
  --name demo-ubuntu-data \
  --namespace default \
  --image ubuntu-2404-server \
  --image-namespace default \
  --disk-size 20Gi \
  --data-disk-size 50Gi \
  --data-storage-class longhorn \
  --start
```

## Create A VM With SSH Key Login

```bash
./havester-client vm create \
  --name demo-ubuntu-key \
  --namespace default \
  --image ubuntu-2404-server \
  --image-namespace default \
  --cpu 1 \
  --memory 1Gi \
  --disk-size 20Gi \
  --username ubuntu \
  --ssh-public-key-file ~/.ssh/id_rsa.pub \
  --start
```

Login example:

```bash
ssh -i ~/.ssh/id_rsa ubuntu@<vm-ip>
```

## Create A VM With Password Login

For learning, the CLI can configure a username and password through cloud-init.

```bash
./havester-client vm create \
  --name demo-ubuntu-password \
  --namespace default \
  --image ubuntu-2404-server \
  --image-namespace default \
  --cpu 1 \
  --memory 1Gi \
  --disk-size 20Gi \
  --username ubuntu \
  --password 'MyLearningPassword123!' \
  --start
```

Login example:

```bash
ssh ubuntu@<vm-ip>
```

Note: password login stores the password in cloud-init user data. That is fine
for hands-on learning, but SSH key login is better for real usage.

## Create A VM Attached To A Harvester VM Network

If you already have a VM network / `NetworkAttachmentDefinition`, pass it with
`--network`.

Use `<namespace>/<name>`:

```bash
./havester-client vm create \
  --name demo-ubuntu-vlan400 \
  --namespace default \
  --image ubuntu-2404-server \
  --image-namespace default \
  --cpu 1 \
  --memory 1Gi \
  --disk-size 20Gi \
  --network default/vm-network \
  --username ubuntu \
  --password 'MyLearningPassword123!' \
  --start
```

If the VM network is in the same namespace as the VM, this shorter form also
works:

```bash
./havester-client vm create \
  --name demo-ubuntu-vlan400 \
  --namespace default \
  --image ubuntu-2404-server \
  --image-namespace default \
  --network vm-network \
  --start
```

The CLI validates that the network has:

```text
network.harvesterhci.io/ready=true
```

Then it adds:

```text
KubeVirt Multus network -> NetworkAttachmentDefinition
KubeVirt bridge interface -> guest VM NIC
```

If the network's CNI config has empty IPAM, such as `"ipam": {}`, the VM is
attached at L2 but the guest still needs an IP address from DHCP or static guest
network config.

## Current VM Creation Behavior

The VM create command builds:

- A KubeVirt `VirtualMachine`.
- One root disk named `rootdisk`.
- A root PVC reference named `<vm-name>-rootdisk`.
- Optionally, one blank PVC-backed data disk named `datadisk`.
- The optional data disk PVC is named `<vm-name>-datadisk`.
- A Harvester `harvesterhci.io/volumeClaimTemplates` annotation.
- A Harvester `harvesterhci.io/imageId` annotation inside the PVC template.
- A cloud-init disk named `cloudinitdisk`.
- The default pod network with `masquerade`.
- Optionally, a Harvester VM network using Multus and `bridge`.

Cloud-init also installs and starts:

```text
qemu-guest-agent
```

## Related Notes

- [VM-CREATION-PLAN.md](VM-CREATION-PLAN.md)
- [STORAGE-WIKI.md](STORAGE-WIKI.md)
- [ANNOTATION-WIKI.md](ANNOTATION-WIKI.md)
- [NETWORK-WIKI.md](NETWORK-WIKI.md)
- [VERSION_MISMATCHES.md](VERSION_MISMATCHES.md)
