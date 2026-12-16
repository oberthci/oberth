package installer

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// RunEgressDrift inspects the installed policy without changing cluster state.
// An absent policy is the supported --no-egress choice.
func RunEgressDrift(ctx context.Context, client kubernetes.Interface, namespace string) (string, error) {
	policy, err := client.NetworkingV1().NetworkPolicies(namespace).Get(ctx, "oberth-egress", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	endpoints, err := client.DiscoveryV1().EndpointSlices("default").List(ctx, metav1.ListOptions{LabelSelector: "kubernetes.io/service-name=kubernetes"})
	if err != nil {
		return "", err
	}
	var live egressNetwork
	for _, endpoint := range endpoints.Items {
		if _, err = live.apiSlice(endpoint); err != nil {
			return "", err
		}
	}
	live.normalize()
	if len(live.APIServers) == 0 {
		return "", networkProblem()
	}
	api, exceptions, internet := egressPolicyAddresses(policy, live.APIServers)
	for _, destination := range live.APIServers {
		if !hasAPIDestination(api, destination) {
			return egressAddressRemedy("API", apiAddresses(api), apiAddresses(live.APIServers)), nil
		}
		if needsEgressException(internet, destination.CIDR) && !slices.Contains(exceptions, destination.CIDR) {
			return egressAddressRemedy("API exceptions", hostAddresses(exceptions), apiAddresses(live.APIServers)), nil
		}
	}
	if len(internet) == 0 {
		return "", nil
	}
	return nodeEgressDrift(ctx, client, exceptions, internet)
}

func egressPolicyAddresses(policy *networkingv1.NetworkPolicy, live []networkDestination) ([]networkDestination, []string, []string) {
	var api []networkDestination
	var exceptions []string
	var internet []string
	for _, rule := range policy.Spec.Egress {
		for _, peer := range rule.To {
			if peer.IPBlock == nil {
				continue
			}
			prefix, err := netip.ParsePrefix(peer.IPBlock.CIDR)
			if err != nil {
				continue
			}
			if prefix.Bits() == 0 {
				internet = append(internet, egressInternetRange(peer.IPBlock.CIDR))
				exceptions = append(exceptions, peer.IPBlock.Except...)
			}
			if prefix.Bits() != prefix.Addr().BitLen() {
				continue
			}
			for _, port := range policyAPIPorts(rule.Ports, live) {
				api = append(api, networkDestination{CIDR: prefix.String(), Port: port})
			}
		}
	}
	return api, exceptions, internet
}

func policyAPIPorts(ports []networkingv1.NetworkPolicyPort, live []networkDestination) []int32 {
	var matches []int32
	for _, port := range ports {
		if port.Port == nil || port.Protocol != nil && *port.Protocol != corev1.ProtocolTCP {
			continue
		}
		for _, target := range live {
			if port.Port.IntVal == target.Port {
				matches = append(matches, target.Port)
			}
		}
	}
	return matches
}

func nodeEgressDrift(ctx context.Context, client kubernetes.Interface, exceptions []string, internet []string) (string, error) {
	nodes, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return "", err
	}
	var live egressNetwork
	for _, node := range nodes.Items {
		if err = live.excludeNodeAddresses(node); err != nil {
			return "", err
		}
	}
	addresses := append(live.IPv4Except, live.IPv6Except...)
	for _, address := range addresses {
		if needsEgressException(internet, address) && !slices.Contains(exceptions, address) {
			return egressAddressRemedy("nodes", hostAddresses(exceptions), hostAddresses(addresses)), nil
		}
	}
	return "", nil
}

func needsEgressException(internet []string, host string) bool {
	return slices.Contains(internet, egressInternetRange(host))
}

func egressInternetRange(host string) string {
	if strings.Contains(host, ":") {
		return "::/0"
	}
	return "0.0.0.0/0"
}

func apiAddresses(destinations []networkDestination) []string {
	var addresses []string
	for _, destination := range destinations {
		addresses = append(addresses, destination.CIDR)
	}
	return hostAddresses(addresses)
}

func hostAddresses(prefixes []string) []string {
	var addresses []string
	for _, raw := range prefixes {
		prefix, err := netip.ParsePrefix(raw)
		if err == nil && prefix.Bits() == prefix.Addr().BitLen() {
			addresses = append(addresses, prefix.Addr().String())
		}
	}
	return addresses
}

func egressAddressRemedy(kind string, policy, live []string) string {
	slices.Sort(policy)
	slices.Sort(live)
	return fmt.Sprintf("%s policy [%s]; live [%s]; run oberth upgrade.", kind, strings.Join(slices.Compact(policy), ", "), strings.Join(slices.Compact(live), ", "))
}

func hasAPIDestination(api []networkDestination, target networkDestination) bool {
	for _, address := range api {
		if address == target {
			return true
		}
	}
	return false
}
