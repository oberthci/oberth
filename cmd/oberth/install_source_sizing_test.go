package main

import "testing"

func TestInstallAndUpgradeCarryOneSourceSizingChoice(t *testing.T) {
	for _, command := range []string{"install", "upgrade"} {
		flags := installationFlags(command)
		if err := flags.Parse([]string{"--source-concurrent-runs", "100"}); err != nil {
			t.Fatal(err)
		}
		c := (installationRequest{name: command, flags: flags}).choices()
		if c.SourceConcurrentRuns == nil || *c.SourceConcurrentRuns != 100 {
			t.Fatal("source sizing choice lost", command, c)
		}
		flags = installationFlags(command)
		c = (installationRequest{name: command, flags: flags}).choices()
		if c.SourceConcurrentRuns != nil {
			t.Fatal("omitted sizing overwrites saved choice", command)
		}
	}
}
