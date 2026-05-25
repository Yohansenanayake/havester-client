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
		fmt.Fprintf(flags.Output(), "  harvester-client [--kubeconfig path] nodes\n\n")
		fmt.Fprintf(flags.Output(), "Commands:\n")
		fmt.Fprintf(flags.Output(), "  nodes    List Kubernetes nodes through the Harvester generated clientset\n\n")
		fmt.Fprintf(flags.Output(), "Flags:\n")
		flags.PrintDefaults()
	}

	if err := flags.Parse(args); err != nil {
		return err
	}

	if flags.NArg() == 0 {
		flags.Usage()
		return fmt.Errorf("missing command")
	}

	config, err := clientcmd.BuildConfigFromFlags("", *kubeconfig)
	if err != nil {
		return fmt.Errorf("build kubeconfig from %q: %w", *kubeconfig, err)
	}

	client, err := harvesterclientset.NewForConfig(config)
	if err != nil {
		return fmt.Errorf("create Harvester generated clientset: %w", err)
	}

	switch flags.Arg(0) {
	case "nodes":
		return listNodes(context.Background(), client)
	default:
		flags.Usage()
		return fmt.Errorf("unknown command %q", flags.Arg(0))
	}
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
