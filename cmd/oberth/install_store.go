package main

import (
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/secretstore"
	"k8s.io/utils/clock"
)

func openCommandStore(r installationRequest) (*secretstore.Client, secretstore.Config, error) {
	if r.text("config") == "" {
		return nil, secretstore.Config{}, installationProblem("Secret-store configuration is missing.", "Pass --config with the installation configuration and its one store audience.")
	}
	c, err := readConfig(r.text("config"))
	if err != nil {
		return nil, secretstore.Config{}, err
	}
	cfg := storeConfiguration(c)
	if err = cfg.Validate(); err != nil {
		return nil, cfg, err
	}
	ca, err := client.ReadPublic(r.text("ca-file"))
	if err != nil {
		return nil, cfg, err
	}
	address, err := url.Parse(c.SecretStore.Address)
	if err != nil {
		return nil, cfg, err
	}
	store, err := secretstore.New(secretstore.Connection{URL: c.SecretStore.Address, ServerName: address.Hostname(), CA: ca})
	return store, cfg, err
}

func runStoreOperator(ctx context.Context, r installationRequest, out io.Writer) error {
	if err := checkPendingStoreSetup(r); err != nil {
		return err
	}
	store, cfg, err := openCommandStore(r)
	if err != nil {
		return err
	}
	defer store.Close()
	if r.enabled("backup-only") && r.text("unseal-file") != "" {
		if err = setupBackupWithUnseal(ctx, r, store, cfg); err != nil {
			return err
		}
		_, err = io.WriteString(out, "Secret-store backup access configured.\n")
		return err
	}

	token, err := client.ReadPrivate(r.text("token-file"))
	if err != nil {
		return err
	}
	defer clear(token)
	if r.name == "secretstore setup" && r.enabled("backup-only") {
		err = store.SetupBackup(ctx, token, cfg)
	} else if r.name == "secretstore setup" {
		err = store.Setup(ctx, token, cfg)
	} else {
		err = store.Check(ctx, token, cfg)
	}
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, "Secret-store roles and audience verified.\n")
	return err
}

func checkPendingStoreSetup(r installationRequest) error {
	if r.name == "secretstore setup" && r.text("config") != "" {
		if err := secretstore.CheckBackupAuthorization(r.text("config") + ".backup-setup.json"); err != nil {
			return err
		}
		if r.text("unseal-file") != "" {
			return secretstore.CheckBackupAuthorization(backupSetupReceipt(r))
		}
	}
	return nil
}

func setupBackupWithUnseal(ctx context.Context, r installationRequest, store *secretstore.Client, cfg secretstore.Config) error {
	if r.text("token-file") != "" {
		return installationProblem("Choose one backup setup authority.", "Use --unseal-file for the bundled store, or --token-file for a delegated store administrator.")
	}
	share, err := client.ReadMountedPrivate(r.text("unseal-file"))
	if err != nil {
		return err
	}
	defer clear(share)
	return store.SetupBackupWithUnseal(ctx, secretstore.BackupAuthorization{Config: cfg, Share: share, Receipt: backupSetupReceipt(r)})
}

func backupSetupReceipt(r installationRequest) string {
	// Keep both bundled quorum receipts with the saved recovery share, even
	// when --config is a separate writable copy of the server configuration.
	return filepath.Clean(r.text("unseal-file")) + ".backup-setup.json"
}

func (a application) runSecretStep(ctx context.Context, r installationRequest, in io.Reader, out io.Writer) error {
	inputs, err := a.secretStepEnvironment()
	if err != nil {
		return err
	}
	fetchCtx, cancel, err := a.secretDeliveryContext(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	var started *os.File
	if a.env(runtimeconfig.HoldCommandFDEnv) == "3" {
		started = os.NewFile(3, "hold-command-started")
		syscall.CloseOnExec(3)
		defer started.Close()
	}
	inputs.connection.Diagnostic = a.diagnostic
	store, err := secretstore.New(inputs.connection)
	if err != nil {
		return err
	}
	defer store.Close()
	token, err := projectedStoreToken(inputs.token)
	if err != nil {
		return err
	}
	defer clear(token)
	// The startup cutoff bounds delivery; the user command keeps its own budget.
	delivery := secretstore.Delivery{Parent: inputs.scratch, Token: token, Paths: inputs.paths, Run: func(_ context.Context, dir string) error {
		command := exec.CommandContext(ctx, r.args[0], r.args[1:]...)
		command.WaitDelay = 5 * time.Second
		command.Stdin, command.Stdout, command.Stderr = in, out, a.diagnostic
		command.Env = append(os.Environ(), "OBERTH_SECRETS_DIR="+dir)
		return a.runDeliveredSecretCommand(ctx, command, started, clock.RealClock{}.Now)
	}}
	err = store.DeliverBroker(fetchCtx, delivery)
	if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) && fetchCtx.Err() != nil {
		return errSecretStartExpired
	}
	return err
}

var errSecretStartExpired = errors.New("command startup timed out")
var errSecretStartInvalid = errors.New("invalid command startup deadline")

func (a application) secretDeliveryContext(ctx context.Context) (context.Context, context.CancelFunc, error) {
	cutoff, err := a.secretCommandStartDeadline()
	if err != nil {
		return nil, nil, err
	}
	if cutoff.IsZero() {
		return ctx, func() {}, nil
	}
	if !(clock.RealClock{}).Now().Before(cutoff) {
		return nil, nil, errSecretStartExpired
	}
	fetch, cancel := context.WithDeadline(ctx, cutoff)
	return fetch, cancel, nil
}

func (a application) secretCommandStartDeadline() (time.Time, error) {
	raw := a.env(runtimeconfig.HoldStartDeadlineEnv)
	if raw == "" {
		return time.Time{}, nil
	}
	deadline, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil || deadline.IsZero() {
		return time.Time{}, errSecretStartInvalid
	}
	return deadline, nil
}

func (a application) runDeliveredSecretCommand(ctx context.Context, command *exec.Cmd, started *os.File, now func() time.Time) error {
	command.Env = slices.DeleteFunc(command.Environ(), func(v string) bool {
		return strings.HasPrefix(v, runtimeconfig.HoldCommandFDEnv+"=") || strings.HasPrefix(v, runtimeconfig.HoldStartDeadlineEnv+"=")
	})
	deadline, err := a.secretCommandStartDeadline()
	if err != nil {
		return err
	}
	if !deadline.IsZero() && !now().Before(deadline) {
		return errSecretStartExpired
	}
	err = command.Start()
	if err == nil {
		if started != nil {
			_, _ = started.Write([]byte{1})
			_ = started.Close()
		}
		err = command.Wait()
	}
	return errors.Join(ctx.Err(), err)
}

func projectedStoreToken(path string) ([]byte, error) {
	return readStoreProjection(path, "token-file", 64<<10)
}

// Read bounded CA/token inputs through the kubelet's projection symlinks.
func readStoreProjection(path, flagName string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, storeProjectionProblem(path, flagName, err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(data) == 0 || int64(len(data)) > limit {
		clear(data)
		return nil, storeProjectionProblem(path, flagName, err)
	}
	return data, nil
}

func storeProjectionProblem(path, flagName string, cause error) error {
	problem := publicerr.New(publicerr.InvalidInput, "Secret-store input file is missing or invalid.", "Check the named file, its size and its mount, then retry.", cause)
	problem.Context = []string{"Input: --" + flagName, "File: " + path}
	return problem
}
