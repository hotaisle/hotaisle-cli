package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/hotaisle/hotaisle-cli/internal/config"
	"github.com/hotaisle/hotaisle-cli/internal/log"
	"github.com/hotaisle/hotaisle-cli/internal/sshauth"
	"github.com/hotaisle/hotaisle-go"
	"github.com/hotaisle/hotaisle-go/api"

	"github.com/urfave/cli/v3"
)

func Run() {
	// Cancel context on the first interrupt/termination signal, then restore
	// default OS signal handling so a second Ctrl+C exits immediately.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	stopAfterCancel := context.AfterFunc(ctx, stop)
	defer stopAfterCancel()

	code := Execute(ctx, os.Args, os.Stdout, os.Stderr)
	if code != 0 {
		os.Exit(code)
	}
}

// Execute runs a command with explicit output streams and reports its exit code.
// Client options allow embedding the CLI with a custom HTTP transport or base URL.
func Execute(ctx context.Context, args []string, stdout, stderr io.Writer, opts ...hotaisle.Option) int {
	cmd := NewCommand(opts...)
	cmd.Writer, cmd.ErrWriter = stdout, stderr
	if err := cmd.Run(ctx, args); err != nil {
		return reportError(cmd, err)
	}
	return 0
}

// NewCommand constructs a CLI without reading credentials or writing files.
func NewCommand(opts ...hotaisle.Option) *cli.Command {
	app, err := makeApp(opts...)
	if err != nil {
		app.clientErr = err
	}
	addHelpCommands(app.AppCli)
	return app.AppCli
}

type App struct {
	AppCli    *cli.Command
	Config    *config.Config
	Client    *hotaisle.Client
	clientErr error

	session       *hotaisle.Session
	sessionToken  api.APIToken
	sessionMode   string
	sessionSSHKey string
}

func makeCommands(app *App) []*cli.Command {
	return []*cli.Command{
		newCommandQuickstart(app),
		newCommandSetup(app),
		newCommandLogout(app),
		newCommandDoctor(app),
		newCommandWhoami(app),
		newCommandSSHKeys(app),
		newCommandAPIKeys(app),
		newCommandRentals(app),
		newCommandDirectSSH(app),
		newCommandVirtualMachine(app),
		newCommandBareMetal(app),
		newCommandTeam(app),
		newCommandUser(app),
		newCommandConfig(app),
	}
}

func makeApp(opts ...hotaisle.Option) (*App, error) {
	app := &App{
		Config: config.NewConfig(),
	}
	sdkClient, clientErr := newSDKClient(Version, opts...)
	app.Client = sdkClient
	app.clientErr = clientErr

	app.AppCli = &cli.Command{
		Usage:       "Manage Hot Aisle resources from your terminal.",
		Description: "Start with 'hotaisle quickstart' for the installed version's agent skill.\nLogin: hotaisle login | SSH keys: hotaisle ssh-keys add KEY.pub\nRental options: hotaisle offers | Connect: hotaisle ssh --vm NAME\nOutput defaults to human-readable text. Use --json for JSON or --agent for Markdown.",
		Version: fmt.Sprintf("%s (commit: %s, branch: %s)\nBuilt by: %s at %s\nGo version: %s",
			Version, Commit, Branch, BuildBy, BuildTime, GoVersion),
		EnableShellCompletion: true,
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Args().Present() {
				return invalid("unknown command: " + cmd.Args().First())
			}
			return cli.ShowRootCommandHelp(cmd)
		},
		Before: func(ctx context.Context, cmd *cli.Command) (context.Context, error) {
			if cmd.Bool("json") && cmd.Bool("agent") {
				return ctx, invalid("choose either --json or --agent")
			}
			if localDocumentation(cmd) {
				return ctx, nil
			}
			path := cmd.String("config-file")
			cfg, err := config.Load(&path)
			if err != nil {
				return ctx, problem("configuration", "Check --config-file or HOTAISLE_CONFIG_FILE; help works without a valid config.", err)
			}
			app.Config = cfg
			if structuredOutput(cmd) {
				slog.SetDefault(slog.New(slog.NewJSONHandler(cmd.ErrWriter, &slog.HandlerOptions{Level: slog.LevelError})))
			} else if err := setupLogging(cfg.LogLevel); err != nil {
				return ctx, err
			}
			return ctx, nil
		},
		After: func(ctx context.Context, _ *cli.Command) error {
			app.closeSession(ctx)
			return nil
		},
		ExitErrHandler: func(context.Context, *cli.Command, error) {},
		OnUsageError:   usageError,
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "json", Usage: "Emit JSON results and structured errors with categorized exit codes"},
			&cli.BoolFlag{Name: "agent", Usage: "Emit Markdown results and errors, never prompt, and use categorized exit codes"},
			&cli.StringFlag{
				Name:    "config-file",
				Aliases: []string{"c"},
				Usage:   "Path to the config file",
				Value:   config.Pretty,
				Sources: cli.EnvVars("HOTAISLE_CONFIG_FILE"),
			},
		},
		Commands: makeCommands(app),
	}

	return app, clientErr
}

