// Command oberth exposes the installation's tool table to people and scripts.
//
// Spec: docs/plans/c11-cli-and-server-composition.md#commands-and-output
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"sync"
	"syscall"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/installer"
)

type application struct {
	in              io.Reader
	out, diagnostic io.Writer
	base            string
	env             func(string) string
	config          client.Config
	server          *serverDependencies
	directory       string
	git             func(context.Context, []string) (string, error)
	install         installationDispatch
	secretExec      installationDispatch
	executable      func() (string, error)
}

func main() {
	ctx, cancel := interruptContext(context.Background())
	defer cancel()
	app := application{in: os.Stdin, out: os.Stdout, diagnostic: os.Stderr, env: os.Getenv}
	os.Exit(app.runProcess(ctx, os.Args))
}

func (a application) runProcess(ctx context.Context, argv []string) int {
	diagnostics, ctx := a.libraryDiagnostics(ctx, len(argv) > 1 && argv[1] == "serve")
	return diagnostics.finish(a.processEntry(ctx, argv))
}

func (a application) processEntry(ctx context.Context, argv []string) int {
	if len(argv) == 2 && argv[1] == "internal-pod-evidence" {
		return a.podEvidence(ctx)
	}
	if code, handled := a.helperEntry(ctx, argv); handled {
		return code
	}
	if len(argv) > 2 && argv[1] == "secretstore" && argv[2] == "exec" {
		return a.run(ctx, argv[1:])
	}
	base, err := profileBase(a.env, os.UserHomeDir)
	if err != nil {
		m := messages()["config"]
		_, _ = fmt.Fprintln(a.diagnostic, m[0]+"\n"+m[1])
		return 1
	}
	a.base = base
	return a.runBinary(ctx, argv)
}

func profileBase(env func(string) string, home func() (string, error)) (string, error) {
	base := env("XDG_CONFIG_HOME")
	if base == "" {
		var err error
		base, err = home()
		if err != nil {
			return "", err
		}
		base = filepath.Join(base, ".config")
	}
	// Local commands do not need an accessible configuration directory.
	// Profile readers and writers report access failures when they use it.
	if resolved, err := installer.ResolveConfigPath(base); err == nil {
		base = resolved
	}
	return filepath.Join(base, "oberth"), nil
}

func (a application) run(ctx context.Context, args []string) (code int) {
	a.config.Diagnostic = a.diagnostic
	if code, ok := a.entry(ctx, args); ok {
		return code
	}
	a.out = terminalOutput(a.out)
	if writer, ok := a.out.(*terminalWriter); ok {
		defer func() {
			if writer.Flush() != nil {
				code = 1
			}
		}()
	}
	return a.runCommand(ctx, args)
}

func (a application) runCommand(ctx context.Context, args []string) int {
	if code, ok := a.flow(ctx, args); ok {
		return code
	}
	options, rest, problems := parseCommon(args)
	rows := commands()
	if catalogueRequested(options, rest, problems) {
		return a.catalogue()
	}
	if helpRequested(options, rest) {
		return a.help(rows, rest, problems)
	}
	if len(rest) == 2 && rest[0] == "tool" && rest[1] == "list" {
		return a.toolList(rows, problems)
	}
	row, tail, ok := findCommand(rows, rest)
	if !ok {
		problems = append(problems, unknownCommand(rest))
	}
	var input []byte
	if ok {
		if row.supportsEventFollow() {
			options.eventFollow = slices.Contains(tail, "--follow")
			tail = slices.DeleteFunc(tail, func(word string) bool { return word == "--follow" })
		}
		input, problems = row.toolArgs(ctx, tail, a.in, problems)
		problems = options.holdWaitProblems(row, input, problems)
	}
	if len(problems) > 0 {
		if ok {
			problems = append(problems, "Run oberth help "+row.path+" for this command.")
		}
		return a.usage(problems)
	}
	return a.remote(ctx, row, input, options)
}

