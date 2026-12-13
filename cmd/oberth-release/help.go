package main

import (
	"flag"
	"fmt"
	"io"
)

// Help and execution share the same flag definitions and defaults.
func releaseFlags(o *options) *flag.FlagSet {
	flags := flag.NewFlagSet("oberth-release", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&o.publicKey, "public-key-file", "", "owner public key PEM")
	flags.BoolVar(&o.replaceKey, "replace", false, "replace a different release public key")
	flags.StringVar(&o.dir, "dir", "dist", "release directory")
	flags.StringVar(&o.base, "base", "base-image", "local OCI base layout")
	flags.StringVar(&o.pin, "pin", ".oberth/pins/base-image.digest", "reviewed base digest")
	flags.StringVar(&o.chart, "chart", "charts/oberth", "chart source")
	flags.StringVar(&o.version, "version", "", "exact version")
	flags.StringVar(&o.commit, "commit", "", "source commit")
	flags.StringVar(&o.origin, "origin", "", "release origin")
	flags.StringVar(&o.token, "token-file", "", "delegated token file")
	flags.StringVar(&o.receipt, "receipt", "", "clean verification receipt")
	flags.StringVar(&o.gitOut, "git-out", "", "new directory for this machine's checked base Git")
	flags.StringVar(&o.registry, "registry", "", "image registry host")
	flags.StringVar(&o.keyFile, "key-file", "", "delivered registry service account JSON key")
	flags.StringVar(&o.layout, "layout", "", "OCI image index directory")
	flags.StringVar(&o.target, "target", "", "versioned image target")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: oberth-release <operation> [flags]")
		fmt.Fprintln(flags.Output(), usage.Remedy())
		fmt.Fprintln(flags.Output(), "Registry login: registry-login --key-file <path> --dir <new-directory> --registry <host>")
		fmt.Fprintln(flags.Output(), "Registry push: registry-push --dir <login-directory> --layout <OCI-directory> --target <image:version>")
		fmt.Fprintln(flags.Output())
		flags.PrintDefaults()
	}
	return flags
}