func localDocumentation(root *cli.Command) bool {
	if !root.Args().Present() {
		return true
	}
	command := root
	for _, name := range root.Args().Slice() {
		command = command.Command(name)
		if command == nil {
			return false
		}
		if command.Name == "help" || command.Name == "quickstart" {
			return true
		}
	}
	return false
}

// Supply help commands explicitly so their errors follow the same output
// contract as every other command, including nested help and aliases.
func addHelpCommands(parent *cli.Command) {
	for _, child := range parent.Commands {
		addHelpCommands(child)
	}
	if len(parent.Commands) == 0 {
		return
	}
	parent.Commands = append(parent.Commands, &cli.Command{
		Name: "help", Aliases: []string{"h"}, Usage: "Show commands or help for a command.",
		ArgsUsage: "[command...]", OnUsageError: usageError,
		Action: func(ctx context.Context, cmd *cli.Command) error {
			target := parent
			for _, name := range cmd.Args().Slice() {
				target = target.Command(name)
				if target == nil {
					return invalid("unknown help topic: " + name)
				}
			}
			if target == cmd.Root() {
				return cli.ShowRootCommandHelp(target)
			}
			return cli.ShowSubcommandHelp(target)
		},
	})
}

func (app *App) token() string {
	if token := strings.TrimSpace(os.Getenv("HOTAISLE_API_TOKEN")); token != "" {
		return token
	}
	if app.Config == nil {
		return ""
	}
	return app.Config.ApiToken
}

func (app *App) defaultTeam() string {
	if team := strings.TrimSpace(os.Getenv("HOTAISLE_DEFAULT_TEAM")); team != "" {
		return team
	}
	if app.Config == nil {
		return ""
	}
	return app.Config.DefaultTeam
}

func (app *App) sdkClient() (*hotaisle.Client, error) {
	if app.clientErr != nil {
		return nil, problem("configuration", "Check the API client configuration.", app.clientErr)
	}
	if app.Client == nil {
		sdkClient, err := newSDKClient(Version)
		if err != nil {
			return nil, problem("configuration", "Check the API client configuration.", err)
		}
		app.Client = sdkClient
	}
	return app.Client, nil
}

func (app *App) authenticate(ctx context.Context) (*hotaisle.Session, error) {
	if envToken := strings.TrimSpace(os.Getenv("HOTAISLE_API_TOKEN")); envToken != "" {
		return app.authenticateWithToken(ctx, envToken)
	}
	if envMethod := strings.ToLower(strings.TrimSpace(os.Getenv("HOTAISLE_AUTH_METHOD"))); envMethod != "" {
		switch envMethod {
		case config.AuthMethodSSH:
			session, _, err := app.authenticateWithSSH(ctx, app.savedSSHOptions(app.AppCli))
			return session, err
		case config.AuthMethodAPIKey, "api-key":
			return app.authenticateWithToken(ctx, app.savedToken())
		default:
			return nil, problem("configuration", "Set HOTAISLE_AUTH_METHOD to ssh or api_key.", fmt.Errorf("invalid HOTAISLE_AUTH_METHOD %q", envMethod))
		}
	}
	if app.Config != nil && app.Config.EffectiveAuthMethod() == config.AuthMethodSSH {
		session, _, err := app.authenticateWithSSH(ctx, app.savedSSHOptions(app.AppCli))
		return session, err
	}
	return app.authenticateWithToken(ctx, app.savedToken())
}

