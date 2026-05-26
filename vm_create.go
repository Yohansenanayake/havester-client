package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	harvesterv1 "github.com/harvester/harvester/pkg/apis/harvesterhci.io/v1beta1"
	harvesterbuilder "github.com/harvester/harvester/pkg/builder"
	harvesterclientset "github.com/harvester/harvester/pkg/generated/clientset/versioned"
	cniv1 "github.com/k8snetworkplumbingwg/network-attachment-definition-client/pkg/apis/k8s.cni.cncf.io/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kubevirtv1 "kubevirt.io/api/core/v1"
)

const (
	labelVMCreator                 = "harvesterhci.io/creator"
	labelVMName                    = "harvesterhci.io/vmName"
	labelNetworkReady              = "network.harvesterhci.io/ready"
	labelNetworkType               = "network.harvesterhci.io/type"
	annotationDefaultStorageClass  = "storageclass.kubernetes.io/is-default-class"
	annotationDefaultStorageClassB = "storageclass.beta.kubernetes.io/is-default-class"
)

type vmCreateOptions struct {
	name                 string
	namespace            string
	image                string
	imageNamespace       string
	cpu                  int
	memory               string
	diskSize             string
	dataDiskSize         string
	dataStorageClassName string
	network              string
	networkNamespace     string
	networkName          string
	username             string
	password             string
	sshPublicKeyFile     string
	start                bool
	dryRun               bool
	sshPublicKey         string
}

type vmCreateResources struct {
	image            *harvesterv1.VirtualMachineImage
	storageClass     *storagev1.StorageClass
	dataStorageClass *storagev1.StorageClass
	network          *cniv1.NetworkAttachmentDefinition
}

