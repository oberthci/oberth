package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/installer"
	chartfake "github.com/oberthci/oberth/internal/installer/fake"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
)

func assistCLIChoices(t *testing.T, command string, args ...string) (installer.Choices, error) {
	t.Helper()
	app, _, diagnostic := fixture(t, fake.Bindings())
	var choices installer.Choices
	var failure error
	called := false
	app.install = func(_ context.Context, r installationRequest, _ io.Reader, _ io.Writer) error {
		called = true
		s := installationSession{request: r, choices: r.choices()}
		failure = s.nativeChoices()
		choices = s.choices
		return failure
	}
	if code := app.run(t.Context(), append([]string{command}, args...)); !called || (code == 0) != (failure == nil) {
		t.Fatal("assistance flags did not reach the installer", code, diagnostic.String())
	}
	return choices, failure
}

func TestAssistFlagsInstallUpgradeStatusReview(t *testing.T) {
	t.Parallel()
	for _, on := range []bool{false, true} {
		t.Run(onOff(on), func(t *testing.T) {
			t.Parallel()
			assistRoundTrip(t, on)
		})
	}
}

func assistRoundTrip(t *testing.T, on bool) {
	t.Helper()
	engine, charts := offlineInstallEngine(t, t.TempDir())
	earlier, previous := signedInstallRelease(t, "v0.30.24")
	choices, err := assistCLIChoices(t, "install", "--context=chosen", "--assist-default="+onOff(on), "--assist-ttl=10m", "--assist-default-ttl=3m", "--egress-internet=false")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := engine.Prepare(t.Context(), earlier, choices)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plan.Close)
	assertAssistReview(t, plan, [3]string{onOff(on), "600", "180"})
	if _, err = engine.Apply(t.Context(), plan, plan.Digest(), nil); err != nil {
		t.Fatal(err)
	}
	persistAssistHistory(t, charts)
	assertAssistStatus(t, charts.Applies[0], assistStatus{on, 600, 180})

	target, _ := signedInstallRelease(t, "v0.30.25")
	m := installer.Maintenance{Engine: engine, Options: stateport.Options{Schema: store.Schema, Protocol: stateport.DefaultProtocol()}, ReleaseFiles: func(ctx context.Context, version string) (fs.FS, error) {
		if version != "v0.30.24" {
			t.Fatal("wrong rollback source", version)
		}
		return os.DirFS(previous), ctx.Err()
	}}
	unset, err := assistCLIChoices(t, "upgrade")
	if err != nil || unset.Values != nil {
		t.Fatal("omitted assistance flags became choices", err, unset.Values)
	}
	unset.Context = "chosen"
	upgrade, err := m.PlanUpgrade(t.Context(), target, unset, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(upgrade.Plan.Close)
	assertAssistReview(t, upgrade.Plan, [3]string{onOff(on), "600", "180"})
	if _, err = m.Upgrade(t.Context(), upgrade, upgrade.Plan.Digest(), nil); err != nil {
		t.Fatal(err)
	}
	persistAssistHistory(t, charts)
	assertAssistStatus(t, charts.Applies[len(charts.Applies)-1], assistStatus{on, 600, 180})
	next, err := engine.Prepare(t.Context(), target, unset)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(next.Close)
	assertAssistReview(t, next, [3]string{onOff(on), "600", "180"})
	if err = m.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertAssistStatus(t, charts.Applies[len(charts.Applies)-1], assistStatus{on, 600, 180})
}

func persistAssistHistory(t *testing.T, charts *chartfake.Chart) {
	t.Helper()
	raw, err := json.Marshal(charts.History)
	if err != nil {
		t.Fatal(err)
	}
	var history installer.History
	if err = json.Unmarshal(raw, &history); err != nil {
		t.Fatal(err)
	}
	charts.History = history
}

func TestAssistFlagsUpgradeOverridesSavedChoices(t *testing.T) {
	t.Parallel()
	for _, on := range []bool{false, true} {
		t.Run(onOff(on), func(t *testing.T) {
			t.Parallel()
			f := signedMaintenanceFixture(t)
			choices, err := assistCLIChoices(t, "upgrade", "--assist-default="+onOff(on), "--assist-ttl=10m", "--assist-default-ttl=1m")
			if err != nil {
				t.Fatal(err)
			}
			f.session.choices = choices
			f.session.choices.Context = "chosen"
			plan := planSignedFixture(t, &f)
			defaultChange := "on"
			if !on {
				defaultChange = "on -> off"
			}
			assertAssistReview(t, plan.Plan, [3]string{defaultChange, "1800 -> 600", "1800 -> 60"})
			m := installer.Maintenance{Engine: f.session.engine, Options: f.session.options}
			if _, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil); err != nil {
				t.Fatal(err)
			}
			persistAssistHistory(t, f.charts)
			assertAssistStatus(t, f.charts.Applies[len(f.charts.Applies)-1], assistStatus{on, 600, 60})
		})
	}
}

