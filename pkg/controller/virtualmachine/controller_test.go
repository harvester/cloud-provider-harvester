package virtualmachine

import (
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	kubevirtv1 "kubevirt.io/api/core/v1"

	cfg "github.com/harvester/harvester-cloud-provider/pkg/config"
	"github.com/harvester/harvester-cloud-provider/pkg/utils"
)

func TestOnVmChanged_StoreAndRemove(t *testing.T) {
	namespace := "default"
	clusterName := "test-cluster"

	origClusterName := cfg.GetConfig().ClusterName
	cfg.GetConfig().ClusterName = clusterName
	defer func() { cfg.GetConfig().ClusterName = origClusterName }()

	h := &Handler{
		namespace:    namespace,
		nodeToVMName: &sync.Map{},
	}

	vm := &kubevirtv1.VirtualMachine{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "wintest2-win2-qnrbd-df2sf",
			Namespace: namespace,
			UID:       types.UID("test-vm-uid"),
			Labels: map[string]string{
				utils.LabelKeyGuestClusterNameOnVM:           clusterName,
				utils.LabelKeyGuestNodeNameOnVM:              "wintest2-90cdf2",
				utils.HarvesterLabelKeyVirtualMachineCreator: utils.HarvesterVirtualMachineCreatorNodeDriver,
			},
		},
	}

	// 1. VM added/updated with guest node name label: should be stored in map
	_, err := h.OnVmChanged("", vm)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	val, ok := h.nodeToVMName.Load("wintest2-90cdf2")
	if !ok || val != "wintest2-win2-qnrbd-df2sf" {
		t.Fatalf("expected nodeToVMName to have wintest2-90cdf2 -> wintest2-win2-qnrbd-df2sf, got ok=%v, val=%v", ok, val)
	}

	// 2. VM deleted (has DeletionTimestamp): should be removed from map
	now := metav1.NewTime(time.Now())
	vm.DeletionTimestamp = &now
	_, err = h.OnVmChanged("", vm)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_, ok = h.nodeToVMName.Load("wintest2-90cdf2")
	if ok {
		t.Fatalf("expected wintest2-90cdf2 to be deleted from nodeToVMName after deletion")
	}
}

func TestOnVmChanged_DisableGuestNodeNameLabel(t *testing.T) {
	namespace := "default"
	clusterName := "test-cluster"

	origClusterName := cfg.GetConfig().ClusterName
	cfg.GetConfig().ClusterName = clusterName
	defer func() { cfg.GetConfig().ClusterName = origClusterName }()

	origDisableLabel := cfg.GetConfig().DisableGuestNodeNameLabel
	cfg.GetConfig().DisableGuestNodeNameLabel = true
	defer func() { cfg.GetConfig().DisableGuestNodeNameLabel = origDisableLabel }()

	h := &Handler{
		namespace:    namespace,
		nodeToVMName: &sync.Map{},
	}

	vm := &kubevirtv1.VirtualMachine{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "wintest2-win2-qnrbd-df2sf",
			Namespace: namespace,
			Labels: map[string]string{
				utils.LabelKeyGuestClusterNameOnVM:           clusterName,
				utils.LabelKeyGuestNodeNameOnVM:              "wintest2-90cdf2",
				utils.HarvesterLabelKeyVirtualMachineCreator: utils.HarvesterVirtualMachineCreatorNodeDriver,
			},
		},
	}

	_, err := h.OnVmChanged("", vm)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, ok := h.nodeToVMName.Load("wintest2-90cdf2"); ok {
		t.Fatalf("expected label not to be stored when DisableGuestNodeNameLabel is true")
	}
}

func TestOnVmChanged_Skips(t *testing.T) {
	namespace := "default"
	clusterName := "test-cluster"

	origClusterName := cfg.GetConfig().ClusterName
	cfg.GetConfig().ClusterName = clusterName
	defer func() { cfg.GetConfig().ClusterName = origClusterName }()

	tests := []struct {
		name string
		vm   *kubevirtv1.VirtualMachine
	}{
		{
			name: "nil VM",
			vm:   nil,
		},
		{
			name: "different namespace",
			vm: &kubevirtv1.VirtualMachine{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "vm-other-ns",
					Namespace: "other-namespace",
					Labels: map[string]string{
						utils.LabelKeyGuestClusterNameOnVM:           clusterName,
						utils.LabelKeyGuestNodeNameOnVM:              "node-other-ns",
						utils.HarvesterLabelKeyVirtualMachineCreator: utils.HarvesterVirtualMachineCreatorNodeDriver,
					},
				},
			},
		},
		{
			name: "not created by node driver",
			vm: &kubevirtv1.VirtualMachine{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "vm-non-node-driver",
					Namespace: namespace,
					Labels: map[string]string{
						utils.LabelKeyGuestClusterNameOnVM:           clusterName,
						utils.LabelKeyGuestNodeNameOnVM:              "node-non-driver",
						utils.HarvesterLabelKeyVirtualMachineCreator: "user",
					},
				},
			},
		},
		{
			name: "different cluster",
			vm: &kubevirtv1.VirtualMachine{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "vm-other-cluster",
					Namespace: namespace,
					Labels: map[string]string{
						utils.LabelKeyGuestClusterNameOnVM:           "other-cluster",
						utils.LabelKeyGuestNodeNameOnVM:              "node-other-cluster",
						utils.HarvesterLabelKeyVirtualMachineCreator: utils.HarvesterVirtualMachineCreatorNodeDriver,
					},
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{
				namespace:    namespace,
				nodeToVMName: &sync.Map{},
			}

			_, err := h.OnVmChanged("", tc.vm)
			if err != nil {
				t.Fatalf("expected no error on skip scenario, got: %v", err)
			}

			count := 0
			h.nodeToVMName.Range(func(key, value any) bool {
				count++
				return true
			})
			if count != 0 {
				t.Fatalf("expected 0 entries in nodeToVMName, got %d", count)
			}
		})
	}
}
