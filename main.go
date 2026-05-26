package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	harvesterv1 "github.com/harvester/harvester/pkg/apis/harvesterhci.io/v1beta1"
	harvesterclientset "github.com/harvester/harvester/pkg/generated/clientset/versioned"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/clientcmd"
	kubevirtv1 "kubevirt.io/api/core/v1"
)

const (
	annotationImageID              = "harvesterhci.io/imageId"
	annotationVolumeClaimTemplates = "harvesterhci.io/volumeClaimTemplates"
	labelVMCreator                 = "harvesterhci.io/creator"
	labelVMName                    = "harvesterhci.io/vmName"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("harvester-client", flag.ContinueOnError)
	kubeconfig := flags.String("kubeconfig", defaultKubeconfig(), "path to the kubeconfig file")

	flags.Usage = func() {
		fmt.Fprintf(flags.Output(), "Usage:\n")
		fmt.Fprintf(flags.Output(), "  harvester-client [--kubeconfig path] <command>\n\n")
		fmt.Fprintf(flags.Output(), "Commands:\n")
		fmt.Fprintf(flags.Output(), "  nodes             List Kubernetes nodes through the Harvester generated clientset\n")
		fmt.Fprintf(flags.Output(), "  vmimages          List VM images through the Harvester generated clientset\n")
		fmt.Fprintf(flags.Output(), "  clusterNetworks   List cluster networks through the Harvester generated clientset\n")
		fmt.Fprintf(flags.Output(), "  vm create         Create a simple VM from a Harvester VM image\n\n")
		fmt.Fprintf(flags.Output(), "Flags:\n")
		flags.PrintDefaults()
	}

	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}

	if flags.NArg() == 0 {
		flags.Usage()
		return fmt.Errorf("missing command")
	}

	switch flags.Arg(0) {
	case "vm":
		return handleVMCommand(flags.Args()[1:], *kubeconfig)
	case "nodes":
		client, err := newHarvesterClient(*kubeconfig)
		if err != nil {
			return err
		}
		return listNodes(context.Background(), client)
	case "clusterNetworks":
		client, err := newHarvesterClient(*kubeconfig)
		if err != nil {
			return err
		}
		return listClusterNetworks(context.Background(), client)
	case "vmimages":
		client, err := newHarvesterClient(*kubeconfig)
		if err != nil {
			return err
		}
		return listVMImages(context.Background(), client)
	default:
		flags.Usage()
		return fmt.Errorf("unknown command %q", flags.Arg(0))
	}
}

func newHarvesterClient(kubeconfig string) (*harvesterclientset.Clientset, error) {
	config, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("build kubeconfig from %q: %w", kubeconfig, err)
	}

	client, err := harvesterclientset.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create Harvester generated clientset: %w", err)
	}

	return client, nil
}

func handleVMCommand(args []string, kubeconfig string) error {
	if len(args) == 0 {
		printVMUsage(os.Stderr)
		return fmt.Errorf("missing vm command")
	}

	switch args[0] {
	case "create":
		return handleVMCreate(args[1:], kubeconfig)
	default:
		printVMUsage(os.Stderr)
		return fmt.Errorf("unknown vm command %q", args[0])
	}
}

func printVMUsage(output *os.File) {
	fmt.Fprintf(output, "Usage:\n")
	fmt.Fprintf(output, "  harvester-client vm create [flags]\n\n")
	fmt.Fprintf(output, "Commands:\n")
	fmt.Fprintf(output, "  create   Create a simple VM from a Harvester VM image\n")
}