func TestAssistFlagsUpgradeValidatesSavedBounds(t *testing.T) {
	t.Parallel()
	cases := append(assistBoundsCases(), assistBoundsCase{[]string{"--assist-ttl=1m"}, assistOrderProblem()})
	for _, test := range cases {
		t.Run(strings.Join(test.args, "/"), func(t *testing.T) {
			t.Parallel()
			f := signedMaintenanceFixture(t)
			choices, err := assistCLIChoices(t, "upgrade", test.args...)
			if err != nil {
				t.Fatal(err)
			}
			choices.Context = "chosen"
			target, _ := signedInstallRelease(t, "v0.30.25")
			m := installer.Maintenance{Engine: f.session.engine, Options: f.session.options}
			applies, previews := len(f.charts.Applies), len(f.charts.Previews)
			plan, err := m.PlanUpgrade(t.Context(), target, choices, installer.UpgradeOptions{NoBackup: true})
			if plan != nil {
				plan.Plan.Close()
			}
			if len(f.charts.Applies) != applies || len(f.charts.Previews) != previews {
				t.Fatal("upgrade did not validate assistance against saved values", err)
			}
			assertAssistBoundsRefusal(t, err, test.want)
		})
	}
}

func TestAssistFlagsInstallDefaultsWithinChosenCap(t *testing.T) {
	choices, err := assistCLIChoices(t, "install", "--context=chosen", "--assist-ttl=1m")
	if err != nil {
		t.Fatal(err)
	}
	engine, charts := offlineInstallEngine(t, t.TempDir())
	release, err := installer.LocalRelease("../../charts/oberth")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := engine.Prepare(t.Context(), release, choices)
	if err != nil {
		t.Fatal("omitted default exceeded chosen cap", err)
	}
	defer plan.Close()
	if review := strings.Join(plan.Review(), "\n"); !strings.Contains(review, "Assist TTL seconds: 60") || !strings.Contains(review, "default 60s holds use run slots.") {
		t.Fatal("review lost the chosen cap or bounded default", review)
	}
	config := assistRenderedConfig(t, charts.Previews[0])
	if config.Assist.TTLSeconds != 60 || config.Assist.DefaultTTLSeconds != 60 {
		t.Fatal("chosen cap or omitted default changed", config.Assist)
	}
}

func assertAssistReview(t *testing.T, plan *installer.Plan, want [3]string) {
	t.Helper()
	flags := installationFlags("install")
	if err := flags.Parse([]string{"--dry-run"}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := installationApproval(t.Context(), installationReview{request: installationRequest{flags: flags}, plan: plan}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Branch assistance: " + want[0] + " (--assist-default on|off)",
		"Assist TTL seconds: " + want[1] + " (--assist-ttl DURATION)",
		"Default assist TTL seconds: " + want[2] + " (--assist-default-ttl DURATION)",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatal("review lost an assistance choice", want, out.String())
		}
	}
}

type assistStatus struct {
	on              bool
	ttl, defaultTTL int
}

func assertAssistStatus(t *testing.T, request installer.ChartRequest, want assistStatus) {
	t.Helper()
	config := assistRenderedConfig(t, request)
	runtime, err := decodeRuntime(config.Runtime)
	if err != nil {
		t.Fatal(err)
	}
	rows := settingsRows{origins: config.Installation.Origins}
	rows.server(config, runtime)
	for name, value := range map[string]any{apicontract.SettingAssistDefault: want.on, apicontract.SettingAssistTTL: want.ttl, apicontract.SettingAssistDefaultTTL: want.defaultTTL} {
		found := false
		for _, row := range rows.values {
			if row.Name == name {
				found = true
				if row.Value != fmt.Sprint(value) || row.Source != "chosen" {
					t.Fatal("status lost an explicit assistance choice", row)
				}
			}
		}
		if !found {
			t.Fatal("status omitted an assistance choice", name)
		}
	}
}

func assistRenderedConfig(t *testing.T, request installer.ChartRequest) serverConfig {
	t.Helper()
	manifests, err := installer.Render(request.Chart, request.Values, request.Namespace)
	if err != nil {
		t.Fatal(err)
	}
	objects := map[string]json.RawMessage{}
	for name, text := range manifests {
		if strings.HasSuffix(name, ".yaml") {
			readContractObjects(t, text, objects)
		}
	}
	var cm core.ConfigMap
	if err = json.Unmarshal(objects["ConfigMap/oberth-server"], &cm); err != nil {
		t.Fatal(err)
	}
	config, err := decodeConfig([]byte(cm.Data["server.json"]))
	if err != nil {
		t.Fatal(err)
	}
	return config
}

