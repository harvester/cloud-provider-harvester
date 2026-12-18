package ccm

import (
	"context"
	"encoding/json"
	"net/netip"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"
	flag "github.com/spf13/pflag"

	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/cloud-provider/api"
	kubevirtv1 "kubevirt.io/api/core/v1"

	"github.com/harvester/harvester-cloud-provider/pkg/config"
	utils "github.com/harvester/harvester-cloud-provider/pkg/utils"
	"github.com/harvester/harvester-cloud-provider/pkg/utils/fakeclients"
)

const (
	testNamespace = "default"
	nodeName      = "test"

	mgmtNetwork = "default/mgmt-vlan"

	nic0 = "nic-0"

	networkDefault100IP = "192.168.100.10"
	network120IP        = "192.168.120.10"
	network130IP        = "192.168.130.10"
	network130IPStorage = "192.168.130.12"

	subnetDefault100 = "192.168.100.0/24"
	subnet120        = "192.168.120.0/24"
	subnet130        = "192.168.130.0/24"
	subnet200        = "192.168.200.0/24"
)

func getCommandAndFlag(mgmtNetwork, cidrRanges string, excludeList []string) (*cobra.Command, *flag.FlagSet) {
	cmd := &cobra.Command{}
	f := cmd.Flags()
	f.String(utils.FlagClusterName, "test", "") // name, value, usage
	f.String(utils.FlagManagementNetwork, mgmtNetwork, "")
	f.String(utils.FlagNodeIPCIDR, cidrRanges, "")
	f.Bool(utils.FlagDisableVmiController, false, "")
	f.Bool(utils.FlagDisableHostnameLookup, false, "")
	f.Bool(utils.FlagDisableGuestNodeNameLabel, false, "")
	f.Bool(utils.FlagShowFullHelpOnError, false, "")
	f.StringSlice(utils.FlagCloudProviderControllers, []string{}, "")
	f.StringSlice(utils.FlagNodeExcludeIPRanges, excludeList, "")
	f.Bool(utils.FlagDisableAnnotationAlphaProvidedIPAddr, false, "")

	return cmd, f
}

