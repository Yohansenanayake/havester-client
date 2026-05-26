# Harvester Network Wiki

This note explains how networking fits together for the VM creation flow in this
project.

## The Big Picture

Harvester VM networking has a few layers:

```text
Physical network / node NICs
  |
  v
Harvester ClusterNetwork
  |
  v
NetworkAttachmentDefinition, often called a VM network in Harvester UI
  |
  v
KubeVirt VirtualMachine spec.networks
  |
  v
KubeVirt VirtualMachine spec.domain.devices.interfaces
  |
  v
Network interface inside the guest VM
```

The important point:

```text
ClusterNetwork describes a cluster-wide network area.
NetworkAttachmentDefinition describes one attachable network.
The VM references the NetworkAttachmentDefinition.
```

## What Our Current VM Code Does

In `main.go`, the VM currently uses the default KubeVirt pod network:

```go
Interfaces: []kubevirtv1.Interface{
	{
		Name:  "default",
		Model: kubevirtv1.VirtIO,
		InterfaceBindingMethod: kubevirtv1.InterfaceBindingMethod{
			Masquerade: &kubevirtv1.InterfaceMasquerade{},
		},
	},
},
Networks: []kubevirtv1.Network{
	{
		Name: "default",
		NetworkSource: kubevirtv1.NetworkSource{
			Pod: &kubevirtv1.PodNetwork{},
		},
	},
},
```

This means:

```text
VM network name: default
Network source: Kubernetes pod network
Interface binding: masquerade/NAT
Guest interface model: virtio
```

This is the simplest possible VM network. The VM gets connectivity through the
pod network used by Kubernetes/KubeVirt.

It does not use a Harvester `ClusterNetwork`.

It does not use a Harvester VM network / `NetworkAttachmentDefinition`.

## Why There Are Two Entries: Network And Interface

KubeVirt splits networking into two matching parts.

The `networks` section says where the network comes from:

```yaml
networks:
  - name: default
    pod: {}
```

The `interfaces` section says how the VM should attach a guest NIC to that
network:

```yaml
interfaces:
  - name: default
    model: virtio
    masquerade: {}
```

The names must match:

```text
networks[0].name     = default
interfaces[0].name   = default
```

That matching name is the join key.

## What Masquerade Means

`masquerade` is a NAT-style binding for the pod network.

Conceptually:

```text
Guest VM
  |
  | virtual NIC
  v
KubeVirt launcher pod
  |
  | NAT / masquerade
  v
Kubernetes pod network
```

This is useful for a first VM because it avoids choosing a VLAN, bridge, or
external network.

But it is not the same as placing the VM directly on your physical LAN.

## Harvester ClusterNetwork

A `ClusterNetwork` is a Harvester network-controller resource:

```yaml
apiVersion: network.harvesterhci.io/v1beta1
kind: ClusterNetwork
metadata:
  name: mgmt
```

It is cluster-scoped. In the generated clientset we list it with:

```go
client.NetworkV1beta1().ClusterNetworks().List(ctx, metav1.ListOptions{})
```

That is what our `clusterNetworks` command does.

A `ClusterNetwork` by itself is not usually what the VM directly references.
Think of it as the parent or grouping for VM networks.

## Harvester VM Network / NetworkAttachmentDefinition

The actual attachable VM network is a Kubernetes CNI resource:

```text
NetworkAttachmentDefinition
```

Harvester often shows these as VM networks in the UI.

Example VLAN-style VM network:

```yaml
apiVersion: k8s.cni.cncf.io/v1
kind: NetworkAttachmentDefinition
metadata:
  name: vlan100
  namespace: default
  labels:
    network.harvesterhci.io/clusternetwork: mgmt
    network.harvesterhci.io/type: L2VlanNetwork
    network.harvesterhci.io/vlan-id: "100"
    network.harvesterhci.io/ready: "true"
spec:
  config: |
    {
      "cniVersion": "0.3.1",
      "name": "vlan100",
      "type": "bridge",
      "bridge": "mgmt-br",
      "promiscMode": true,
      "vlan": 100,
      "ipam": {}
    }
```

This is the resource the VM references when you want the VM attached to a
Harvester network.

## How ClusterNetwork And VM Network Relate

The relationship is usually visible through labels on the
`NetworkAttachmentDefinition`:

```yaml
metadata:
  labels:
    network.harvesterhci.io/clusternetwork: mgmt
    network.harvesterhci.io/type: L2VlanNetwork
    network.harvesterhci.io/ready: "true"
```

Meaning:

```text
This VM network belongs to ClusterNetwork mgmt.
It is an L2 VLAN network.
It is ready to use.
```

Harvester network controller manages and labels these network attachment
definitions. For bridge/VLAN networks, the CNI config usually points at a Linux
bridge such as `mgmt-br`.

## What A VM Using A Harvester VM Network Looks Like

Our CLI now supports a `--network vlan100` or `--network default/vlan100` flag.
When that flag is set, the VM uses a Multus network in addition to the default
pod network.

Simplified YAML:

```yaml
apiVersion: kubevirt.io/v1
kind: VirtualMachine
metadata:
  name: demo-vm
  namespace: default
spec:
  template:
    spec:
      networks:
        - name: default
          pod: {}
        - name: vlan100
          multus:
            networkName: default/vlan100
      domain:
        devices:
          interfaces:
            - name: default
              model: virtio
              masquerade: {}
            - name: vlan100
              model: virtio
              bridge: {}
```

Again, the names match:

```text
network name vlan100 -> interface name vlan100
```

