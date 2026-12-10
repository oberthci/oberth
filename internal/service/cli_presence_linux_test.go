package service_test

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

func TestCLIAndMCPLeasesWithPodHostname(t *testing.T) {
	hostname, err := exec.LookPath("hostname")
	if err != nil {
		t.Skip("hostname tool unavailable")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const pod = "run-9dcc084828a3a1ca3ad61444f8a25d31-go-3403090644"
	command := exec.CommandContext(t.Context(), "sh", "-c",
		`"$1" "$2" && exec "$3" -test.run '^TestCLIAndMCPLeasesOutliveRecentTraffic$' -test.v`,
		"pod-presence", hostname, pod, binary)
	command.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:                 syscall.CLONE_NEWUSER | syscall.CLONE_NEWUTS,
		UidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
		GidMappingsEnableSetgroups: false,
	}
	output, err := command.CombinedOutput()
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOSYS) {
		t.Skipf("user/UTS namespaces unavailable: %v", err)
	}
	if err != nil || !strings.Contains(string(output), "--- PASS: TestCLIAndMCPLeasesOutliveRecentTraffic") {
		t.Fatalf("presence with Pod hostname: %v\n%s", err, output)
	}
}
