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
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
)

// EgressDrift keeps the visible remedy bounded while preserving expanded facts.
type EgressDrift struct {
	Remedy string
	Detail string
}

// RunEgressDrift inspects the installed policy without changing cluster state.
// An absent policy is the supported --no-egress choice.
func RunEgressDrift(ctx context.Context, client kubernetes.Interface, namespace string) (EgressDrift, error) {
	policy, err := client.NetworkingV1().NetworkPolicies(namespace).Get(ctx, "oberth-egress", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return EgressDrift{}, nil
	}
	if err != nil {
		return EgressDrift{}, err
	}
	var live egressNetwork
	if err := apiEndpoints(ctx, client, &live); err != nil {
		return EgressDrift{}, err
	}
	live.normalize()
	if len(live.APIServers) == 0 {
		return EgressDrift{}, networkProblem()
	}
	api, exceptions, internet := egressPolicyAddresses(policy)
	for _, destination := range live.APIServers {
		if !hasAPIDestination(api, destination) {
			return egressAddressRemedy("API", apiAddresses(api), apiAddresses(live.APIServers), strings.Split(destination.CIDR, "/")[0]), nil
		}
		if needsEgressException(internet, destination.CIDR) && !egressPolicyExcludes(exceptions, destination.CIDR) {
			return egressAddressRemedy("API", hostAddresses(exceptions), apiAddresses(live.APIServers), strings.Split(destination.CIDR, "/")[0]), nil
		}
	}
	if len(internet) == 0 {
		return EgressDrift{}, nil
	}
	return nodeEgressDrift(ctx, client, exceptions, internet)
}

func egressPolicyAddresses(policy *networkingv1.NetworkPolicy) ([]networkDestination, []string, []string) {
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
			if prefix.Bits() == 0 && (len(rule.Ports) == 0 || len(peer.IPBlock.Except) != 0) {
				internet = append(internet, egressInternetRange(peer.IPBlock.CIDR))
				exceptions = append(exceptions, peer.IPBlock.Except...)
			}
			if prefix.Bits() != prefix.Addr().BitLen() {
				continue
			}
			for _, port := range policyAPIPorts(rule.Ports) {
				api = append(api, networkDestination{CIDR: prefix.String(), Port: port})
			}
		}
	}
	return api, exceptions, internet
}

func policyAPIPorts(ports []networkingv1.NetworkPolicyPort) []int32 {
	var matches []int32
	for _, port := range ports {
		if port.Port == nil || port.Port.Type != intstr.Int || port.Protocol != nil && *port.Protocol != corev1.ProtocolTCP {
			continue
		}
		matches = append(matches, port.Port.IntVal)
	}
	return matches
}

func nodeEgressDrift(ctx context.Context, client kubernetes.Interface, exceptions []string, internet []string) (EgressDrift, error) {
	nodes, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return EgressDrift{}, err
	}
	var live egressNetwork
	for _, node := range nodes.Items {
		if err = live.excludeNodeAddresses(node); err != nil {
			return EgressDrift{}, err
		}
	}
	addresses := append(live.IPv4Except, live.IPv6Except...)
	for _, address := range addresses {
		if needsEgressException(internet, address) && !egressPolicyExcludes(exceptions, address) {
			return egressAddressRemedy("nodes", hostAddresses(exceptions), hostAddresses(addresses), strings.Split(address, "/")[0]), nil
		}
	}
	return EgressDrift{}, nil
}

func egressPolicyExcludes(exceptions []string, host string) bool {
	address, err := netip.ParseAddr(strings.Split(host, "/")[0])
	return err == nil && egressPrefixesContain(exceptions, address)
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
	return normalizeEgressAddresses(addresses)
}

func egressAddressRemedy(kind string, policy, live []string, current string) EgressDrift {
	full := fmt.Sprintf("%s policy [%s]; live [%s]; run oberth upgrade.", kind, strings.Join(policy, ", "), strings.Join(live, ", "))
	if len(full) <= 120 {
		return EgressDrift{Remedy: full}
	}
	previous := "none"
	if len(policy) != 0 {
		previous = policy[0]
	}
	for _, address := range policy {
		if strings.Contains(address, ":") == strings.Contains(current, ":") {
			previous = address
			if !slices.Contains(live, address) {
				break
			}
		}
	}
	return EgressDrift{Remedy: fmt.Sprintf("%s policy %s; live %s; run oberth upgrade.", kind, previous, current), Detail: full}
}

func hasAPIDestination(api []networkDestination, target networkDestination) bool {
	for _, address := range api {
		if address == target {
			return true
		}
	}
	return false
}
