package main

import (
	"flag"
	"github.com/oberthci/oberth/internal/publicerr"
)

func installationApplyCommand(request installationRequest) string {
	command := "oberth install"
	request.flags.Visit(func(f *flag.Flag) {
		if f.Name == "dry-run" || f.Name == "yes" {
			return
		}
		values := []string{f.Value.String()}
		switch value := f.Value.(type) {
		case *sourcePinFlag:
			values = value.pairs
		case *webURLFlag:
			if len(value.urls) > 0 {
				values = value.urls
			}
		}
		for _, value := range values {
			command += " --" + f.Name + "=" + publicerr.ShellWord(value)
		}
	})
	return command + " --yes"
}