func (a application) remote(ctx context.Context, row command, input []byte, options commonOptions) int {
	resolved, err := a.resolveRemote(row, input, options.transport)
	if err != nil {
		return a.failedDetail(err, options.detail)
	}
	cfg := a.config
	cfg.Options = resolved
	cfg.Diagnostic = a.diagnostic
	remote, err := client.New(cfg)
	if err != nil {
		return a.failedDetail(err, options.detail)
	}
	session := &flowSession{app: a, ctx: ctx, options: options, remote: remote, resolved: resolved}
	defer session.close()
	paths, err := client.ReserveCredentials(a.base, row.definition, resolved)
	if err != nil {
		return a.failedDetail(err, options.detail)
	}
	defer client.CleanupCredentials(paths)
	if options.eventFollow {
		return session.failed(session.followEvents(input))
	}
	if row.definition.LongPoll {
		if err = writeWaitDiagnostic(a.diagnostic, waitingFor(row.definition, input)); err != nil {
			return a.failedDetail(err, options.detail)
		}
	}
	data, refused, err := a.callExplicit(ctx, session, remoteCall{definition: row.definition, input: input, bearerFile: options.bearerFile, afterHolds: options.afterHolds})
	if err != nil {
		return session.failed(err)
	}
	if !refused {
		data, err = client.SaveCredentials(data, paths)
		if err != nil {
			return a.failedDetail(err, options.detail)
		}
	}
	options.input = input
	if err = a.render(data, refused, row.resultOptions(options, refused)); err != nil {
		return a.failedDetail(err, options.detail)
	}
	if refused {
		return 1
	}
	return session.remoteResultExit(row, data, options)
}

func (s *flowSession) remoteResultExit(row command, data []byte, options commonOptions) int {
	if !options.json {
		if err := s.holdRepairNext(row.definition.Name, data, options.input); err != nil {
			return s.failed(err)
		}
	}
	return s.app.remoteResultExit(row, data, options)
}

func (a application) remoteResultExit(row command, data []byte, options commonOptions) int {
	if row.definition.Name == "run_hold_list" && !options.json {
		if err := a.holdListCommands(data); err != nil {
			return a.failedDetail(err, options.detail)
		}
	}
	if row.definition.Name == "run_wait" && !options.json {
		var args apicontract.RunWaitArgs
		_ = json.Unmarshal(options.input, &args)
		if options.afterHolds == nil {
			options.afterHolds = args.AfterHolds
		}
		args.AfterHolds = options.afterHolds
		var result apicontract.WaitResult
		_ = json.Unmarshal(data, &result)
		if err := a.nextTimedOutWait(args, result); err != nil {
			return a.failedDetail(err, options.detail)
		}
		if err := a.nextHoldCommand(data, waitShowsHolds(args.Until, result.HasHoldNotice()), options.afterHolds, ""); err != nil {
			return a.failedDetail(err, options.detail)
		}
	}
	return resultExitCode(row.definition.Name, data)
}

func (a application) toolList(rows []command, problems []string) int {
	if len(problems) > 0 {
		return a.usage(problems)
	}
	for _, row := range rows {
		if _, err := fmt.Fprintln(a.out, row.definition.Name); err != nil {
			return 1
		}
	}
	return 0
}

// The first signal starts graceful shutdown; the next forces exit even when
// the launching process gave this process an ignored interrupt disposition.
func interruptContext(parent context.Context) (context.Context, context.CancelFunc) {
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	ctx, cancel := context.WithCancel(parent)
	stopped := make(chan struct{})
	var once sync.Once
	stop := func() { once.Do(func() { signal.Stop(signals); close(stopped); cancel() }) }
	go func() {
		defer signal.Stop(signals)
		select {
		case <-signals:
			cancel()
		case <-parent.Done():
			cancel()
			return
		case <-stopped:
			return
		}
		select {
		case received := <-signals:
			code := 130
			switch received {
			case syscall.SIGTERM:
				code = 143
			case syscall.SIGHUP:
				code = 129
			}
			os.Exit(code)
		case <-stopped:
		}
	}()
	return ctx, stop
}
