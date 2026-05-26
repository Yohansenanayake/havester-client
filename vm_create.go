package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	harvesterv1 "github.com/harvester/harvester/pkg/apis/harvesterhci.io/v1beta1"
	harvesterclientset "github.com/harvester/harvester/pkg/generated/clientset/versioned"
	cniv1 "github.com/k8snetworkplumbingwg/network-attachment-definition-client/pkg/apis/k8s.cni.cncf.io/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kubevirtv1 "kubevirt.io/api/core/v1"
)

const (
	annotationImageID              = "harvesterhci.io/imageId"
	annotationVolumeClaimTemplates = "harvesterhci.io/volumeClaimTemplates"
	labelVMCreator                 = "harvesterhci.io/creator"
	labelVMName                    = "harvesterhci.io/vmName"
	labelNetworkReady              = "network.harvesterhci.io/ready"
	labelNetworkType               = "network.harvesterhci.io/type"
)

type vmCreateOptions struct {
	name             string
	namespace        string
	image            string
	imageNamespace   string
	cpu              int
	memory           string
	diskSize         string
	network          string
	networkNamespace string
	networkName      string
	username         string
	password         string
	sshPublicKeyFile string
	start            bool
	dryRun           bool
	sshPublicKey     string
}

type vmCreateResources struct {
	image        *harvesterv1.VirtualMachineImage
	storageClass *storagev1.StorageClass
	network      *cniv1.NetworkAttachmentDefinition
}

func (o *vmCreateOptions) validate() error {
	o.name = strings.TrimSpace(o.name)
	o.namespace = strings.TrimSpace(o.namespace)
	o.image = strings.TrimSpace(o.image)
	o.imageNamespace = strings.TrimSpace(o.imageNamespace)
	o.memory = strings.TrimSpace(o.memory)
	o.diskSize = strings.TrimSpace(o.diskSize)
	o.network = strings.TrimSpace(o.network)
	o.username = strings.TrimSpace(o.username)
	o.sshPublicKeyFile = strings.TrimSpace(o.sshPublicKeyFile)

	if o.name == "" {
		return fmt.Errorf("--name is required")
	}
	if o.image == "" {
		return fmt.Errorf("--image is required")
	}
	if o.namespace == "" {
		return fmt.Errorf("--namespace cannot be empty")
	}
	if o.imageNamespace == "" {
		o.imageNamespace = o.namespace
	}
	if err := o.parseNetworkReference(); err != nil {
		return err
	}
	if o.username == "" {
		return fmt.Errorf("--username cannot be empty")
	}
	if strings.ContainsAny(o.username, " \t\n:") {
		return fmt.Errorf("--username cannot contain whitespace or ':'")
	}
	if o.cpu < 1 {
		return fmt.Errorf("--cpu must be 1 or greater")
	}
	if _, err := resource.ParseQuantity(o.memory); err != nil {
		return fmt.Errorf("parse --memory %q: %w", o.memory, err)
	}
	if _, err := resource.ParseQuantity(o.diskSize); err != nil {
		return fmt.Errorf("parse --disk-size %q: %w", o.diskSize, err)
	}
	if o.sshPublicKeyFile != "" {
		key, err := os.ReadFile(o.sshPublicKeyFile)
		if err != nil {
			return fmt.Errorf("read --ssh-public-key-file %q: %w", o.sshPublicKeyFile, err)
		}
		o.sshPublicKey = strings.TrimSpace(string(key))
		if o.sshPublicKey == "" {
			return fmt.Errorf("--ssh-public-key-file %q is empty", o.sshPublicKeyFile)
		}
	}

	return nil
}

func (o *vmCreateOptions) parseNetworkReference() error {
	if o.network == "" {
		return nil
	}

	parts := strings.Split(o.network, "/")
	switch len(parts) {
	case 1:
		o.networkNamespace = o.namespace
		o.networkName = strings.TrimSpace(parts[0])
	case 2:
		o.networkNamespace = strings.TrimSpace(parts[0])
		o.networkName = strings.TrimSpace(parts[1])
	default:
		return fmt.Errorf("--network must be <name> or <namespace>/<name>")
	}

	if o.networkNamespace == "" || o.networkName == "" {
		return fmt.Errorf("--network must include a non-empty namespace and name")
	}

	return nil
}

