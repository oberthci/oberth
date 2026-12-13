package identityname

import "testing"

// Captured from the unchanged naming owner before the CI alias fix.
func TestOrdinaryNamesRemainByteEqual(t *testing.T) {
	cases := []struct {
		key   Key
		names [5]string
	}{
		{Key{Repository: "g/o/r", File: ".oberth/nested/ci-build.yaml", Step: "publish-ci"}, [5]string{
			"oberth-argo-g-o-r-21d3091c8a5cbe192740",
			"oberth-argo-ci-g-o-r-21d3091c8a5cbe192740",
			"oberth-step-g-o-r--oberth-nested-ci-build-49af6cd9c844dc88a6d8",
			"oberth-step-ci-g-o-r--oberth-nested-ci-bui-49af6cd9c844dc88a6d8",
			"oberth-step-default-g-o-r--oberth-nested-c-b75c3e0de3cd7cfdee90",
		}},
		{Key{Repository: "forge/team/widget", File: ".oberth/nested/ci-build.yaml", Step: "publish-ci"}, [5]string{
			"oberth-argo-forge-team-widget-ec7af776ad16d9b74c93",
			"oberth-argo-ci-forge-team-widget-ec7af776ad16d9b74c93",
			"oberth-step-forge-team-widget--oberth-nest-c8a9f8bdb76f9d0f54af",
			"oberth-step-ci-forge-team-widget--oberth-n-c8a9f8bdb76f9d0f54af",
			"oberth-step-default-forge-team-widget--obe-19a68bb05beb6f478cb1",
		}},
		{Key{Repository: "forge/team/sub/widget", File: ".oberth/nested/ci-build.yaml", Step: "publish-ci"}, [5]string{
			"oberth-argo-forge-team-sub-widget-d0512e385a57cff49ab8",
			"oberth-argo-ci-forge-team-sub-widget-d0512e385a57cff49ab8",
			"oberth-step-forge-team-sub-widget--oberth-22b1fce3ae44a6e2286f",
			"oberth-step-ci-forge-team-sub-widget--ober-22b1fce3ae44a6e2286f",
			"oberth-step-default-forge-team-sub-widget-4b03e21dacee88d057a4",
		}},
		{Key{Repository: "forge/ci/widget", File: ".oberth/nested/ci-build.yaml", Step: "publish-ci"}, [5]string{
			"oberth-argo-forge-ci-widget-ca565170842f6e9a077d",
			"oberth-argo-ci-forge-ci-widget-ca565170842f6e9a077d",
			"oberth-step-forge-ci-widget--oberth-nested-d9bcbd7d685553147f23",
			"oberth-step-ci-forge-ci-widget--oberth-nes-d9bcbd7d685553147f23",
			"oberth-step-default-forge-ci-widget--obert-222f3fe5cecf48ab9883",
		}},
		{Key{Repository: "forge/team/ci-widget", File: ".oberth/nested/ci-build.yaml", Step: "publish-ci"}, [5]string{
			"oberth-argo-forge-team-ci-widget-e59169d2c602c72dd888",
			"oberth-argo-ci-forge-team-ci-widget-e59169d2c602c72dd888",
			"oberth-step-forge-team-ci-widget--oberth-n-9c27d1856b1dbe5b45cd",
			"oberth-step-ci-forge-team-ci-widget--obert-9c27d1856b1dbe5b45cd",
			"oberth-step-default-forge-team-ci-widget-63566c247b425948366f",
		}},
		{Key{Repository: "forge/team/widget-ci", File: ".oberth/nested/ci-build.yaml", Step: "publish-ci"}, [5]string{
			"oberth-argo-forge-team-widget-ci-27d9fb5b89c4247ae313",
			"oberth-argo-ci-forge-team-widget-ci-27d9fb5b89c4247ae313",
			"oberth-step-forge-team-widget-ci--oberth-n-460e848d78acecd6f74b",
			"oberth-step-ci-forge-team-widget-ci--obert-460e848d78acecd6f74b",
			"oberth-step-default-forge-team-widget-ci-d912693e4bc00c607cc9",
		}},
		{Key{Repository: "ci/team/widget", File: ".oberth/nested/ci-build.yaml", Step: "publish-ci"}, [5]string{
			"oberth-argo-ci-team-widget-0edd4b78c3fba77adecc",
			"oberth-argo-ci-ci-team-widget-0edd4b78c3fba77adecc",
			"oberth-step-ci-team-widget--oberth-nested-5e680df9a056dc4e54be",
			"oberth-step-ci-ci-team-widget--oberth-nest-5e680df9a056dc4e54be",
			"oberth-step-default-ci-team-widget--oberth-5df861dc41c4cc5569e1",
		}},
		{Key{Repository: "forge/cinder/circuit", File: ".oberth/nested/ci-build.yaml", Step: "publish-ci"}, [5]string{
			"oberth-argo-forge-cinder-circuit-3e31520e38580ab497ea",
			"oberth-argo-ci-forge-cinder-circuit-3e31520e38580ab497ea",
			"oberth-step-forge-cinder-circuit--oberth-n-ff3058f3b32e2aa624f0",
			"oberth-step-ci-forge-cinder-circuit--obert-ff3058f3b32e2aa624f0",
			"oberth-step-default-forge-cinder-circuit-47a4c3ab6ee99edf18ca",
		}},
		{Key{Repository: "forge/team/long-long-long-long-long-long-long-long-long-long-long-long-long-long-long-long-long-long-long-long-long-long-long-long-widget", File: ".oberth/nested/ci-build.yaml", Step: "publish-ci"}, [5]string{
			"oberth-argo-forge-team-long-long-long-long-66e20916f2a452d0b1bd",
			"oberth-argo-ci-forge-team-long-long-long-l-66e20916f2a452d0b1bd",
			"oberth-step-forge-team-long-long-long-long-6e624e0f348bd54062fc",
			"oberth-step-ci-forge-team-long-long-long-l-6e624e0f348bd54062fc",
			"oberth-step-default-forge-team-long-long-l-0006825bc2d49538ba4f",
		}},
		{Key{Repository: "ffffffffffffffffffffffffffffffffffffffffffffffffff/team/widget", File: ".oberth/nested/ci-build.yaml", Step: "publish-ci"}, [5]string{
			"oberth-argo-ffffffffffffffffffffffffffffff-77789479c77d3d036b65",
			"oberth-argo-ci-fffffffffffffffffffffffffff-77789479c77d3d036b65",
			"oberth-step-ffffffffffffffffffffffffffffff-f753b4289374ed24871a",
			"oberth-step-ci-fffffffffffffffffffffffffff-f753b4289374ed24871a",
			"oberth-step-default-ffffffffffffffffffffff-ebf38e3ff209c0153490",
		}},
		{Key{Repository: "ci/ci/widget", File: ".oberth/nested/ci-build.yaml", Step: "publish-ci"}, [5]string{
			"oberth-argo-ci-ci-widget-1bd22f74fb845c3f821f",
			"oberth-argo-ci-ci-ci-widget-1bd22f74fb845c3f821f",
			"oberth-step-ci-ci-widget--oberth-nested-ci-995373eb2eebdd75ae21",
			"oberth-step-ci-ci-ci-widget--oberth-nested-995373eb2eebdd75ae21",
			"oberth-step-default-ci-ci-widget--oberth-n-596b4f1909ec77bd80ea",
		}},
		{Key{Repository: "forge/team/ci-ci-ci-ci-ci-widget", File: ".oberth/nested/ci-build.yaml", Step: "publish-ci"}, [5]string{
			"oberth-argo-forge-team-ci-ci-ci-ci-ci-widg-20d472af903764fd9f21",
			"oberth-argo-ci-forge-team-ci-ci-ci-ci-ci-w-20d472af903764fd9f21",
			"oberth-step-forge-team-ci-ci-ci-ci-ci-widg-7338c241a8ee5269fabd",
			"oberth-step-ci-forge-team-ci-ci-ci-ci-ci-w-7338c241a8ee5269fabd",
			"oberth-step-default-forge-team-ci-ci-ci-ci-975e34ce2b01cc671738",
		}},
	}
	for _, tc := range cases {
		for i, kind := range []Kind{Pipeline, PipelineCI, Step, StepCI, StepCIDefault} {
			key := tc.key
			if kind == Pipeline || kind == PipelineCI {
				key.File, key.Step = "", ""
			}
			name, err := Name(key, kind)
			if err != nil || name != tc.names[i] {
				t.Fatalf("%s for %+v: got %q, %v; want %q", kind, key, name, err, tc.names[i])
			}
		}
	}
}