func (app *App) savedToken() string {
	if app.Config == nil {
		return ""
	}
	return app.Config.ApiToken
}

func (app *App) savedSSHOptions(cmd *cli.Command) sshauth.Options {
	opts := sshauth.Options{}
	if app.Config != nil {
		opts.Identity = app.Config.SSHIdentity
		opts.PreferredFingerprint = app.Config.SSHKeyFingerprint
		opts.AgentOnly = app.Config.SSHAgentOnly
	}
	if file, interactive := interactiveInput(cmd); interactive {
		opts.Interactive = true
		opts.PassphrasePrompt = passphrasePrompter(file, app.errWriter())
	}
	return opts
}

func (app *App) authenticateWithToken(ctx context.Context, rawToken string) (*hotaisle.Session, error) {
	sdkClient, err := app.sdkClient()
	if err != nil {
		return nil, err
	}
	token := normalizeAPIToken(rawToken)
	if token == "" {
		return nil, missingToken()
	}
	if app.session != nil && app.sessionMode == config.AuthMethodAPIKey && app.sessionToken == token {
		return app.session, nil
	}
	app.closeSession(ctx)
	session, err := sdkClient.AuthenticateAPIKey(ctx, token)
	if err != nil {
		return nil, err
	}
	app.session = session
	app.sessionToken = token
	app.sessionMode = config.AuthMethodAPIKey
	app.sessionSSHKey = ""
	return session, nil
}

func (app *App) authenticateWithSSH(ctx context.Context, opts sshauth.Options) (*hotaisle.Session, sshauth.Candidate, error) {
	sdkClient, err := app.sdkClient()
	if err != nil {
		return nil, sshauth.Candidate{}, err
	}
	if app.session != nil && app.sessionMode == config.AuthMethodSSH && opts.Identity == "" &&
		(opts.PreferredFingerprint == "" || opts.PreferredFingerprint == app.sessionSSHKey) {
		return app.session, sshauth.Candidate{Fingerprint: app.sessionSSHKey}, nil
	}
	app.closeSession(ctx)
	session, candidate, err := sshauth.Authenticate(ctx, sdkClient, opts)
	if err != nil {
		return nil, sshauth.Candidate{}, classifySSHError(err)
	}
	app.session = session
	app.sessionToken = ""
	app.sessionMode = config.AuthMethodSSH
	app.sessionSSHKey = candidate.Fingerprint
	return session, candidate, nil
}

func (app *App) closeSession(ctx context.Context) {
	if app.session == nil {
		return
	}
	endCtx := ctx
	var cancel context.CancelFunc
	if app.session.SessionHandle() != "" {
		endCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
	}
	_ = app.session.End(endCtx)
	app.session = nil
	app.sessionToken = ""
	app.sessionMode = ""
	app.sessionSSHKey = ""
}

func (app *App) errWriter() io.Writer {
	if app.AppCli != nil && app.AppCli.ErrWriter != nil {
		return app.AppCli.ErrWriter
	}
	return os.Stderr
}

// setupLogging initializes the logging configuration
func setupLogging(level string) error {
	// Set up logging
	logLevel, err := log.ParseLevel(level)
	if err != nil {
		printErrorf("Invalid log level: %s\n", level)
		logLevel = log.LevelInfo
	}
	slog.SetDefault(log.NewConsoleHandler(logLevel))
	slog.SetLogLoggerLevel(logLevel)
	return nil
}

// printErrorf prints a formatted error message to stderr
func printErrorf(format string, args ...any) {
	_, _ = fmt.Fprintf(os.Stderr, format, args...)
}