func Test_getNodeAddresses(t *testing.T) {
	mustMarshal := func(v interface{}) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("failed to marshal JSON for test setup: %v", err)
		}
		return string(b)
	}

	stubMultusVMI := func(nicName, multusName string, ips []string) *kubevirtv1.VirtualMachineInstance {
		return &kubevirtv1.VirtualMachineInstance{
			ObjectMeta: metav1.ObjectMeta{
				Name:      nodeName,
				Namespace: testNamespace,
			},
			Spec: kubevirtv1.VirtualMachineInstanceSpec{
				Networks: []kubevirtv1.Network{
					{
						Name: nicName,
						NetworkSource: kubevirtv1.NetworkSource{
							Multus: &kubevirtv1.MultusNetwork{
								NetworkName: multusName,
							},
						},
					},
				},
			},
			Status: kubevirtv1.VirtualMachineInstanceStatus{
				Interfaces: []kubevirtv1.VirtualMachineInstanceNetworkInterface{
					{
						Name: nicName,
						IPs:  ips,
					},
				},
			},
		}
	}

	tests := []struct {
		name              string
		node              *v1.Node
		vmi               *kubevirtv1.VirtualMachineInstance
		managementNetwork string
		cidrRanges        string
		excludeList       []string // config --node-exclude-ip-ranges
		output            []v1.NodeAddress
		wantErr           string
	}{
		{
			name:              "Priority 1: Provided IP Wins (Multus) 1",
			managementNetwork: mgmtNetwork,
			node: &v1.Node{
				ObjectMeta: metav1.ObjectMeta{
					Name: nodeName,
					Annotations: map[string]string{
						// key: "alpha.kubernetes.io/provided-node-ip",
						api.AnnotationAlphaProvidedIPAddr: network120IP,
					},
				},
			},
			vmi: stubMultusVMI(nic0, mgmtNetwork, []string{networkDefault100IP, network120IP}),
			output: []v1.NodeAddress{
				{Type: v1.NodeExternalIP, Address: networkDefault100IP}, // result follows interface ip listed order
				{Type: v1.NodeInternalIP, Address: network120IP},
				{Type: v1.NodeHostName, Address: nodeName},
			},
		},
		{
			name:              "Priority 1: Provided IP Wins (Multus) 2",
			managementNetwork: mgmtNetwork,
			node: &v1.Node{
				ObjectMeta: metav1.ObjectMeta{
					Name: nodeName,
					Annotations: map[string]string{
						// key: "alpha.kubernetes.io/provided-node-ip",
						api.AnnotationAlphaProvidedIPAddr: network120IP,
					},
				},
			},
			vmi: stubMultusVMI(nic0, mgmtNetwork, []string{network120IP, networkDefault100IP}),
			output: []v1.NodeAddress{
				{Type: v1.NodeInternalIP, Address: network120IP}, // result follows interface ip listed order
				{Type: v1.NodeExternalIP, Address: networkDefault100IP},
				{Type: v1.NodeHostName, Address: nodeName},
			},
		},
		{
			name: "Priority 1: Failure: Invalid Annotation (Strict Mode - mismatch results in all IPs being marked as ExternalIP; no InternalIP)",
			node: &v1.Node{
				ObjectMeta: metav1.ObjectMeta{
					Name: nodeName,
					Annotations: map[string]string{
						// key: "alpha.kubernetes.io/provided-node-ip",
						api.AnnotationAlphaProvidedIPAddr: "invalid-ip-string",
					},
				},
			},
			vmi: stubMultusVMI(nic0, "mgmt", []string{network120IP, networkDefault100IP}),
			output: []v1.NodeAddress{
				{Type: v1.NodeExternalIP, Address: network120IP},
				{Type: v1.NodeExternalIP, Address: networkDefault100IP},
				{Type: v1.NodeHostName, Address: nodeName},
			},
		},

		{
			name:        "Priority 2: CIDR Mode (Strict Filtering), exclude via IP",
			cidrRanges:  subnet130,
			excludeList: []string{network130IPStorage},
			node:        &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: nodeName}},
			vmi:         stubMultusVMI(nic0, "any/net", []string{network130IP, network130IPStorage}),
			output: []v1.NodeAddress{
				{Type: v1.NodeInternalIP, Address: network130IP},
				// {Type: v1.NodeExternalIP, Address: network130IPStorage}, // filtered from external
				{Type: v1.NodeHostName, Address: nodeName},
			},
		},
		{
			name:        "Priority 2: CIDR Mode, exclude via IP prefix",
			excludeList: []string{"192.168.0.0/16"},
			cidrRanges:  "192.168.0.0/16",
			node:        &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: nodeName}},
			vmi:         stubMultusVMI(nic0, "mgmt", []string{networkDefault100IP, network120IP, network130IP, network130IPStorage}),
			output: []v1.NodeAddress{
				{Type: v1.NodeInternalIP, Address: networkDefault100IP}, // only first is marked and others are filtered
				{Type: v1.NodeHostName, Address: nodeName},
			},
		},
		{
			name:       "Priority 2: CIDR Mode, node ip CIDR mismatch, all available IPs are marked as external",
			cidrRanges: subnet200,
			node:       &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: nodeName}},
			vmi:        stubMultusVMI(nic0, "mgmt", []string{networkDefault100IP, network120IP}),
			output: []v1.NodeAddress{
				{Type: v1.NodeExternalIP, Address: networkDefault100IP},
				{Type: v1.NodeExternalIP, Address: network120IP},
				{Type: v1.NodeHostName, Address: nodeName},
			},
		},
		{
			name: "Priority 3: Fallback Discovery (Dual Stack)",
			node: &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: nodeName}},
			vmi:  stubMultusVMI(nic0, "default/none", []string{networkDefault100IP, "fd00::1"}),
			output: []v1.NodeAddress{
				{Type: v1.NodeInternalIP, Address: networkDefault100IP},
				{Type: v1.NodeInternalIP, Address: "fd00::1"},
				{Type: v1.NodeHostName, Address: nodeName},
			},
		},
		{
			name:              "Priority 3: Logic: Exclusion via Node Annotation (Fallback Mode)",
			managementNetwork: mgmtNetwork,
			node: &v1.Node{
				ObjectMeta: metav1.ObjectMeta{
					Name: nodeName,
					Annotations: map[string]string{
						// key: "cloudprovider.harvesterhci.io/additional-internal-ips"
						utils.KeyAdditionalInternalIPs: mustMarshal([]string{network120IP}),
					},
				},
			},
			vmi: stubMultusVMI(nic0, mgmtNetwork, []string{networkDefault100IP, network120IP}),
			output: []v1.NodeAddress{
				{Type: v1.NodeInternalIP, Address: networkDefault100IP},
				// `network120IP` is excluded from InternalIP and ExternalIP
				{Type: v1.NodeHostName, Address: nodeName},
			},
		},
		{
			name: "Robustness: Ignore Pod Networks (Multus Required)",
			node: &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: nodeName}},
			vmi: &kubevirtv1.VirtualMachineInstance{
				Spec: kubevirtv1.VirtualMachineInstanceSpec{
					Networks: []kubevirtv1.Network{
						{Name: "pod", NetworkSource: kubevirtv1.NetworkSource{Pod: &kubevirtv1.PodNetwork{}}},
					},
				},
				Status: kubevirtv1.VirtualMachineInstanceStatus{
					Interfaces: []kubevirtv1.VirtualMachineInstanceNetworkInterface{
						{Name: "pod", IPs: []string{networkDefault100IP}},
					},
				},
			},
			output: []v1.NodeAddress{
				{Type: v1.NodeHostName, Address: nodeName},
			},
		},
		{
			name: "Robustness: Multus network has no IPs (e.g., DHCP pending or qemu-agent down)",
			node: &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: nodeName}},
			// Passing an empty slice of IPs
			vmi: stubMultusVMI(nic0, "mgmt", []string{}),
			output: []v1.NodeAddress{
				{Type: v1.NodeHostName, Address: nodeName},
			},
		},
		{
			name: "Robustness: Multus network has only invalid/loopback IPs",
			node: &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: nodeName}},
			vmi:  stubMultusVMI("nic-1", "mgmt", []string{"127.0.0.1"}),
			output: []v1.NodeAddress{
				{Type: v1.NodeHostName, Address: nodeName},
			},
		},
		{
			name: "Robustness: VMI Status Not Reported Yet",
			node: &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: nodeName}},
			vmi: &kubevirtv1.VirtualMachineInstance{
				ObjectMeta: metav1.ObjectMeta{
					Name:      nodeName,
					Namespace: "no-vmi-status",
				},
				Spec: kubevirtv1.VirtualMachineInstanceSpec{
					Networks: []kubevirtv1.Network{
						{
							Name: "mgmt",
							NetworkSource: kubevirtv1.NetworkSource{
								Multus: &kubevirtv1.MultusNetwork{NetworkName: "mgmt-vlan"},
							},
						},
					},
				},
				// Status exists but is empty or missing the interface entry
				Status: kubevirtv1.VirtualMachineInstanceStatus{
					Interfaces: []kubevirtv1.VirtualMachineInstanceNetworkInterface{},
				},
			},
			output: []v1.NodeAddress{
				{Type: v1.NodeHostName, Address: nodeName},
			},
		},
		{
			name:    "Robustness: Nil VMI",
			node:    &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: nodeName}},
			vmi:     nil,
			wantErr: "VMI is nil",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// simulate a command with input params
			cmd, _ := getCommandAndFlag(tt.managementNetwork, tt.cidrRanges, tt.excludeList)
			cfg := config.Config{}
			err := utils.SyncAndValidateHarvesterConfig(cmd, &cfg)
			if err != nil {
				t.Fatalf("[%s] unexpected error when init command and flag: %v", tt.name, err)
			}
			actual, err := getNodeAddresses(tt.node, tt.vmi, &cfg)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("[%s] expected err %q, got %v", tt.name, tt.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("[%s] unexpected error: %v", tt.name, err)
			}
			if !reflect.DeepEqual(actual, tt.output) {
				t.Errorf("[%s] Mismatch!\nExpected: %+v\nActual:   %+v", tt.name, tt.output, actual)
			}
		})
	}
}

