package main

import (
	"bytes"
	"github.com/oberthci/oberth/internal/installer"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func TestRVHintsInstallApplyRoundTrip(t *testing.T) {
	flags := installationFlags("install")
	args := []string{"--context=chosen context with 'quotes'", "--chart=../../charts/oberth", "--namespace=oberth", "--dry-run", "--yes", "--source-pin=consumer=producer", "--source-pin=other=source", "--web-url=https://one.example", "--web-url=https://two.example"}
	if err := flags.Parse(args); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	_, err := installationApproval(t.Context(), installationReview{plan: &installer.Plan{}, request: installationRequest{name: "install", flags: flags}}, strings.NewReader(""), &out)
	if err != nil {
		t.Fatal(err)
	}
	_, command, ok := strings.Cut(out.String(), "Nothing was changed. Apply with: ")
	if !ok {
		t.Fatal(out.String())
	}
	command = strings.TrimSpace(command)
	if strings.Contains(command, "--dry-run") || strings.Count(command, "--yes") != 1 {
		t.Fatal(command)
	}
	script := "oberth() { printf '%s\\000' \"$@\"; }; " + command
	raw, err := exec.Command("sh", "-c", script).Output()
	if err != nil {
		t.Fatal(err)
	}
	words := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
	replay := installationFlags("install")
	if err := replay.Parse(words[1:]); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"context", "source-pin", "web-url"} {
		if !reflect.DeepEqual(flags.Lookup(name).Value, replay.Lookup(name).Value) {
			t.Errorf("%s changed: %#v -> %#v", name, flags.Lookup(name).Value, replay.Lookup(name).Value)
		}
	}
}
