package main

import (
	"flag"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestEveryStoreSetupDetectsPendingRootAuthorization(t *testing.T) {
	for _, mode := range []string{"ordinary", "delegated-backup", "quorum-backup"} {
		for _, receipt := range []string{"config.json.backup-setup.json", "writer-policy-setup.json"} {
			t.Run(mode+"/"+receipt, func(t *testing.T) {
				config := filepath.Join(t.TempDir(), "config.json")
				if err := os.WriteFile(filepath.Join(filepath.Dir(config), receipt), []byte("public-operation-receipt"), 0600); err != nil {
					t.Fatal(err)
				}
				flags := flag.NewFlagSet("setup", flag.ContinueOnError)
				flags.String("config", config, "")
				flags.Bool("backup-only", mode != "ordinary", "")
				share := ""
				if mode == "quorum-backup" {
					share = "unread-share"
				}
				flags.String("unseal-file", share, "")
				err := runStoreOperator(t.Context(), installationRequest{name: "secretstore setup", flags: flags}, io.Discard)
				if err == nil || publicerr.Classify(err).Reason() != "Store root authorization needs cleanup." {
					t.Fatal("setup changed authority without checking the pending receipt", err)
				}
			})
		}
	}
}

func TestBackupSetupWithSeparateConfigDetectsUpgradeReceiptBesideShare(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.json")
	custody := t.TempDir()
	if err := os.WriteFile(filepath.Join(custody, "writer-policy-setup.json"), []byte("public-receipt"), 0600); err != nil {
		t.Fatal(err)
	}
	flags := flag.NewFlagSet("setup", flag.ContinueOnError)
	flags.String("config", config, "")
	flags.Bool("backup-only", true, "")
	flags.String("unseal-file", filepath.Join(custody, "recovery"), "")
	r := installationRequest{name: "secretstore setup", flags: flags}
	if backupSetupReceipt(r) != filepath.Join(custody, "recovery.backup-setup.json") {
		t.Fatal("quorum receipt is separated from the saved share")
	}
	err := runStoreOperator(t.Context(), r, io.Discard)
	if err == nil || publicerr.Classify(err).Reason() != "Store root authorization needs cleanup." {
		t.Fatal("backup setup ignored the upgrade receipt beside the share", err)
	}
}
