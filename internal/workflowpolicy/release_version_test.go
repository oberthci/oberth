package workflowpolicy

import "testing"

func TestReleaseVersionGrammar(t *testing.T) {
	for _, v := range []string{"v0.0.0", "v1.2.3", "v999.0.1", "v6.12.111-r4", "v5.15.221-r2", "v2.0.0-rc.2", "v1.2.3-r999999999999999999999999999999"} {
		if !IsReleaseVersion(v) {
			t.Fatal("release version refused", v)
		}
	}
	for _, v := range []string{"", "v1", "v1.2", "v01.2.3", "v1.02.3", "v1.2.03", "v1.2.3-r0", "v1.2.3-r01", "v1.2.3-rc", "v1.2.3-rc.0", "v1.2.3-rc.01", "v1.2.3-r1-rc.1", "v1.2.3-rc.1-r1", "v1.2.3-r+1", "v1.2.3-R1", "v1.2.3+build", "v1.2.3junk", "v1.2.3/x", "v1.2.3.4", "refs/tags/v1.2.3", "v1.2.3-r1\n"} {
		if IsReleaseVersion(v) {
			t.Fatal("non-release version accepted", v)
		}
	}
}

func TestReleaseVersionOrdering(t *testing.T) {
	versions := []string{"v0.9.9-r999", "v1.0.0-rc.1", "v1.0.0-rc.2", "v1.0.0-rc.10", "v1.0.0-rc.999999999999999999999999999999", "v1.0.0", "v1.0.0-r1", "v1.0.0-r2", "v1.0.0-r10", "v1.0.0-r999999999999999999999999999999", "v1.0.1-rc.1", "v1.1.0", "v2.0.0", "v10.0.0"}
	for i, a := range versions {
		for j, b := range versions {
			order := CompareReleaseVersions(a, b)
			if (order < 0) != (i < j) || (order == 0) != (i == j) || (order > 0) != (i > j) {
				t.Fatalf("compare(%s, %s) = %d", a, b, order)
			}
		}
		if IsReleasePrerelease(a) != (i >= 1 && i <= 4 || i == 10) {
			t.Fatal("prerelease classification differs", a)
		}
	}
}