func discoverVMCreateResources(ctx context.Context, client *harvesterclientset.Clientset, opts vmCreateOptions) (*vmCreateResources, error) {
	image, err := client.HarvesterhciV1beta1().
		VirtualMachineImages(opts.imageNamespace).
		Get(ctx, opts.image, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("get VM image %s/%s: %w", opts.imageNamespace, opts.image, err)
	}

	if !isVMImageImported(image) {
		return nil, fmt.Errorf("VM image %s/%s is not imported and ready", image.Namespace, image.Name)
	}

	storageClassName, err := resolveImageStorageClassName(image)
	if err != nil {
		return nil, err
	}

	storageClass, err := client.StorageV1().
		StorageClasses().
		Get(ctx, storageClassName, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("get StorageClass %q for VM image %s/%s: %w", storageClassName, image.Namespace, image.Name, err)
	}

	network, err := discoverVMNetwork(ctx, client, opts)
	if err != nil {
		return nil, err
	}

	return &vmCreateResources{
		image:        image,
		storageClass: storageClass,
		network:      network,
	}, nil
}

func discoverVMNetwork(ctx context.Context, client *harvesterclientset.Clientset, opts vmCreateOptions) (*cniv1.NetworkAttachmentDefinition, error) {
	if opts.network == "" {
		return nil, nil
	}

	network, err := client.K8sCniCncfIoV1().
		NetworkAttachmentDefinitions(opts.networkNamespace).
		Get(ctx, opts.networkName, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("get VM network %s/%s: %w", opts.networkNamespace, opts.networkName, err)
	}

	if network.Labels[labelNetworkReady] != "true" {
		return nil, fmt.Errorf("VM network %s/%s is not ready", network.Namespace, network.Name)
	}

	return network, nil
}

func isVMImageImported(image *harvesterv1.VirtualMachineImage) bool {
	for _, condition := range image.Status.Conditions {
		if string(condition.Type) == string(harvesterv1.ImageImported) && condition.Status == corev1.ConditionTrue {
			return true
		}
	}

	return false
}

func resolveImageStorageClassName(image *harvesterv1.VirtualMachineImage) (string, error) {
	if image.Status.StorageClassName != "" {
		return image.Status.StorageClassName, nil
	}
	if image.Spec.Backend == harvesterv1.VMIBackendCDI && image.Spec.TargetStorageClassName != "" {
		return image.Spec.TargetStorageClassName, nil
	}
	if image.Status.TargetStorageClassName != "" {
		return image.Status.TargetStorageClassName, nil
	}

	return "", fmt.Errorf("VM image %s/%s does not expose a usable StorageClass", image.Namespace, image.Name)
}