func TestAssistFlagsRefuseInvalidValues(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"install", "upgrade"} {
		for _, args := range [][]string{
			{"--assist-default=true"}, {"--assist-default="}, {"--assist-default=ON"},
			{"--assist-ttl=forever"}, {"--assist-default-ttl="}, {"--assist-ttl=1.5s"},
			{"--assist-default-ttl=60.5s"},
			{"--assist-default-ttl=999999999999999999999h"},
		} {
			t.Run(command+strings.Join(args, "/"), func(t *testing.T) {
				if err := checkAssistFlagRefusal(t, command, args); publicerr.Classify(err).Code() != publicerr.InvalidInput {
					t.Fatal("assistance syntax was not refused at the CLI", err)
				}
			})
		}
		for _, test := range assistBoundsCases() {
			t.Run(command+strings.Join(test.args, "/"), func(t *testing.T) {
				err := checkAssistFlagRefusal(t, command, test.args)
				assertAssistBoundsRefusal(t, err, test.want)
			})
		}
	}
}

func checkAssistFlagRefusal(t *testing.T, command string, args []string) error {
	t.Helper()
	choices, err := assistCLIChoices(t, command, args...)
	engine, charts := offlineInstallEngine(t, t.TempDir())
	if err == nil {
		choices.Context = "chosen"
		release, loadErr := installer.LocalRelease("../../charts/oberth")
		if loadErr != nil {
			t.Fatal(loadErr)
		}
		plan, prepareErr := engine.Prepare(t.Context(), release, choices)
		if plan != nil {
			plan.Close()
		}
		err = prepareErr
	}
	if err == nil || len(charts.Applies) != 0 || len(charts.Previews) != 0 {
		t.Fatal("invalid assistance settings reached review or apply", err)
	}
	var problem *installer.Problem
	if errors.As(err, &problem) {
		if publicerr.CheckMessage(problem.Reason, 40) != nil || publicerr.CheckMessage(problem.Remedy, 120) != nil {
			t.Fatal("assistance values bypassed chart validation or message budgets", problem)
		}
	}
	return err
}

type assistBoundsCase struct {
	args []string
	want installer.Problem
}

func assistBoundsCases() []assistBoundsCase {
	order := assistOrderProblem()
	defaultMin := installer.Problem{Code: "assist-default-ttl-min", Reason: "Default assist TTL is below 1m.",
		Remedy: "Set --assist-default-ttl to at least 1m, then retry the same command."}
	ttlMax := installer.Problem{Code: "assist-ttl-max", Reason: "Assist TTL exceeds 4h.",
		Remedy: "Set --assist-ttl and --assist-default-ttl to at most 4h, then retry the same command."}
	ttlMin := installer.Problem{Code: "assist-ttl-min", Reason: "Assist TTL must be positive.",
		Remedy: "Set --assist-ttl to at least --assist-default-ttl, then retry the same command."}
	return []assistBoundsCase{
		{[]string{"--assist-ttl=4h1s"}, ttlMax},
		{[]string{"--assist-ttl=4h1s", "--assist-default-ttl=4h1s"}, ttlMax},
		{[]string{"--assist-ttl=1m", "--assist-default-ttl=2m"}, order},
		{[]string{"--assist-default-ttl=31m"}, order},
		{[]string{"--assist-default-ttl=59s"}, defaultMin},
		{[]string{"--assist-default-ttl=0s"}, defaultMin},
		{[]string{"--assist-default-ttl=-1m"}, defaultMin},
		{[]string{"--assist-ttl=0s"}, ttlMin},
		{[]string{"--assist-ttl=-1s"}, ttlMin},
	}
}

func assistOrderProblem() installer.Problem {
	return installer.Problem{Code: "assist-ttl-order", Reason: "Default assist TTL exceeds assist TTL.",
		Remedy: "Set --assist-default-ttl no higher than --assist-ttl, then retry the same command."}
}

func assertAssistBoundsRefusal(t *testing.T, err error, want installer.Problem) {
	t.Helper()
	var problem *installer.Problem
	if !errors.As(err, &problem) || problem.Code != want.Code || problem.Reason != want.Reason || problem.Remedy != want.Remedy {
		t.Fatal("assistance bounds refusal lost its constraint, flags or operation", err)
	}
	app, _, diagnostic := fixture(t, fake.Bindings())
	if app.failed(installationFailure(err)) != 1 {
		t.Fatal("invalid assistance bounds succeeded")
	}
	text := strings.Join(strings.Fields(diagnostic.String()), " ")
	if !strings.Contains(text, want.Reason+" "+want.Remedy) || strings.Contains(text, "oberth install") {
		t.Fatal("CLI lost the assistance constraint or changed the operation", diagnostic.String())
	}
}
