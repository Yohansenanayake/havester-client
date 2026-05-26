package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	harvesterclientset "github.com/harvester/harvester/pkg/generated/clientset/versioned"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/clientcmd"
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
	flags.StringVar(&opts.dataDiskSize, "data-disk-size", "", "optional blank data disk size, for example 20Gi")
	flags.StringVar(&opts.dataStorageClassName, "data-storage-class", "", "StorageClass for --data-disk-size; defaults to the cluster default StorageClass")
	flags.StringVar(&opts.network, "network", "", "optional Harvester VM network / NetworkAttachmentDefinition as <name> or <namespace>/<name>")
	flags.StringVar(&opts.username, "username", "ubuntu", "guest OS username to configure through cloud-init")
	flags.StringVar(&opts.password, "password", "", "guest OS password; when set, cloud-init enables SSH password login")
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
	fmt.Fprintf(infoOutput, "Root disk StorageClass: %s\n", resources.storageClass.Name)
	if opts.hasDataDisk() {
		fmt.Fprintf(infoOutput, "Data disk StorageClass: %s\n", resources.dataStorageClass.Name)
	}
	if resources.network != nil {
		fmt.Fprintf(infoOutput, "VM network: %s/%s\n", resources.network.Namespace, resources.network.Name)
		fmt.Fprintf(infoOutput, "VM network type: %s\n", resources.network.Labels[labelNetworkType])
	}

	vm, err := buildVirtualMachine(opts, resources)
	if err != nil {
		return err
	}

	fmt.Fprintf(infoOutput, "Built VM object: %s/%s\n", vm.Namespace, vm.Name)
	fmt.Fprintf(infoOutput, "Run strategy: %s\n", *vm.Spec.RunStrategy)
	fmt.Fprintf(infoOutput, "Root disk PVC: %s\n", rootDiskPVCName(opts.name))
	if opts.hasDataDisk() {
		fmt.Fprintf(infoOutput, "Data disk PVC: %s\n", dataDiskPVCName(opts.name))
	}
	if resources.network != nil {
		fmt.Fprintf(infoOutput, "Attached VM network: %s/%s\n", resources.network.Namespace, resources.network.Name)
	}

	if opts.dryRun {
		return printVirtualMachineJSON(vm)
	}

	createdVM, err := client.KubevirtV1().
		VirtualMachines(opts.namespace).
		Create(context.Background(), vm, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("create VM %s/%s: %w", opts.namespace, opts.name, err)
	}

	printCreatedVMSummary(createdVM, resources, opts)

	return nil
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