func buildVirtualMachine(opts vmCreateOptions, resources *vmCreateResources) (*kubevirtv1.VirtualMachine, error) {
	memory, err := resource.ParseQuantity(opts.memory)
	if err != nil {
		return nil, fmt.Errorf("parse --memory %q: %w", opts.memory, err)
	}
	diskSize, err := resource.ParseQuantity(opts.diskSize)
	if err != nil {
		return nil, fmt.Errorf("parse --disk-size %q: %w", opts.diskSize, err)
	}

	rootDiskName := "rootdisk"
	rootPVCName := rootDiskPVCName(opts.name)
	cloudInitDiskName := "cloudinitdisk"
	rootBootOrder := uint(1)
	runStrategy := kubevirtv1.RunStrategyHalted
	if opts.start {
		runStrategy = kubevirtv1.RunStrategyRerunOnFailure
	}

	volumeClaimTemplates, err := buildVolumeClaimTemplatesAnnotation(resources, rootPVCName, diskSize)
	if err != nil {
		return nil, err
	}

	labels := map[string]string{
		labelVMCreator: "harvester-client",
		labelVMName:    opts.name,
	}

	interfaces := []kubevirtv1.Interface{
		{
			Name:  "default",
			Model: kubevirtv1.VirtIO,
			InterfaceBindingMethod: kubevirtv1.InterfaceBindingMethod{
				Masquerade: &kubevirtv1.InterfaceMasquerade{},
			},
		},
	}
	networks := []kubevirtv1.Network{
		{
			Name: "default",
			NetworkSource: kubevirtv1.NetworkSource{
				Pod: &kubevirtv1.PodNetwork{},
			},
		},
	}
	if resources.network != nil {
		networkName := resources.network.Name
		networkRef := fmt.Sprintf("%s/%s", resources.network.Namespace, resources.network.Name)
		interfaces = append(interfaces, kubevirtv1.Interface{
			Name:  networkName,
			Model: kubevirtv1.VirtIO,
			InterfaceBindingMethod: kubevirtv1.InterfaceBindingMethod{
				Bridge: &kubevirtv1.InterfaceBridge{},
			},
		})
		networks = append(networks, kubevirtv1.Network{
			Name: networkName,
			NetworkSource: kubevirtv1.NetworkSource{
				Multus: &kubevirtv1.MultusNetwork{
					NetworkName: networkRef,
				},
			},
		})
	}

	return &kubevirtv1.VirtualMachine{
		TypeMeta: metav1.TypeMeta{
			APIVersion: kubevirtv1.SchemeGroupVersion.String(),
			Kind:       "VirtualMachine",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      opts.name,
			Namespace: opts.namespace,
			Labels:    labels,
			Annotations: map[string]string{
				annotationVolumeClaimTemplates: volumeClaimTemplates,
			},
		},
		Spec: kubevirtv1.VirtualMachineSpec{
			RunStrategy: &runStrategy,
			Template: &kubevirtv1.VirtualMachineInstanceTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labels,
				},
				Spec: kubevirtv1.VirtualMachineInstanceSpec{
					Domain: kubevirtv1.DomainSpec{
						CPU: &kubevirtv1.CPU{
							Cores:   uint32(opts.cpu),
							Sockets: 1,
							Threads: 1,
						},
						Resources: kubevirtv1.ResourceRequirements{
							Limits: corev1.ResourceList{
								corev1.ResourceCPU:    *resource.NewQuantity(int64(opts.cpu), resource.DecimalSI),
								corev1.ResourceMemory: memory,
							},
						},
						Devices: kubevirtv1.Devices{
							Disks: []kubevirtv1.Disk{
								{
									Name: rootDiskName,
									DiskDevice: kubevirtv1.DiskDevice{
										Disk: &kubevirtv1.DiskTarget{
											Bus: kubevirtv1.DiskBusVirtio,
										},
									},
									BootOrder: &rootBootOrder,
								},
								{
									Name: cloudInitDiskName,
									DiskDevice: kubevirtv1.DiskDevice{
										Disk: &kubevirtv1.DiskTarget{
											Bus: kubevirtv1.DiskBusVirtio,
										},
									},
								},
							},
							Interfaces: interfaces,
						},
					},
					Networks: networks,
					Volumes: []kubevirtv1.Volume{
						{
							Name: rootDiskName,
							VolumeSource: kubevirtv1.VolumeSource{
								PersistentVolumeClaim: &kubevirtv1.PersistentVolumeClaimVolumeSource{
									PersistentVolumeClaimVolumeSource: corev1.PersistentVolumeClaimVolumeSource{
										ClaimName: rootPVCName,
									},
								},
							},
						},
						{
							Name: cloudInitDiskName,
							VolumeSource: kubevirtv1.VolumeSource{
								CloudInitNoCloud: &kubevirtv1.CloudInitNoCloudSource{
									UserData: buildCloudInitUserData(opts),
								},
							},
						},
					},
				},
			},
		},
	}, nil
}