func Test_getManagementNetworks(t *testing.T) {
	// Setup a reusable VMI with mixed network types
	vmi := &kubevirtv1.VirtualMachineInstance{
		ObjectMeta: metav1.ObjectMeta{Name: "test-vmi"},
		Spec: kubevirtv1.VirtualMachineInstanceSpec{
			Networks: []kubevirtv1.Network{
				{
					Name: nic0,
					NetworkSource: kubevirtv1.NetworkSource{
						Multus: &kubevirtv1.MultusNetwork{
							NetworkName: "default/management-vlan",
						},
					},
				},
				{
					Name: "nic-1",
					NetworkSource: kubevirtv1.NetworkSource{
						Multus: &kubevirtv1.MultusNetwork{
							NetworkName: "default/data-vlan",
						},
					},
				},
				{
					Name: "nic-pod",
					NetworkSource: kubevirtv1.NetworkSource{
						Pod: &kubevirtv1.PodNetwork{},
					},
				},
			},
		},
	}

	t.Run("when ManagementNetwork is configured, return only the matching name", func(t *testing.T) {
		newcfg := *config.GetConfig()
		newcfg.ManagementNetwork = "default/management-vlan"
		result := getManagementNetworks(vmi, &newcfg)

		foundCorrect := false
		for _, name := range result {
			if name == nic0 {
				foundCorrect = true
			}
			if name == "" {
				t.Error("found empty string in result; check make([]string, 1) in your function")
			}
		}

		if !foundCorrect || len(result) != 1 {
			t.Fatalf("expected only [nic-0], got %v", result)
		}
	})

	t.Run("when ManagementNetwork is empty, return all multus networks", func(t *testing.T) {
		newcfg := *config.GetConfig()
		newcfg.ManagementNetwork = ""
		result := getManagementNetworks(vmi, &newcfg)

		count := 0
		for _, name := range result {
			if name == nic0 || name == "nic-1" {
				count++
			}
			if name == "nic-pod" {
				t.Error("result contains nic-pod, but it should only contain multus networks")
			}
		}

		if count != 2 {
			t.Errorf("expected 2 multus networks, got %d in result %v", count, result)
		}
	})

	t.Run("return empty list if no multus networks exist", func(t *testing.T) {
		newcfg := *config.GetConfig()
		newcfg.ManagementNetwork = ""

		vmiPodOnly := &kubevirtv1.VirtualMachineInstance{
			Spec: kubevirtv1.VirtualMachineInstanceSpec{
				Networks: []kubevirtv1.Network{
					{
						Name: "only-pod",
						NetworkSource: kubevirtv1.NetworkSource{
							Pod: &kubevirtv1.PodNetwork{},
						},
					},
				},
			},
		}

		result := getManagementNetworks(vmiPodOnly, &newcfg)
		if len(result) != 0 {
			t.Errorf("expected 0 networks, got %d: %v", len(result), result)
		}
	})
}

