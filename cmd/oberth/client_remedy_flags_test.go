package main

import (
	"crypto/x509"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestSharedClientRemediesParseForEveryConsumer(t *testing.T) {
	refusals := sharedClientRemedyRefusals(t)
	for _, command := range []string{"mcp", "secret put", "backup", "upgrade", "rollback", "repo list"} {
		for name, err := range refusals {
			t.Run(command+"/"+name, func(t *testing.T) {
				assertSharedRemedyParses(t, command, err)
			})
		}
	}
}

func assertSharedRemedyParses(t *testing.T, command string, err error) {
	t.Helper()
	refusal := errorRefusal(err)
	if publicerr.CheckMessage(refusal.Remedy, 120) != nil {
		t.Fatal("remedy is not complete and bounded", refusal.Remedy)
	}
	implicit, suggested, explicit := strings.Cut(refusal.Remedy, "oberth ")
	for _, flag := range regexp.MustCompile(`--[a-z][a-z-]*`).FindAllString(implicit, -1) {
		assertRemedyFlagParses(t, command, flag)
	}
	if explicit {
		assertSharedRemedyCommandParses(t, suggested)
	}
}

func assertSharedRemedyCommandParses(t *testing.T, suggested string) {
	t.Helper()
	// Substitute a typed example for the documented port placeholder. Leave
	// flag names untouched so a parser rename invalidates the remedy.
	args := strings.Fields(strings.ReplaceAll(strings.TrimSuffix(suggested, "."), "PORT", "31443"))
	if len(args) > 0 && args[0] == "join" {
		if _, err := parseFlow(flowFlags(args[0]), args[1:]); err != nil {
			t.Fatal("suggested join command does not parse", err)
		}
		return
	}
	row, ok := installationCommandFor(args)
	if !ok {
		t.Fatal("unverified remedy command", suggested)
	}
	rest, err := installationArgs(row, installationFlags(row.name), args[len(strings.Fields(row.name)):])
	if err != nil || len(rest) < row.minArgs || len(rest) > row.maxArgs {
		t.Fatal("suggested installation command does not parse", suggested, rest, err)
	}
}

func assertRemedyFlagParses(t *testing.T, command, flag string) {
	t.Helper()
	args := []string{flag, "1"}
	switch command {
	case "mcp":
		if err := mcpFlags().Parse(args); err != nil {
			t.Error("remedy names a rejected flag", flag, err)
		}
	case "repo list":
		_, rest, problems := parseCommon(args)
		if len(problems) != 0 || len(rest) != 0 {
			t.Error("remedy names a rejected common flag", flag, rest, problems)
		}
	default:
		row, ok := installationCommandFor(strings.Fields(command))
		if !ok {
			t.Fatal("unknown installation command", command)
		}
		if command == "secret put" {
			args = append(args, "secret/path")
		}
		if _, err := installationArgs(row, installationFlags(command), args); err != nil {
			t.Error("remedy names a rejected flag", flag, err)
		}
	}
}

func sharedClientRemedyRefusals(t *testing.T) map[string]error {
	t.Helper()
	_, selected := client.Resolve(client.Options{}, "", func(string) string { return "" })
	_, pair := client.New(client.Config{Options: client.Options{URL: "https://example.test", ClientCert: "client.crt"}})
	remote, err := client.New(client.Config{Options: client.Options{URL: "https://example.test"}, Transport: testTransport(func(*http.Request) (*http.Response, error) {
		return nil, x509.UnknownAuthorityError{}
	})})
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	_, unknownCA := remote.DatabaseBackup(t.Context(), 0, false)
	base := t.TempDir()
	dir := filepath.Join(base, "selected")
	if err := os.Chmod(base, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	ca, _ := authority(t, fake.NewClock().Now())
	other, _ := authority(t, fake.NewClock().Now())
	for path, data := range map[string][]byte{
		filepath.Join(dir, "installation.json"): []byte(`{"server_url":"https://example.test"}`),
		filepath.Join(dir, "ca.crt"):            ca,
		filepath.Join(base, "other.crt"):        other,
	} {
		if err := client.WritePrivate(path, data); err != nil {
			t.Fatal(err)
		}
	}
	_, profileCA := client.Resolve(client.Options{CAFile: filepath.Join(base, "other.crt")}, base, func(name string) string {
		if name == "OBERTH_PROFILE" {
			return "selected"
		}
		return ""
	})
	refusals := map[string]error{"selected": selected, "pair": pair, "authority": unknownCA, "profile_ca": profileCA}
	reasons := map[string]string{
		"selected":   "No server selected.",
		"pair":       "Client certificate and key do not form a usable pair.",
		"authority":  "Server certificate is not from the trusted authority.",
		"profile_ca": "CA override differs from the selected profile.",
	}
	for name, err := range refusals {
		var problem *publicerr.Error
		if !errors.As(err, &problem) || problem.Code() != publicerr.Unavailable || problem.Reason() != reasons[name] {
			t.Fatal("shared refusal changed its code or reason", name, err)
		}
	}
	return refusals
}