func buildVolumeClaimTemplatesAnnotation(resources *vmCreateResources, pvcName string, diskSize resource.Quantity) (string, error) {
	volumeMode := corev1.PersistentVolumeBlock
	pvc := corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name: pvcName,
			Annotations: map[string]string{
				annotationImageID: imageID(resources.image),
			},
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{
				corev1.ReadWriteMany,
			},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceStorage: diskSize,
				},
			},
			StorageClassName: &resources.storageClass.Name,
			VolumeMode:       &volumeMode,
		},
	}

	data, err := marshalVolumeClaimTemplates([]volumeClaimTemplateEntry{
		{PersistentVolumeClaim: pvc},
	})
	if err != nil {
		return "", fmt.Errorf("marshal %s annotation: %w", annotationVolumeClaimTemplates, err)
	}

	return data, nil
}

type volumeClaimTemplateEntry struct {
	corev1.PersistentVolumeClaim `json:",inline"`
	TargetVolume                 string `json:"targetVolume,omitempty"`
}

func marshalVolumeClaimTemplates(entries []volumeClaimTemplateEntry) (string, error) {
	if len(entries) == 0 {
		return "", nil
	}

	data, err := json.Marshal(entries)
	if err != nil {
		return "", err
	}

	return string(data), nil
}

func buildCloudInitUserData(opts vmCreateOptions) string {
	var builder strings.Builder

	builder.WriteString("#cloud-config\n")
	builder.WriteString("package_update: true\n")
	builder.WriteString("packages:\n")
	builder.WriteString("  - qemu-guest-agent\n")
	builder.WriteString("runcmd:\n")
	builder.WriteString("  - [ systemctl, enable, --now, qemu-guest-agent ]\n")

	if opts.sshPublicKey == "" && opts.password == "" {
		return builder.String()
	}

	builder.WriteString("users:\n")
	builder.WriteString("  - name: ")
	builder.WriteString(strconv.Quote(opts.username))
	builder.WriteString("\n")
	builder.WriteString("    groups: sudo\n")
	builder.WriteString("    shell: /bin/bash\n")
	builder.WriteString("    sudo: ALL=(ALL) NOPASSWD:ALL\n")

	if opts.sshPublicKey != "" {
		builder.WriteString("    ssh_authorized_keys:\n")
		builder.WriteString("      - ")
		builder.WriteString(strconv.Quote(opts.sshPublicKey))
		builder.WriteString("\n")
	}

	if opts.password == "" {
		builder.WriteString("    lock_passwd: true\n")
		builder.WriteString("ssh_pwauth: false\n")
		return builder.String()
	}

	builder.WriteString("    lock_passwd: false\n")
	builder.WriteString("ssh_pwauth: true\n")
	builder.WriteString("chpasswd:\n")
	builder.WriteString("  expire: false\n")
	builder.WriteString("  users:\n")
	builder.WriteString("    - name: ")
	builder.WriteString(strconv.Quote(opts.username))
	builder.WriteString("\n")
	builder.WriteString("      password: ")
	builder.WriteString(strconv.Quote(opts.password))
	builder.WriteString("\n")
	builder.WriteString("      type: text\n")

	return builder.String()
}

func printVirtualMachineJSON(vm *kubevirtv1.VirtualMachine) error {
	data, err := json.MarshalIndent(vm, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal VM object as JSON: %w", err)
	}

	fmt.Println(string(data))
	return nil
}

func printCreatedVMSummary(vm *kubevirtv1.VirtualMachine, resources *vmCreateResources) {
	runStrategy := "<nil>"
	if vm.Spec.RunStrategy != nil {
		runStrategy = string(*vm.Spec.RunStrategy)
	}

	fmt.Println("Created VM:")
	fmt.Printf("  Namespace: %s\n", vm.Namespace)
	fmt.Printf("  Name: %s\n", vm.Name)
	fmt.Printf("  Run strategy: %s\n", runStrategy)
	fmt.Printf("  Root PVC: %s\n", rootDiskPVCName(vm.Name))
	fmt.Printf("  Image ID: %s\n", imageID(resources.image))
}

func imageID(image *harvesterv1.VirtualMachineImage) string {
	return fmt.Sprintf("%s/%s", image.Namespace, image.Name)
}

func rootDiskPVCName(vmName string) string {
	return fmt.Sprintf("%s-rootdisk", vmName)
}
