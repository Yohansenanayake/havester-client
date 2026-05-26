package main

import (
	"testing"

	harvesterv1 "github.com/harvester/harvester/pkg/apis/harvesterhci.io/v1beta1"
	"github.com/harvester/harvester/pkg/util"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestBuildVirtualMachineWithBlankDataDiskPVC(t *testing.T) {
	opts := vmCreateOptions{
		name:         "demo-vm",
		namespace:    "default",
		image:        "ubuntu-2404-server",
		cpu:          1,
		memory:       "1Gi",
		diskSize:     "20Gi",
		dataDiskSize: "50Gi",
	}

	resources := &vmCreateResources{
		image: &harvesterv1.VirtualMachineImage{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "ubuntu-2404-server",
				Namespace: "default",
			},
		},
		storageClass: &storagev1.StorageClass{
			ObjectMeta: metav1.ObjectMeta{Name: "longhorn-image-default-ubuntu"},
		},
		dataStorageClass: &storagev1.StorageClass{
			ObjectMeta: metav1.ObjectMeta{Name: "longhorn"},
		},
	}

	vm, err := buildVirtualMachine(opts, resources)
	if err != nil {
		t.Fatalf("build VM: %v", err)
	}

	if got := len(vm.Spec.DataVolumeTemplates); got != 0 {
		t.Fatalf("expected no dataVolumeTemplates for Harvester UI-style blank disk, got %d", got)
	}

	entries, err := util.UnmarshalVolumeClaimTemplates(vm.Annotations[util.AnnotationVolumeClaimTemplates])
	if err != nil {
		t.Fatalf("unmarshal volumeClaimTemplates: %v", err)
	}
	if got := len(entries); got != 2 {
		t.Fatalf("expected root and data PVC templates, got %d", got)
	}

	dataEntry := entries[1]
	if dataEntry.Name != "demo-vm-datadisk" {
		t.Fatalf("expected data PVC template demo-vm-datadisk, got %q", dataEntry.Name)
	}
	if dataEntry.Annotations[util.AnnotationImageID] != "" {
		t.Fatalf("expected data PVC template to be blank, got image annotation %q", dataEntry.Annotations[util.AnnotationImageID])
	}
	if dataEntry.Spec.StorageClassName == nil || *dataEntry.Spec.StorageClassName != "longhorn" {
		t.Fatalf("expected data StorageClass longhorn, got %#v", dataEntry.Spec.StorageClassName)
	}
	if dataEntry.Spec.VolumeMode == nil || *dataEntry.Spec.VolumeMode != corev1.PersistentVolumeBlock {
		t.Fatalf("expected data disk block volume mode")
	}

	foundVolume := false
	for _, volume := range vm.Spec.Template.Spec.Volumes {
		if volume.Name == "datadisk" {
			foundVolume = true
			if volume.PersistentVolumeClaim == nil {
				t.Fatalf("expected datadisk to reference a PVC")
			}
			if volume.PersistentVolumeClaim.ClaimName != "demo-vm-datadisk" {
				t.Fatalf("expected datadisk PVC demo-vm-datadisk, got %q", volume.PersistentVolumeClaim.ClaimName)
			}
			break
		}
	}
	if !foundVolume {
		t.Fatalf("expected datadisk volume")
	}

	for _, disk := range vm.Spec.Template.Spec.Domain.Devices.Disks {
		if disk.Name == "datadisk" {
			if disk.BootOrder == nil || *disk.BootOrder != 2 {
				t.Fatalf("expected datadisk boot order 2, got %#v", disk.BootOrder)
			}
			return
		}
	}

	t.Fatalf("expected datadisk disk")
}