And the Multus reference points to a `NetworkAttachmentDefinition`:

```text
default/vlan100
```

That means:

```text
NetworkAttachmentDefinition named vlan100 in namespace default
```

## Why The Harvester VM Network Uses Bridge Binding

For the default pod network, our VM uses `masquerade`:

```yaml
networks:
  - name: default
    pod: {}
interfaces:
  - name: default
    masquerade: {}
```

That gives the guest VM NAT-style connectivity through the KubeVirt launcher
pod. It is convenient, but it does not put the VM directly onto your VLAN or
external L2 network.

For a Harvester VM network, the network source is different:

```yaml
networks:
  - name: vm-network
    multus:
      networkName: default/vm-network
```

This says:

```text
Attach this VM to the NetworkAttachmentDefinition named default/vm-network.
```

Your `NetworkAttachmentDefinition` uses the CNI bridge plugin:

```json
{
  "type": "bridge",
  "bridge": "cn-vm-br",
  "vlan": 400,
  "ipam": {}
}
```

So the matching KubeVirt interface uses `bridge` binding:

```yaml
interfaces:
  - name: vm-network
    model: virtio
    bridge: {}
```

Conceptually:

```text
Guest VM eth1
  |
  | KubeVirt bridge interface binding
  v
Multus network attachment
  |
  | NetworkAttachmentDefinition default/vm-network
  v
CNI bridge plugin
  |
  | Linux bridge cn-vm-br, VLAN 400
  v
Harvester ClusterNetwork cn-vm
  |
  v
Physical / L2 network
```

The key idea:

```text
Multus chooses which attachable network to use.
Bridge binding chooses how the guest NIC is connected to that network.
```

For Harvester L2 VLAN networks, `bridge` binding is the natural fit because the
goal is to expose the VM NIC onto that L2 network. The guest sees a normal NIC,
and the network path goes through the NAD's bridge/VLAN configuration.

This is why our VM has two different interface modes:

```text
default pod network
  -> masquerade
  -> simple NAT connectivity through Kubernetes

Harvester VM network
  -> bridge
  -> direct attachment to the Multus/NAD-backed L2 network
```

One practical consequence: because your NAD has `"ipam": {}`, the bridge
attachment provides L2 connectivity, but the guest OS still needs an IP address.
That can come from DHCP on VLAN 400, or from static network config inside the VM.

## Current Code Path vs Harvester Network Path

Current code:

```text
VM
  |
  v
KubeVirt pod network
  |
  v
masquerade/NAT interface
```

Harvester VM network path:

```text
VM
  |
  v
KubeVirt Multus network reference
  |
  v
NetworkAttachmentDefinition
  |
  v
Harvester ClusterNetwork / bridge / VLAN setup
  |
  v
Physical or overlay network
```

## Common Harvester Network Types

Harvester network controller labels VM networks with types such as:

```text
L2VlanNetwork
UntaggedNetwork
OverlayNetwork
```

Practical meaning:

```text
L2VlanNetwork
  VM is attached to a VLAN-backed L2 network.

UntaggedNetwork
  VM is attached to a bridge-backed network without a VLAN tag.

OverlayNetwork
  VM uses an overlay network, commonly through Kube-OVN.
```

For bridge/VLAN style networks, the CNI config often contains:

```json
{
  "type": "bridge",
  "bridge": "mgmt-br",
  "vlan": 100
}
```

For overlay networks, the CNI config can use:

```json
{
  "type": "kube-ovn",
  "provider": "overlay.default.ovn"
}
```

## What The CLI Implements

To let our CLI create a VM on a Harvester VM network, use a flag like:

```text
--network default/vlan100
```

The CLI does this:

1. Parse the network reference.
2. Fetch the `NetworkAttachmentDefinition` through the generated clientset.
3. Validate that it exists.
4. Check `network.harvesterhci.io/ready=true`.
5. Add a KubeVirt `Multus` network entry.
6. Add a matching KubeVirt interface, usually with `bridge` binding.

Conceptual Go shape:

```go
Networks: []kubevirtv1.Network{
	{
		Name: "default",
		NetworkSource: kubevirtv1.NetworkSource{
			Pod: &kubevirtv1.PodNetwork{},
		},
	},
	{
		Name: "vlan100",
		NetworkSource: kubevirtv1.NetworkSource{
			Multus: &kubevirtv1.MultusNetwork{
				NetworkName: "default/vlan100",
			},
		},
	},
}
```

And the matching interface:

```go
Interfaces: []kubevirtv1.Interface{
	{
		Name:  "default",
		Model: kubevirtv1.VirtIO,
		InterfaceBindingMethod: kubevirtv1.InterfaceBindingMethod{
			Masquerade: &kubevirtv1.InterfaceMasquerade{},
		},
	},
	{
		Name:  "vlan100",
		Model: kubevirtv1.VirtIO,
		InterfaceBindingMethod: kubevirtv1.InterfaceBindingMethod{
			Bridge: &kubevirtv1.InterfaceBridge{},
		},
	},
}
```

## Mental Model

Use this simple model:

```text
ClusterNetwork
  = the broad network area in Harvester

NetworkAttachmentDefinition
  = the concrete VM network you can attach

VirtualMachine spec.networks
  = where the VM network comes from

VirtualMachine spec.domain.devices.interfaces
  = the NIC device exposed to the guest VM
```

Our current VM code stops at the pod network:

```text
pod network + masquerade
```

The next learning step is to attach a Harvester VM network:

```text
NetworkAttachmentDefinition + Multus + bridge interface
```
