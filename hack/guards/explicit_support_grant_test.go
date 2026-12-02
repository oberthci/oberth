package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestExplicitGrantPermitsSupportWithoutGrantingItsParent(t *testing.T) {
	t.Run("release fixture policy", releaseFixturePolicy)
	p := fixture(t)
	p.Allow["C1"] = nil
	p.TestAllow["component/a"] = []string{"component/b/gittest"}
	p.Rules = []rule{{ID: 6, From: []string{"@C1"}, To: []string{"@C2"}, Effect: "deny"}}
	if p.permitted("component/a", "component/b", true) {
		t.Fatal("parent runtime package was granted")
	}
	files := map[string]string{
		"component/a/use_test.go":        "package a\nimport _ \"example.invalid/unit/component/b/gittest\"\n",
		"component/b/value.go":           "package b\n",
		"component/b/gittest/fixture.go": "package gittest\n",
	}
	clean(t, scan(t, p, files))
}

func releaseFixturePolicy(t *testing.T) {
	t.Helper()
	body, err := os.ReadFile("../../docs/plans/dependencies.json")
	if err != nil {
		t.Fatal(err)
	}
	fixture(t)
	var p policy
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatal(err)
	}
	kit := "internal/releaseverify/verifytest"
	code := "package fixture\nimport _ \"example.invalid/unit/" + kit + "\"\n"
	files := map[string]string{
		kit + "/fixture.go":         "// Package fixture follows its contract.\n// Spec: docs/plans/contract.md#behavior\npackage fixture\nimport _ \"example.invalid/unit/internal/releaseverify\"\n",
		"hack/checkfixture/main.go": "//go:build ignore\n\n" + code,
	}
	for _, name := range []string{
		"cmd/oberth/binary_fixture_test.go", "cmd/oberth/install_signed_fixture_test.go",
		"internal/installer/release_fixture_test.go", "internal/installer/release_pin_test.go",
		kit + "/testdata/overlay/overlay_test.go",
	} {
		files[name] = code
	}
	clean(t, scan(t, p, files))
	var paths []string
	for name := range files {
		paths = append(paths, name)
	}
	for _, pkg := range inspect("example.invalid/unit", []byte(strings.Join(paths, "\x00"))).packages {
		if pkg == "example.invalid/unit/"+kit {
			t.Fatal("test fixture classified as product package", pkg)
		}
	}
	for _, name := range []string{"cmd/oberth/runtime.go", "internal/installer/runtime.go", "internal/store/fixture_test.go", "hack/unlisted/fixture.go"} {
		t.Run(name, func(t *testing.T) {
			files[name] = code
			require(t, scan(t, p, files), "DEP-CLOSED")
			delete(files, name)
		})
	}
}