func Test_resolveNodeIPs(t *testing.T) {
	const (
		v4Str1  = "10.0.0.5"
		v4Str2  = "10.0.0.10"
		v6Str1  = "fd00::5"
		extStr1 = "1.1.1.1"
		extStr2 = "99.99.99.99"
	)

	var (
		v4Prefix = netip.MustParsePrefix("10.0.0.0/24")
		v6Prefix = netip.MustParsePrefix("fd00::/64")

		v4Addr1Prefix = netip.MustParsePrefix(v4Str1 + "/32")
		v4Addr2Prefix = netip.MustParsePrefix(v4Str2 + "/32")

		v4PrefixList  = []netip.Prefix{v4Prefix}
		dualStackList = []netip.Prefix{v4Prefix, v6Prefix}
	)

	v4addr1 := netip.MustParseAddr(v4Str1)
	v4addr2 := netip.MustParseAddr(v4Str2)
	v6addr := netip.MustParseAddr(v6Str1)
	extAddr := netip.MustParseAddr(extStr1)

	tests := []struct {
		name     string
		ips      []netip.Addr
		ctx      AddressContext
		expected []v1.NodeAddress
	}{
		{
			name: "Priority 1: ModeProvidedIP (Strict Match)",
			ips:  []netip.Addr{v4addr1, v4addr2},
			ctx: AddressContext{
				Mode:               ModeProvidedIP,
				ProvidedIP:         v4Str2,
				NodeIPCIDRPrefixes: v4PrefixList,
			},
			expected: []v1.NodeAddress{
				{Type: v1.NodeExternalIP, Address: v4Str1},
				{Type: v1.NodeInternalIP, Address: v4Str2},
			},
		},
		{
			name: "Priority 2: ModeNodeIPCIDR (Multi-IP Policy)",
			ips:  []netip.Addr{v4addr1, v4addr2, v6addr, extAddr},
			ctx: AddressContext{
				Mode:               ModeNodeIPCIDR,
				NodeIPCIDRPrefixes: dualStackList,
			},
			expected: []v1.NodeAddress{
				{Type: v1.NodeInternalIP, Address: v4Str1},
				{Type: v1.NodeExternalIP, Address: v4Str2}, // second IP on the same CIDR is still treated as external
				{Type: v1.NodeInternalIP, Address: v6Str1},
				{Type: v1.NodeExternalIP, Address: extStr1},
			},
		},
		{
			name: "Priority 2: ModeNodeIPCIDR (Multi-IP Policy), filter v4addr2",
			ips:  []netip.Addr{v4addr1, v4addr2, v6addr, extAddr},
			ctx: AddressContext{
				Mode:                  ModeNodeIPCIDR,
				NodeIPCIDRPrefixes:    dualStackList,
				NodeExcludeIPPrefixes: []netip.Prefix{v4Addr2Prefix},
			},
			expected: []v1.NodeAddress{
				{Type: v1.NodeInternalIP, Address: v4Str1},
				// {Type: v1.NodeExternalIP, Address: v4Str2}, // second IP is not exposed
				{Type: v1.NodeInternalIP, Address: v6Str1},
				{Type: v1.NodeExternalIP, Address: extStr1},
			},
		},
		{
			name: "Priority 2: ModeNodeIPCIDR (Multi-IP Policy), cannot filter internalIP v4addr1",
			ips:  []netip.Addr{v4addr1, v4addr2, v6addr, extAddr},
			ctx: AddressContext{
				Mode:                  ModeNodeIPCIDR,
				NodeIPCIDRPrefixes:    dualStackList,
				NodeExcludeIPPrefixes: []netip.Prefix{v4Addr1Prefix},
			},
			expected: []v1.NodeAddress{
				{Type: v1.NodeInternalIP, Address: v4Str1}, // cannot filter internal IP
				{Type: v1.NodeExternalIP, Address: v4Str2},
				{Type: v1.NodeInternalIP, Address: v6Str1},
				{Type: v1.NodeExternalIP, Address: extStr1},
			},
		},
		{
			name: "Priority 3: ModeFallback (First-Win)",
			ips:  []netip.Addr{v4addr1, v4addr2, v6addr},
			ctx: AddressContext{
				Mode: ModeFallback,
			},
			expected: []v1.NodeAddress{
				{Type: v1.NodeInternalIP, Address: v4Str1},
				{Type: v1.NodeExternalIP, Address: v4Str2},
				{Type: v1.NodeInternalIP, Address: v6Str1},
			},
		},
		{
			name: "Legacy Masking: filterByMask in Fallback Mode",
			ips:  []netip.Addr{v4addr1, v4addr2},
			ctx: AddressContext{
				Mode:           ModeFallback,
				LegacyExcludes: []string{v4Str2},
			},
			expected: []v1.NodeAddress{
				{Type: v1.NodeInternalIP, Address: v4Str1},
			},
		},
		{
			name: "ModeProvidedIP: Invalid IP provided",
			ips:  []netip.Addr{v4addr1},
			ctx: AddressContext{
				Mode:       ModeProvidedIP,
				ProvidedIP: extStr2,
			},
			expected: []v1.NodeAddress{
				{Type: v1.NodeExternalIP, Address: v4Str1},
			},
		},
		{
			name: "Edge Case: Empty Input IPs",
			ips:  []netip.Addr{},
			ctx: AddressContext{
				Mode:               ModeNodeIPCIDR,
				NodeIPCIDRPrefixes: v4PrefixList, // Reused
			},
			expected: []v1.NodeAddress{},
		},
		{
			name: "Failure Case: ModeNodeIPCIDR with No Matching IPs as internal",
			ips:  []netip.Addr{extAddr},
			ctx: AddressContext{
				Mode:               ModeNodeIPCIDR,
				NodeIPCIDRPrefixes: v4PrefixList, // Reused
			},
			expected: []v1.NodeAddress{
				{Type: v1.NodeExternalIP, Address: extStr1},
			},
		},
		{
			name: "Failure Case: ModeProvidedIP with Family Mismatch",
			ips:  []netip.Addr{v6addr},
			ctx: AddressContext{
				Mode:       ModeProvidedIP,
				ProvidedIP: v4Str1,
			},
			expected: []v1.NodeAddress{
				{Type: v1.NodeExternalIP, Address: v6Str1},
			},
		},
		{
			name: "Logic Case: InternalIP Protection (Masking)",
			ips:  []netip.Addr{v4addr1},
			ctx: AddressContext{
				Mode:           ModeFallback,
				LegacyExcludes: []string{v4Str1},
			},
			expected: []v1.NodeAddress{
				{Type: v1.NodeInternalIP, Address: v4Str1},
			},
		},
		{
			name: "Edge Case: ModeFallback with Multiple Families",
			ips:  []netip.Addr{v4addr1, v4addr2, v6addr},
			ctx:  AddressContext{Mode: ModeFallback},
			expected: []v1.NodeAddress{
				{Type: v1.NodeInternalIP, Address: v4Str1},
				{Type: v1.NodeExternalIP, Address: v4Str2},
				{Type: v1.NodeInternalIP, Address: v6Str1},
			},
		},
		{
			name: "Failure Case: ModeNodeIPCIDR with empty prefix list",
			ips:  []netip.Addr{v4addr1},
			ctx: AddressContext{
				Mode:               ModeNodeIPCIDR,
				NodeIPCIDRPrefixes: []netip.Prefix{}, // Explicitly empty
			},
			expected: []v1.NodeAddress{
				{Type: v1.NodeExternalIP, Address: v4Str1},
			},
		},
		{
			name:     "Unknown mode, return nil",
			ips:      []netip.Addr{v4addr1},
			ctx:      AddressContext{},
			expected: []v1.NodeAddress{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			candidates := resolveNodeIPs(tt.ips, &tt.ctx)
			actual := candidates.ToNodeAddresses()

			if !reflect.DeepEqual(actual, tt.expected) {
				t.Errorf("resolveNodeIPs() [%s] failed\nGot:  %v\nWant: %v", tt.name, actual, tt.expected)
			}
		})
	}
}

