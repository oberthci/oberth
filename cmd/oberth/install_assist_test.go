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
	for _, on := range []bool{false, true} {
		t.Run(onOff(on), func(t *testing.T) {
			assistRoundTrip(t, on)
		})
	}
}

func assistRoundTrip(t *testing.T, on bool) {
	t.Helper()
	engine, charts := offlineInstallEngine(t, t.TempDir())
	earlier, previous := signedInstallRelease(t, "v0.1.0")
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

	target, _ := signedInstallRelease(t, "v0.2.0")
	m := installer.Maintenance{Engine: engine, Options: stateport.Options{Schema: store.Schema, Protocol: stateport.DefaultProtocol()}, ReleaseFiles: func(ctx context.Context, version string) (fs.FS, error) {
		if version != "v0.1.0" {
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
	for _, on := range []bool{false, true} {
		t.Run(onOff(on), func(t *testing.T) {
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
			assertAssistReview(t, plan.Plan, [3]string{defaultChange, "1200 -> 600", "180 -> 60"})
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
	for _, arg := range []string{"--assist-ttl=1m", "--assist-default-ttl=21m"} {
		t.Run(arg, func(t *testing.T) {
			f := signedMaintenanceFixture(t)
			choices, err := assistCLIChoices(t, "upgrade", arg)
			if err != nil {
				t.Fatal(err)
			}
			choices.Context = "chosen"
			target, _ := signedInstallRelease(t, "v0.2.0")
			m := installer.Maintenance{Engine: f.session.engine, Options: f.session.options}
			applies, previews := len(f.charts.Applies), len(f.charts.Previews)
			plan, err := m.PlanUpgrade(t.Context(), target, choices, installer.UpgradeOptions{NoBackup: true})
			if plan != nil {
				plan.Plan.Close()
			}
			var problem *installer.Problem
			if !errors.As(err, &problem) || problem.Code != "chart" || len(f.charts.Applies) != applies || len(f.charts.Previews) != previews {
				t.Fatal("upgrade did not validate assistance against saved values", err)
			}
		})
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
	for _, command := range []string{"install", "upgrade"} {
		for _, args := range [][]string{
			{"--assist-default=true"}, {"--assist-default="}, {"--assist-default=ON"},
			{"--assist-ttl=forever"}, {"--assist-default-ttl="}, {"--assist-ttl=1.5s"},
			{"--assist-default-ttl=60.5s"},
			{"--assist-default-ttl=999999999999999999999h"},
			{"--assist-ttl=0s"}, {"--assist-ttl=-1s"}, {"--assist-default-ttl=59s"},
			{"--assist-default-ttl=0s"}, {"--assist-default-ttl=-1m"},
			{"--assist-ttl=1m", "--assist-default-ttl=2m"}, {"--assist-ttl=1m"},
		} {
			t.Run(command+strings.Join(args, "/"), func(t *testing.T) {
				checkAssistFlagRefusal(t, command, args)
			})
		}
	}
}

func checkAssistFlagRefusal(t *testing.T, command string, args []string) {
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
		if problem.Code != "chart" || publicerr.CheckMessage(problem.Reason, 40) != nil || publicerr.CheckMessage(problem.Remedy, 120) != nil {
			t.Fatal("assistance values bypassed chart validation or message budgets", problem)
		}
	}
}
