package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/oberthci/oberth/internal/client"
)

func mcpFlags() *flag.FlagSet {
	return stdioFlags("mcp")
}

func stdioFlags(name string) *flag.FlagSet {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.String("profile", "", "Joined uplink profile; defaults only to the checkout binding.")
	flags.String("account", "", "Display account for issue locks; masked locally before sending.")
	return flags
}
func (a application) stdioProfile(ctx context.Context, args []string, name string) (string, string, error) {
	flags := stdioFlags(name)
	if err := flags.Parse(args); err != nil {
		return "", "", usageProblems{fmt.Sprintf("Use oberth %s [--profile <uplink-profile>] [--account <account>].", name)}
	}
	if flags.NArg() != 0 {
		return "", "", usageProblems{name + " accepts only --profile <uplink-profile> and --account <account>."}
	}
	profile := flags.Lookup("profile").Value.String()
	account := flags.Lookup("account").Value.String()
	explicit := false
	flags.Visit(func(f *flag.Flag) { explicit = explicit || f.Name == "profile" })
	if explicit {
		return profile, account, nil
	}
	session := flowSession{ctx: ctx, app: a}
	profile, err := session.git("config", "--local", "--get", "oberth.uplinkProfile")
	if err != nil {
		return "", account, nil
	}
	return profile, account, nil
}
func (a application) runMCP(ctx context.Context, profile string) int {
	return a.runBridge(ctx, profile, false)
}

func (a application) runBridge(ctx context.Context, profile string, channel bool) int {
	closePipes, err := a.bridgePipes()
	if err != nil {
		return a.failed(err)
	}
	defer closePipes()
	diagnostic := a.diagnostic
	if channel {
		if pipe, _ := bridgePipe(diagnostic); pipe != nil {
			defer pipe.Close()
			diagnostic = pipe
		}
	}
	err = client.Bridge(ctx, a.in, a.out, client.BridgeConfig{Config: a.config, Base: a.base, Profile: profile, Display: displayBridge, Diagnostic: diagnostic, Channel: channel})
	if err != nil {
		if channel {
			reason := errorRefusal(err).Reason
			_, _ = fmt.Fprintln(a.diagnostic, strings.Join(strings.Fields(reason), " "))
			return 1
		}
		return a.failed(err)
	}
	return 0
}