func Test_getNodeVMName(t *testing.T) {
	tests := []struct {
		name                  string
		initialMapData        map[string]string
		nodeName              string
		expectedRetName       string
		disableHostnameLookup bool
		disableNodeNameLabel  bool
	}{
		{
			name: "1. Key exists in map, returns mapped VM name",
			initialMapData: map[string]string{
				"node-1": "vm-custom-1",
			},
			nodeName:        "node-1",
			expectedRetName: "vm-custom-1",
		},
		{
			name: "2. Key exists in map with multiple entries, returns correct VM name",
			initialMapData: map[string]string{
				"node-1": "vm-custom-1",
				"node-2": "vm-custom-2",
			},
			nodeName:        "node-2",
			expectedRetName: "vm-custom-2",
		},
		{
			name:            "3. Key does not exist in map, returns original node name",
			initialMapData:  nil,
			nodeName:        "node-3",
			expectedRetName: "node-3",
		},
		{
			name: "4. Both hostname lookup and guest node name label are disabled, always returns node name",
			initialMapData: map[string]string{
				"node-4": "vm-custom-4",
				"node-5": "vm-custom-5",
			},
			nodeName:              "node-4",
			expectedRetName:       "node-4",
			disableHostnameLookup: true,
			disableNodeNameLabel:  true,
		},
		{
			name: "5. Hostname lookup is disabled but guest node name label is enabled, returns mapped VM name",
			initialMapData: map[string]string{
				"node-5": "vm-custom-5",
			},
			nodeName:              "node-5",
			expectedRetName:       "vm-custom-5",
			disableHostnameLookup: true,
			disableNodeNameLabel:  false,
		},
		{
			name: "6. Guest node name label is disabled but hostname lookup is enabled, returns mapped VM name",
			initialMapData: map[string]string{
				"node-6": "vm-custom-6",
			},
			nodeName:              "node-6",
			expectedRetName:       "vm-custom-6",
			disableHostnameLookup: false,
			disableNodeNameLabel:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			im := &instanceManager{
				nodeToVMName: &sync.Map{},
			}
			// inject data anyway for test
			for k, v := range tt.initialMapData {
				im.nodeToVMName.Store(k, v)
			}
			oldHostnameLookup := config.GetConfig().DisableHostnameLookup
			config.GetConfig().DisableHostnameLookup = tt.disableHostnameLookup
			defer func() { config.GetConfig().DisableHostnameLookup = oldHostnameLookup }()

			oldNodeNameLabel := config.GetConfig().DisableGuestNodeNameLabel
			config.GetConfig().DisableGuestNodeNameLabel = tt.disableNodeNameLabel
			defer func() { config.GetConfig().DisableGuestNodeNameLabel = oldNodeNameLabel }()

			retName := im.getNodeVMName(tt.nodeName)

			if retName != tt.expectedRetName {
				t.Errorf("getNodeVMName() = %q, expected %q", retName, tt.expectedRetName)
			}
		})
	}
}

