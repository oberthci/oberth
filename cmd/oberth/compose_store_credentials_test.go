//go:build linux || darwin

package main

import (
	"strings"
	"testing"
)

func TestConditionStoreFailureOmitsCredentialBanner(t *testing.T) {
	out := conditionStoreFailure(t, `
printf 'Unseal Key: fixture-unseal-material\nRoot Token: fixture-root-material\n'
printf 'token=fixture-assigned-token\nkey: fixture-assigned-key\n' >&2
echo 'listener startup refused' >&2
exit 23`)
	for _, forbidden := range []string{"fixture-", "Root Token", "Unseal Key", "token=", "key:"} {
		if strings.Contains(string(out), forbidden) {
			t.Fatal("startup failure disclosed a credential line")
		}
	}
	if !strings.Contains(string(out), "exit status 23") || !strings.Contains(string(out), "listener startup refused") {
		t.Fatal("startup failure lost its status or useful error")
	}
}

func TestConditionStoreOutputOmitsFragmentedCredentials(t *testing.T) {
	for _, line := range []string{
		"Root Token: fixture-root-material\n",
		"Unseal Key: fixture-unseal-material\n",
		"token=fixture-assigned-token\n",
		"key: fixture-assigned-key\n",
		`{"Token" : "fixture-json-token"}` + "\n",
		"BAO_TOKEN = fixture-environment-token\n",
		"Unseal Key: fixture-unterminated-key",
	} {
		// Exercise a split inside the value first, then every byte boundary.
		splits := []int{strings.Index(line, "fixture-") + len("fixture-")}
		for split := 1; split < len(line); split++ {
			splits = append(splits, split)
		}
		for _, split := range splits {
			var output conditionStoreOutput
			writeConditionStoreOutput(t, &output, line[:split], line[split:])
			if len(output.data) != 0 || output.String() != "" {
				t.Fatal("fragmented credential reached the diagnostic tail")
			}
		}
	}
}

func TestConditionStoreOutputOmitsCredentialsAtTruncationBoundary(t *testing.T) {
	for _, parts := range [][]string{
		{"Root Token: " + strings.Repeat("x", conditionStoreOutputLimit), "fixture-boundary-token\n"},
		{"Unseal Key: " + strings.Repeat("x", conditionStoreOutputLimit-16), "fixture-boundary-key\n"},
		{strings.Repeat("x", conditionStoreOutputLimit+1), "token=fixture-late-token\n"},
		{strings.Repeat("x", conditionStoreOutputLimit-3), "ke", "y: fixture-boundary-key\n"},
		{strings.Repeat("padding\n", conditionStoreOutputLimit/8+1), "Root Token: fixture-rolling-boundary-token\n"},
		{"Root Token: " + strings.Repeat("x", conditionStoreOutputLimit), "fixture-unterminated-token"},
	} {
		var output conditionStoreOutput
		writeConditionStoreOutput(t, &output, "safe preceding error\n")
		writeConditionStoreOutput(t, &output, parts...)
		if strings.Contains(output.String(), "fixture-") || strings.Contains(string(output.data), "fixture-") {
			t.Fatal("truncation retained credential material without its label")
		}
		// Start a new line after an unterminated discarded line.
		writeConditionStoreOutput(t, &output, "\nlistener startup refused\n")
		if !strings.Contains(output.String(), "listener startup refused") || len(output.data) > conditionStoreOutputLimit {
			t.Fatal("discarding a credential lost the next error or exceeded the tail bound")
		}
	}
}

func writeConditionStoreOutput(t *testing.T, output *conditionStoreOutput, parts ...string) {
	t.Helper()
	for _, part := range parts {
		n, err := output.Write([]byte(part))
		if err != nil || n != len(part) {
			t.Fatal("could not capture store output", n, err)
		}
	}
}
