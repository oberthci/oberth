package main

import (
	"encoding/json"
	"errors"
	"net/netip"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
)

type egressDestinations struct{ entries []any }

type egressDestination struct {
	CIDR      *string `json:"cidr"`
	Namespace *string `json:"namespace"`
	Port      int     `json:"port"`
	Protocol  string  `json:"protocol"`
}

func (e egressDestination) destination() (string, string) {
	if e.Namespace != nil && e.CIDR == nil && len(validation.IsDNS1123Label(*e.Namespace)) == 0 {
		return "namespace", *e.Namespace
	}
	if e.CIDR != nil && e.Namespace == nil {
		if prefix, err := netip.ParsePrefix(*e.CIDR); err == nil && prefix == prefix.Masked() {
			return "cidr", *e.CIDR
		}
	}
	return "", ""
}

func (v *egressDestinations) String() string {
	if v == nil || v.entries == nil {
		return "[]"
	}
	raw, _ := json.Marshal(v.entries)
	return string(raw)
}

func (v *egressDestinations) Set(raw string) error {
	var entries []egressDestination
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if len(raw) > 32<<10 || !json.Valid([]byte(raw)) || decoder.Decode(&entries) != nil || entries == nil || len(entries) > 128 {
		return errors.New("use a JSON array with cidr or namespace, port and protocol")
	}
	next := make([]any, 0, len(entries))
	for _, entry := range entries {
		key, value := entry.destination()
		if key == "" || entry.Port < 1 || entry.Port > 65535 || (entry.Protocol != "TCP" && entry.Protocol != "UDP") {
			return errors.New("use one canonical CIDR or namespace, port 1 to 65535 and TCP or UDP")
		}
		next = append(next, map[string]any{key: value, "port": entry.Port, "protocol": entry.Protocol})
	}
	v.entries = next
	return nil
}

type clusterCIDRs struct{ entries []string }

func (v *clusterCIDRs) String() string {
	if v == nil || v.entries == nil {
		return "[]"
	}
	raw, _ := json.Marshal(v.entries)
	return string(raw)
}
func (v *clusterCIDRs) Set(raw string) error {
	var entries []string
	if json.Unmarshal([]byte(raw), &entries) != nil || entries == nil || len(entries) > 128 {
		return errors.New("use a JSON array of cluster Pod and Service CIDRs")
	}
	for _, value := range entries {
		prefix, err := netip.ParsePrefix(value)
		if err != nil || prefix != prefix.Masked() || prefix.Bits() == 0 {
			return errors.New("use canonical cluster Pod and Service CIDRs")
		}
	}
	v.entries = entries
	return nil
}
