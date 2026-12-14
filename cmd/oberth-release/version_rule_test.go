package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/testwait"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

func TestReleaseVersionRuleMatchesPublicationScript(t *testing.T) {
	for _, version := range []string{"v0.0.0", "v1.2.3", "v12.34.56", "v01.2.3", "v1.2.3junk", "v1.2.3/x", "v1.2.3.4", "v1.2.3-rc.1", "v1.2.3+build", "v1.2", "1.2.3", "v6.12.111-r4", "v5.15.221-r2", "v2.0.0-rc.2", "v1.2.3-r10", "v1.2.3-rc.10", "v1.2.3-r0", "v1.2.3-r01", "v1.2.3-rc", "v1.2.3-rc.0", "v1.2.3-rc.01", "v1.2.3-r1-rc.1", "v1.2.3-rc.1-r1"} {
		t.Run(version, func(t *testing.T) {
			env := releaseEnvironment(t)
			dir := t.TempDir()
			if err := testwait.WriteExecutable(filepath.Join(dir, "git"), []byte("#!/bin/sh\nprintf '%040d\\n' 0\n"), 0700); err != nil {
				t.Fatal(err)
			}
			env["PATH"] = dir + string(os.PathListSeparator) + os.Getenv("PATH")
			env["VERSION"], env["RELEASE_BUILD_STATUS"] = version, "passed"
			env["RELEASE_TESTED_COMMIT"], env["RELEASE_DEFAULT_COMMIT"] = "0000000000000000000000000000000000000000", "0000000000000000000000000000000000000000"
			valid := workflowpolicy.IsReleaseVersion(version)
			buildOutput, buildErr := buildScript(t, releaseBuildTree(t), map[string]string{"VERSION": version})
			if (buildErr == nil) != valid {
				t.Fatal("build and publication version rules differ", buildErr, string(buildOutput))
			}
			if err := packageRelease(t.Context(), options{version: version}); errors.Is(err, inputs) == valid {
				t.Fatal("Go packaging uses another version rule", err)
			}
			output, err := releaseScript(t, "check", env)
			if (err == nil) != valid {
				t.Fatal("script and admission version rules differ", err, string(output))
			}
		})
	}
}

func TestFetcherVersionOrderingMatchesReleasePolicy(t *testing.T) {
	body, err := os.ReadFile("../../agent/skills/oberth/fetch-oberth")
	if err != nil {
		t.Fatal(err)
	}
	_, function, ok := strings.Cut(string(body), "version_older() {")
	if !ok {
		t.Fatal("missing fetcher version comparison")
	}
	function, _, ok = strings.Cut(function, "requested=$version")
	if !ok {
		t.Fatal("missing fetcher request boundary")
	}
	program := "version_older() {" + function + "\nversion_older \"$1\" \"$2\""
	versions := []string{"v0.9.9-r999", "v1.0.0-rc.1", "v1.0.0-rc.2", "v1.0.0-rc.10", "v1.0.0-rc.999999999999999999999999999999", "v1.0.0", "v1.0.0-r1", "v1.0.0-r2", "v1.0.0-r10", "v1.0.0-r999999999999999999999999999999", "v1.0.1-rc.1", "v10.0.0"}
	for _, a := range versions {
		for _, b := range versions {
			output, err := exec.CommandContext(t.Context(), "sh", "-c", program, "version-order", a, b).CombinedOutput()
			if (err == nil) != (workflowpolicy.CompareReleaseVersions(a, b) < 0) {
				t.Fatalf("fetcher ordering differs for %s / %s: %v %s", a, b, err, output)
			}
		}
	}
}
