package fakeclients

import (
	"github.com/rancher/wrangler/v3/pkg/generic"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/rest"
	kubevirtv1 "kubevirt.io/api/core/v1"
)

// VMClient is a minimal in-memory VirtualMachineClient for use in unit tests.
// Get and List (with label selectors) are implemented; the other calls return an error.
type VMClient struct {
	vms []kubevirtv1.VirtualMachine
}

// NewVMClient returns a VMClient that serves the given VMs.
func NewVMClient(vms []kubevirtv1.VirtualMachine) *VMClient {
	copied := make([]kubevirtv1.VirtualMachine, 0, len(vms))
	for i := range vms {
		copied = append(copied, *vms[i].DeepCopy())
	}
	return &VMClient{vms: copied}
}

func (f *VMClient) Get(namespace, name string, _ metav1.GetOptions) (*kubevirtv1.VirtualMachine, error) {
	for i := range f.vms {
		if f.vms[i].Namespace == namespace && f.vms[i].Name == name {
			return f.vms[i].DeepCopy(), nil
		}
	}
	return nil, apierrors.NewNotFound(schema.GroupResource{Group: "kubevirt.io", Resource: "virtualmachines"}, name)
}

func (f *VMClient) List(namespace string, opts metav1.ListOptions) (*kubevirtv1.VirtualMachineList, error) {
	sel, err := labels.Parse(opts.LabelSelector)
	if err != nil {
		return nil, err
	}
	list := &kubevirtv1.VirtualMachineList{}
	for i := range f.vms {
		if namespace != "" && f.vms[i].Namespace != namespace {
			continue
		}
		if sel.Matches(labels.Set(f.vms[i].Labels)) {
			list.Items = append(list.Items, *f.vms[i].DeepCopy())
		}
	}
	return list, nil
}

func (f *VMClient) Create(_ *kubevirtv1.VirtualMachine) (*kubevirtv1.VirtualMachine, error) {
	return nil, errImplementMe
}

func (f *VMClient) Update(_ *kubevirtv1.VirtualMachine) (*kubevirtv1.VirtualMachine, error) {
	return nil, errImplementMe
}

func (f *VMClient) UpdateStatus(_ *kubevirtv1.VirtualMachine) (*kubevirtv1.VirtualMachine, error) {
	return nil, errImplementMe
}

func (f *VMClient) Delete(_, _ string, _ *metav1.DeleteOptions) error {
	return errImplementMe
}

func (f *VMClient) Watch(_ string, _ metav1.ListOptions) (watch.Interface, error) {
	return nil, errImplementMe
}

func (f *VMClient) Patch(_, _ string, _ types.PatchType, _ []byte, _ ...string) (*kubevirtv1.VirtualMachine, error) {
	return nil, errImplementMe
}

func (f *VMClient) WithImpersonation(_ rest.ImpersonationConfig) (generic.ClientInterface[*kubevirtv1.VirtualMachine, *kubevirtv1.VirtualMachineList], error) {
	return nil, errImplementMe
}