func Test_getVM(t *testing.T) {
	vm := func(name string) kubevirtv1.VirtualMachine {
		return kubevirtv1.VirtualMachine{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNamespace}}
	}
	vmWithLabel := func(name, nodeName string) kubevirtv1.VirtualMachine {
		return kubevirtv1.VirtualMachine{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: testNamespace,
				Labels: map[string]string{
					utils.LabelKeyGuestNodeNameOnVM: nodeName,
				},
			},
		}
	}

	tests := []struct {
		name                  string
		vms                   []kubevirtv1.VirtualMachine
		initialMapData        map[string]string
		nodeName              string
		disableHostnameLookup bool
		disableNodeNameLabel  bool
		expectedVM            string
		expectNotFound        bool
		expectMapVal          string
	}{
		{
			name:           "1. Node is in the lookup map, VM name differs from the node name",
			vms:            []kubevirtv1.VirtualMachine{vm("wintest2-win2-qnrbd-df2sf")},
			initialMapData: map[string]string{"wintest2-90cdf2": "wintest2-win2-qnrbd-df2sf"},
			nodeName:       "wintest2-90cdf2",
			expectedVM:     "wintest2-win2-qnrbd-df2sf",
		},
		{
			name:       "2. Node is not in the lookup map, falls back to the VM named after the node",
			vms:        []kubevirtv1.VirtualMachine{vm("node-a")},
			nodeName:   "node-a",
			expectedVM: "node-a",
		},
		{
			name:           "3. Node is not in the lookup map and no VM has its name",
			vms:            []kubevirtv1.VirtualMachine{vm("other-vm")},
			nodeName:       "node-b",
			expectNotFound: true,
		},
		{
			name: "4. Hostname lookup and guest node name label are disabled, the VM named after the node is used",
			vms:  []kubevirtv1.VirtualMachine{vm("node-c"), vm("vm-custom-c")},
			initialMapData: map[string]string{
				"node-c": "vm-custom-c",
			},
			nodeName:              "node-c",
			disableHostnameLookup: true,
			disableNodeNameLabel:  true,
			expectedVM:            "node-c",
		},
		{
			name: "5. Hostname lookup is disabled but guest node name label is enabled, the mapped VM is used",
			vms:  []kubevirtv1.VirtualMachine{vm("node-d"), vm("vm-custom-d")},
			initialMapData: map[string]string{
				"node-d": "vm-custom-d",
			},
			nodeName:              "node-d",
			disableHostnameLookup: true,
			disableNodeNameLabel:  false,
			expectedVM:            "vm-custom-d",
		},
		{
			name: "6. Guest node name label is disabled but hostname lookup is enabled, the mapped VM is used",
			vms:  []kubevirtv1.VirtualMachine{vm("node-e"), vm("vm-custom-e")},
			initialMapData: map[string]string{
				"node-e": "vm-custom-e",
			},
			nodeName:              "node-e",
			disableHostnameLookup: false,
			disableNodeNameLabel:  true,
			expectedVM:            "vm-custom-e",
		},
		{
			name:         "7. Node is not in lookup map (stopped VM after restart), resolved by guest node name label and cached",
			vms:          []kubevirtv1.VirtualMachine{vmWithLabel("wintest2-win2-qnrbd-df2sf", "wintest2-90cdf2")},
			nodeName:     "wintest2-90cdf2",
			expectedVM:   "wintest2-win2-qnrbd-df2sf",
			expectMapVal: "wintest2-win2-qnrbd-df2sf",
		},
		{
			name:                 "8. Node is not in lookup map, guest node name label is disabled, VM cannot be resolved by label",
			vms:                  []kubevirtv1.VirtualMachine{vmWithLabel("wintest2-win2-qnrbd-df2sf", "wintest2-90cdf2")},
			nodeName:             "wintest2-90cdf2",
			disableNodeNameLabel: true,
			expectNotFound:       true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oldHostnameLookup := config.GetConfig().DisableHostnameLookup
			config.GetConfig().DisableHostnameLookup = tt.disableHostnameLookup
			defer func() { config.GetConfig().DisableHostnameLookup = oldHostnameLookup }()

			oldNodeNameLabel := config.GetConfig().DisableGuestNodeNameLabel
			config.GetConfig().DisableGuestNodeNameLabel = tt.disableNodeNameLabel
			defer func() { config.GetConfig().DisableGuestNodeNameLabel = oldNodeNameLabel }()

			im := &instanceManager{
				vmClient:     fakeclients.NewVMClient(tt.vms),
				nodeToVMName: &sync.Map{},
				namespace:    testNamespace,
			}
			for k, v := range tt.initialMapData {
				im.nodeToVMName.Store(k, v)
			}

			got, err := im.getVM(&v1.Node{ObjectMeta: metav1.ObjectMeta{Name: tt.nodeName}})
			if tt.expectNotFound {
				if !apierrors.IsNotFound(err) {
					t.Fatalf("expected not found, got vm %v err %v", got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Name != tt.expectedVM {
				t.Fatalf("getVM() = %q, expected %q", got.Name, tt.expectedVM)
			}

			if tt.expectMapVal != "" {
				if val, ok := im.nodeToVMName.Load(tt.nodeName); !ok || val != tt.expectMapVal {
					t.Fatalf("expected nodeToVMName to be populated with %q -> %q, got ok=%v, val=%v", tt.nodeName, tt.expectMapVal, ok, val)
				}
			}
		})
	}
}

func Test_InstanceExistsAndShutdown_StoppedVM(t *testing.T) {
	nodeName := "wintest2-90cdf2"
	vmName := "wintest2-win2-qnrbd-df2sf"

	stoppedVM := kubevirtv1.VirtualMachine{
		ObjectMeta: metav1.ObjectMeta{
			Name:      vmName,
			Namespace: testNamespace,
			Labels: map[string]string{
				utils.LabelKeyGuestNodeNameOnVM: nodeName,
			},
		},
		Status: kubevirtv1.VirtualMachineStatus{
			Ready: false,
		},
	}

	node := &v1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: nodeName,
		},
	}

	// Empty nodeToVMName simulates CCM restart while VM is stopped
	im := &instanceManager{
		vmClient:     fakeclients.NewVMClient([]kubevirtv1.VirtualMachine{stoppedVM}),
		nodeToVMName: &sync.Map{},
		namespace:    testNamespace,
	}

	exists, err := im.InstanceExists(context.Background(), node)
	if err != nil {
		t.Fatalf("unexpected error from InstanceExists: %v", err)
	}
	if !exists {
		t.Fatalf("expected InstanceExists to be true for stopped VM, got false")
	}

	shutdown, err := im.InstanceShutdown(context.Background(), node)
	if err != nil {
		t.Fatalf("unexpected error from InstanceShutdown: %v", err)
	}
	if !shutdown {
		t.Fatalf("expected InstanceShutdown to be true for stopped VM, got false")
	}
}

func Test_InstanceExists_DeletedVM(t *testing.T) {
	nodeName := "wintest2-90cdf2"

	// Another VM carries a different node name label, so no VM matches this node.
	otherVM := kubevirtv1.VirtualMachine{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "other-vm",
			Namespace: testNamespace,
			Labels: map[string]string{
				utils.LabelKeyGuestNodeNameOnVM: "other-node",
			},
		},
	}
	node := &v1.Node{ObjectMeta: metav1.ObjectMeta{Name: nodeName}}

	im := &instanceManager{
		vmClient:     fakeclients.NewVMClient([]kubevirtv1.VirtualMachine{otherVM}),
		nodeToVMName: &sync.Map{},
		namespace:    testNamespace,
	}

	exists, err := im.InstanceExists(context.Background(), node)
	if err != nil {
		t.Fatalf("unexpected error from InstanceExists: %v", err)
	}
	if exists {
		t.Fatalf("expected InstanceExists to be false for a deleted VM, got true")
	}
}
