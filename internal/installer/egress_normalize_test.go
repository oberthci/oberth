package installer

import (
	"reflect"
	"testing"
)

func TestEgressNormalizePreservesDestinationOrderAndDedup(t *testing.T) {
	network := egressNetwork{
		APIServers: []networkDestination{
			{CIDR: "203.0.113.10/32", Port: 6443},
			{CIDR: "2001:db8::10/128", Port: 6443},
			{CIDR: "203.0.113.10/32", Port: 443},
			{CIDR: "203.0.113.10/32", Port: 6443},
		},
		IPv4Except: []string{"203.0.113.11/32", "203.0.113.10/32", "203.0.113.11/32"},
		IPv6Except: []string{"2001:db8::11/128", "2001:db8::10/128", "2001:db8::11/128"},
	}
	want := egressNetwork{
		APIServers: []networkDestination{{CIDR: "2001:db8::10/128", Port: 6443}, {CIDR: "203.0.113.10/32", Port: 443}, {CIDR: "203.0.113.10/32", Port: 6443}},
		IPv4Except: []string{"203.0.113.10/32", "203.0.113.11/32"},
		IPv6Except: []string{"2001:db8::10/128", "2001:db8::11/128"},
	}
	backing := network.APIServers
	network.normalize()
	if !reflect.DeepEqual(network, want) {
		t.Fatal("normalization changed address/port ordering or deduplication", network)
	}
	if backing[len(network.APIServers)] != (networkDestination{}) {
		t.Fatal("compaction retained the discarded tail")
	}
	network.normalize()
	if !reflect.DeepEqual(network, want) {
		t.Fatal("normalization is not idempotent", network)
	}
	for _, empty := range []egressNetwork{{}, {APIServers: []networkDestination{}}} {
		wasNil := empty.APIServers == nil
		empty.normalize()
		if (empty.APIServers == nil) != wasNil {
			t.Fatal("empty destination representation changed")
		}
	}
}
