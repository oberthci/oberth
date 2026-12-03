package main

import "flag"

// flowFlags supplies the same native flag definitions to parsing and help.
func flowFlags(name string) *flag.FlagSet {
	if name == "access allow" {
		return grantFlags()
	}
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	switch name {
	case "whoami":
		f.String("profile", "", "Local profile; defaults to OBERTH_PROFILE, then current.")
	case "issue import":
		f.Bool("dry-run", false, "Validate the entire file without writing.")
		f.String("upstream", "", "Map every source upstream to this registered local upstream.")
	case "invite":
		f.String("repo", "", "Grant only this exact upstream/organization/name repository.")
		f.String("identity", "agent", "Invited identity.")
		f.String("out", "", "Private handoff file.")
		f.String("expires", "24h", "Invitation lifetime.")
	case "repo add":
		f.Bool("dedicated-key", false, "Generate a server-owned deploy key for this repository.")
		f.String("upstream", "", "Name of an existing or new upstream.")
		f.String("expected-host-fingerprint", "", "The forge's SSH host-key fingerprint, verified by the administrator.")
		f.Bool("repin", false, "Replace a changed forge host key after verification.")
		f.String("known-hosts", "", "Oberth server's SSH host keys, not the forge's; default: the selected profile's saved keys.")
	case "init":
		f.Bool("force", false, "Replace only the selected pipeline.")
		f.Bool("release", false, "Write the release pipeline.")
	case "check":
		f.String("repo", "", "Bound repository.")
		f.String("local", "", "Authored file to inspect.")
	case "promote":
		f.String("repo", "", "Bound repository.")
	case "log":
		f.String("pattern", "", "Line filter.")
		f.Bool("tail", false, "Read the end of the retained window.")
	}
	return f
}

// Common output flags are parsed before flow-specific flags.
func flowHelpFlags(name string) *flag.FlagSet {
	f := flowFlags(name)
	if name == "whoami" {
		f.Bool("json", false, "Print the JSON result.")
		f.Bool("detail", false, "Show full detail.")
		f.String("o", "", "Use json for the JSON result.")
	}
	return f
}

func flagValue[T any](f *flag.FlagSet, name string) *T {
	value := f.Lookup(name).Value.(flag.Getter).Get().(T)
	return &value
}

func validFlowArgs(name string, args []string) bool {
	for _, row := range flowCommands() {
		if row.name == name {
			return len(args) >= row.minArgs && len(args) <= row.maxArgs
		}
	}
	return false
}