func (o *vmCreateOptions) validate() error {
	o.name = strings.TrimSpace(o.name)
	o.namespace = strings.TrimSpace(o.namespace)
	o.image = strings.TrimSpace(o.image)
	o.imageNamespace = strings.TrimSpace(o.imageNamespace)
	o.memory = strings.TrimSpace(o.memory)
	o.diskSize = strings.TrimSpace(o.diskSize)
	o.dataDiskSize = strings.TrimSpace(o.dataDiskSize)
	o.dataStorageClassName = strings.TrimSpace(o.dataStorageClassName)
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
	if o.hasDataDisk() {
		if _, err := resource.ParseQuantity(o.dataDiskSize); err != nil {
			return fmt.Errorf("parse --data-disk-size %q: %w", o.dataDiskSize, err)
		}
	} else if o.dataStorageClassName != "" {
		return fmt.Errorf("--data-storage-class requires --data-disk-size")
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

func (o vmCreateOptions) hasDataDisk() bool {
	return o.dataDiskSize != ""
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

	var dataStorageClass *storagev1.StorageClass
	if opts.hasDataDisk() {
		dataStorageClass, err = discoverDataDiskStorageClass(ctx, client, opts)
		if err != nil {
			return nil, err
		}
	}

	network, err := discoverVMNetwork(ctx, client, opts)
	if err != nil {
		return nil, err
	}

	return &vmCreateResources{
		image:            image,
		storageClass:     storageClass,
		dataStorageClass: dataStorageClass,
		network:          network,
	}, nil
}

func discoverDataDiskStorageClass(ctx context.Context, client *harvesterclientset.Clientset, opts vmCreateOptions) (*storagev1.StorageClass, error) {
	if opts.dataStorageClassName != "" {
		storageClass, err := client.StorageV1().
			StorageClasses().
			Get(ctx, opts.dataStorageClassName, metav1.GetOptions{})
		if err != nil {
			return nil, fmt.Errorf("get data disk StorageClass %q: %w", opts.dataStorageClassName, err)
		}
		return storageClass, nil
	}

	storageClass, err := defaultStorageClass(ctx, client)
	if err != nil {
		return nil, err
	}
	return storageClass, nil
}

func defaultStorageClass(ctx context.Context, client *harvesterclientset.Clientset) (*storagev1.StorageClass, error) {
	storageClasses, err := client.StorageV1().
		StorageClasses().
		List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list StorageClasses to find default data disk StorageClass: %w", err)
	}

	for i := range storageClasses.Items {
		storageClass := &storageClasses.Items[i]
		if isDefaultStorageClass(storageClass) {
			return storageClass, nil
		}
	}

	for _, candidate := range []string{"harvester-longhorn", "longhorn"} {
		for i := range storageClasses.Items {
			storageClass := &storageClasses.Items[i]
			if storageClass.Name == candidate {
				return storageClass, nil
			}
		}
	}

	if len(storageClasses.Items) == 1 {
		return &storageClasses.Items[0], nil
	}

	return nil, fmt.Errorf("could not choose a data disk StorageClass automatically; set --data-storage-class")
}

func isDefaultStorageClass(storageClass *storagev1.StorageClass) bool {
	return storageClass.Annotations[annotationDefaultStorageClass] == "true" ||
		storageClass.Annotations[annotationDefaultStorageClassB] == "true"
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
	if _, err := resource.ParseQuantity(opts.memory); err != nil {
		return nil, fmt.Errorf("parse --memory %q: %w", opts.memory, err)
	}
	if _, err := resource.ParseQuantity(opts.diskSize); err != nil {
		return nil, fmt.Errorf("parse --disk-size %q: %w", opts.diskSize, err)
	}

	rootDiskName := "rootdisk"
	rootPVCName := rootDiskPVCName(opts.name)
	rootBootOrder := uint(1)
	dataDiskName := "datadisk"
	dataPVCName := dataDiskPVCName(opts.name)
	dataBootOrder := uint(2)
	runStrategy := kubevirtv1.RunStrategyHalted
	if opts.start {
		runStrategy = kubevirtv1.RunStrategyRerunOnFailure
	}

	labels := map[string]string{
		labelVMCreator: "harvester-client",
		labelVMName:    opts.name,
	}

	rootPVCOption := &harvesterbuilder.PersistentVolumeClaimOption{
		ImageID:          imageID(resources.image),
		VolumeMode:       corev1.PersistentVolumeBlock,
		AccessMode:       corev1.ReadWriteMany,
		StorageClassName: &resources.storageClass.Name,
	}

	vmBuilder := harvesterbuilder.NewVMBuilder("harvester-client").
		Name(opts.name).
		Namespace(opts.namespace).
		Labels(labels).
		VirtualMachineInstanceTemplateLabels(labels).
		CPUCores(opts.cpu).
		Memory(opts.memory).
		RunStrategy(runStrategy).
		PVCDisk(rootDiskName, harvesterbuilder.DiskBusVirtio, false, false, rootBootOrder, opts.diskSize, rootPVCName, rootPVCOption).
		CloudInitDisk(harvesterbuilder.CloudInitDiskName, harvesterbuilder.DiskBusVirtio, false, 0, harvesterbuilder.CloudInitSource{
			CloudInitType: harvesterbuilder.CloudInitTypeNoCloud,
			UserData:      buildCloudInitUserData(opts),
		}).
		NetworkInterface("default", string(kubevirtv1.VirtIO), "", harvesterbuilder.NetworkInterfaceTypeMasquerade, "")

	if opts.hasDataDisk() {
		dataPVCOption := &harvesterbuilder.PersistentVolumeClaimOption{
			VolumeMode:       corev1.PersistentVolumeBlock,
			AccessMode:       corev1.ReadWriteMany,
			StorageClassName: &resources.dataStorageClass.Name,
		}
		vmBuilder.PVCDisk(dataDiskName, harvesterbuilder.DiskBusVirtio, false, false, dataBootOrder, opts.dataDiskSize, dataPVCName, dataPVCOption)
	}

	if resources.network != nil {
		networkName := resources.network.Name
		networkRef := fmt.Sprintf("%s/%s", resources.network.Namespace, resources.network.Name)
		vmBuilder.NetworkInterface(networkName, string(kubevirtv1.VirtIO), "", harvesterbuilder.NetworkInterfaceTypeBridge, networkRef)
	}

	vm, err := vmBuilder.VM()
	if err != nil {
		return nil, fmt.Errorf("build VM with Harvester builder helpers: %w", err)
	}
	vm.TypeMeta = metav1.TypeMeta{
		APIVersion: kubevirtv1.SchemeGroupVersion.String(),
		Kind:       "VirtualMachine",
	}
	return vm, nil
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

func printCreatedVMSummary(vm *kubevirtv1.VirtualMachine, resources *vmCreateResources, opts vmCreateOptions) {
	runStrategy := "<nil>"
	if vm.Spec.RunStrategy != nil {
		runStrategy = string(*vm.Spec.RunStrategy)
	}

	fmt.Println("Created VM:")
	fmt.Printf("  Namespace: %s\n", vm.Namespace)
	fmt.Printf("  Name: %s\n", vm.Name)
	fmt.Printf("  Run strategy: %s\n", runStrategy)
	fmt.Printf("  Root PVC: %s\n", rootDiskPVCName(vm.Name))
	if opts.hasDataDisk() {
		fmt.Printf("  Data PVC: %s\n", dataDiskPVCName(vm.Name))
		fmt.Printf("  Data StorageClass: %s\n", resources.dataStorageClass.Name)
	}
	fmt.Printf("  Image ID: %s\n", imageID(resources.image))
}

func imageID(image *harvesterv1.VirtualMachineImage) string {
	return fmt.Sprintf("%s/%s", image.Namespace, image.Name)
}

func rootDiskPVCName(vmName string) string {
	return fmt.Sprintf("%s-rootdisk", vmName)
}

func dataDiskPVCName(vmName string) string {
	return fmt.Sprintf("%s-datadisk", vmName)
}
