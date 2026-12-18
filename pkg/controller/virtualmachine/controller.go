package virtualmachine

import (
	"context"
	"sync"

	"github.com/sirupsen/logrus"
	kubevirtv1 "kubevirt.io/api/core/v1"

	cfg "github.com/harvester/harvester-cloud-provider/pkg/config"
	ctlv1 "github.com/harvester/harvester-cloud-provider/pkg/generated/controllers/kubevirt.io/v1"
	"github.com/harvester/harvester-cloud-provider/pkg/utils"
)

const (
	vmControllerName = "harvester-cloudprovider-vm-lookup"
)

// Register registers the VirtualMachine controller to watch VirtualMachine resources
// and populate the nodeToVMName lookup map based on the guest node name label.
// This ensures node-to-VM mappings are established and preserved independently of
// running VirtualMachineInstances, protecting stopped/powered-off VMs across CCM restarts.
func Register(
	ctx context.Context,
	vms ctlv1.VirtualMachineController,
	nodeToVMName *sync.Map,
	namespace string,
) {
	handler := &Handler{
		vms:          vms,
		nodeToVMName: nodeToVMName,
		namespace:    namespace,
	}
	logrus.WithFields(logrus.Fields{
		"controller": vmControllerName,
		"namespace":  namespace,
	}).Info("start watching virtual machine")

	vms.OnChange(ctx, vmControllerName, handler.OnVmChanged)
}

type Handler struct {
	vms          ctlv1.VirtualMachineController
	nodeToVMName *sync.Map
	namespace    string
}

func (h *Handler) OnVmChanged(_ string, vm *kubevirtv1.VirtualMachine) (*kubevirtv1.VirtualMachine, error) {
	if vm == nil {
		return nil, nil
	}

	if vm.DeletionTimestamp != nil {
		if nodeName := utils.GetLabelGuestNodeNameFromVM(vm); nodeName != "" {
			h.nodeToVMName.Delete(nodeName)
		}
		return vm, nil
	}

	if vm.Namespace != h.namespace {
		return vm, nil
	}

	if !utils.IsVmCreatedFromHarvesterCreator(vm) {
		return vm, nil
	}

	gcName := utils.GetLabelGuestClusterNameFromVM(vm)
	savedGcName := cfg.GetConfig().ClusterName
	if utils.IsNormalGuestClusterName(savedGcName) && utils.IsNormalGuestClusterName(gcName) {
		if gcName != savedGcName {
			return vm, nil
		}
	}

	if !cfg.GetConfig().DisableGuestNodeNameLabel {
		if nodeName := utils.GetLabelGuestNodeNameFromVM(vm); nodeName != "" {
			h.nodeToVMName.Store(nodeName, vm.Name)
		}
	}

	return vm, nil
}