func handleVMCreate(args []string, kubeconfig string) error {
	var opts vmCreateOptions

	flags := flag.NewFlagSet("harvester-client vm create", flag.ContinueOnError)
	flags.StringVar(&opts.name, "name", "", "VM name")
	flags.StringVar(&opts.namespace, "namespace", "default", "VM namespace")
	flags.StringVar(&opts.image, "image", "", "Harvester VirtualMachineImage name")
	flags.StringVar(&opts.imageNamespace, "image-namespace", "", "VirtualMachineImage namespace; defaults to --namespace")
	flags.IntVar(&opts.cpu, "cpu", 1, "number of CPU cores")
	flags.StringVar(&opts.memory, "memory", "1Gi", "VM memory limit")
	flags.StringVar(&opts.diskSize, "disk-size", "10Gi", "root disk size")
	flags.StringVar(&opts.sshPublicKeyFile, "ssh-public-key-file", "", "path to an SSH public key for cloud-init")
	flags.BoolVar(&opts.start, "start", false, "start the VM after creation")
	flags.BoolVar(&opts.dryRun, "dry-run", false, "print the VM object without creating it")

	flags.Usage = func() {
		fmt.Fprintf(flags.Output(), "Usage:\n")
		fmt.Fprintf(flags.Output(), "  harvester-client vm create --name demo-vm --image ubuntu-image [flags]\n\n")
		fmt.Fprintf(flags.Output(), "Flags:\n")
		flags.PrintDefaults()
	}

	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}

	if err := opts.validate(); err != nil {
		return err
	}

	client, err := newHarvesterClient(kubeconfig)
	if err != nil {
		return err
	}

	resources, err := discoverVMCreateResources(context.Background(), client, opts)
	if err != nil {
		return err
	}

	infoOutput := os.Stdout
	if opts.dryRun {
		infoOutput = os.Stderr
	}

	fmt.Fprintf(infoOutput, "VM image: %s/%s\n", resources.image.Namespace, resources.image.Name)
	fmt.Fprintf(infoOutput, "Image backend: %s\n", resources.image.Spec.Backend)
	fmt.Fprintf(infoOutput, "Resolved StorageClass: %s\n", resources.storageClass.Name)

	vm, err := buildVirtualMachine(opts, resources)
	if err != nil {
		return err
	}

	fmt.Fprintf(infoOutput, "Built VM object: %s/%s\n", vm.Namespace, vm.Name)
	fmt.Fprintf(infoOutput, "Run strategy: %s\n", *vm.Spec.RunStrategy)
	fmt.Fprintf(infoOutput, "Root disk PVC: %s\n", rootDiskPVCName(opts.name))

	if opts.dryRun {
		return printVirtualMachineJSON(vm)
	}

	createdVM, err := client.KubevirtV1().
		VirtualMachines(opts.namespace).
		Create(context.Background(), vm, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("create VM %s/%s: %w", opts.namespace, opts.name, err)
	}

	printCreatedVMSummary(createdVM, resources)

	return nil
}

type vmCreateOptions struct {
	name             string
	namespace        string
	image            string
	imageNamespace   string
	cpu              int
	memory           string
	diskSize         string
	sshPublicKeyFile string
	start            bool
	dryRun           bool
	sshPublicKey     string
}

type vmCreateResources struct {
	image        *harvesterv1.VirtualMachineImage
	storageClass *storagev1.StorageClass
}

func (o *vmCreateOptions) validate() error {
	o.name = strings.TrimSpace(o.name)
	o.namespace = strings.TrimSpace(o.namespace)
	o.image = strings.TrimSpace(o.image)
	o.imageNamespace = strings.TrimSpace(o.imageNamespace)
	o.memory = strings.TrimSpace(o.memory)
	o.diskSize = strings.TrimSpace(o.diskSize)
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

	return &vmCreateResources{
		image:        image,
		storageClass: storageClass,
	}, nil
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
	// parse string --> quantity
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
							Interfaces: []kubevirtv1.Interface{
								{
									Name:  "default",
									Model: kubevirtv1.VirtIO,
									InterfaceBindingMethod: kubevirtv1.InterfaceBindingMethod{
										Masquerade: &kubevirtv1.InterfaceMasquerade{},
									},
								},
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
					Volumes: []kubevirtv1.Volume{
						{
							Name: rootDiskName,
							VolumeSource: kubevirtv1.VolumeSource{
								//PersistentVolumeClaimVolumeSource represents a reference to a PersistentVolumeClaim in the same namespace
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
									UserData: buildCloudInitUserData(opts.sshPublicKey),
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

func buildCloudInitUserData(sshPublicKey string) string {
	if sshPublicKey == "" {
		return "#cloud-config\n"
	}

	return fmt.Sprintf("#cloud-config\nssh_authorized_keys:\n  - %s\n", sshPublicKey)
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

func listNodes(ctx context.Context, client *harvesterclientset.Clientset) error {
	nodes, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("list nodes: %w", err)
	}

	fmt.Printf("%-40s %-16s\n", "NAME", "STATUS")
	for _, node := range nodes.Items {
		fmt.Printf("%-40s %-16s\n", node.Name, nodeReadyStatus(node.Status.Conditions))
	}

	return nil
}

func nodeReadyStatus(conditions []corev1.NodeCondition) string {
	for _, condition := range conditions {
		if condition.Type == corev1.NodeReady {
			return string(condition.Status)
		}
	}

	return "Unknown"
}

func listClusterNetworks(ctx context.Context, client *harvesterclientset.Clientset) error {
	networks, err := client.NetworkV1beta1().ClusterNetworks().List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("list ClusterNetworks: %w\n", err)
	}

	for _, network := range networks.Items {
		fmt.Printf("Cluster Network Name: %v\n", network.Name)
	}

	return nil
}

func listVMImages(ctx context.Context, client *harvesterclientset.Clientset) error {
	images, err := client.HarvesterhciV1beta1().VirtualMachineImages("default").List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("List VM Images: %v", err)
	}
	for _, img := range images.Items {
		fmt.Printf("VM Image Name: %v\n", img.Name)
	}
	return nil
}

func defaultKubeconfig() string {
	if kubeconfig := os.Getenv("KUBECONFIG"); kubeconfig != "" {
		return kubeconfig
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}

	return filepath.Join(home, ".kube", "config")
}
