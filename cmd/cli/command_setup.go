package cli

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"os"
	"slices"
	"strings"

	"github.com/hotaisle/hotaisle-cli/internal/config"
	"github.com/hotaisle/hotaisle-cli/internal/sshauth"
	"github.com/hotaisle/hotaisle-go"
	"github.com/hotaisle/hotaisle-go/api"
	"github.com/urfave/cli/v3"
	"golang.org/x/term"
)

type loginMethod string

const (
	loginMethodToken loginMethod = "api_key"
	loginMethodSSH   loginMethod = "ssh"
	loginMethodEmail loginMethod = "email"
)

func newCommandSetup(app *App) *cli.Command {
	return &cli.Command{
		Name: "setup", Aliases: []string{"login"}, Usage: "Authenticate via SSH, email link, or API token, select a team, and configure SSH access.",
		Description:  "Supports SSH login (using ssh-agent or a local identity file), email approval links, and API keys.\nPrompts only in a terminal. Agents can use HOTAISLE_API_TOKEN or --ssh with ssh-agent and --non-interactive --team HANDLE.",
		OnUsageError: usageError,
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "non-interactive", Usage: "Never prompt; report missing information instead"},
			&cli.BoolFlag{Name: "ssh", Usage: "Authenticate with an SSH key from ssh-agent or a local identity file"},
			&cli.StringFlag{Name: "ssh-identity", Aliases: []string{"i"}, Usage: "SSH key file (private key or matching .pub for ssh-agent) to authenticate with"},
			&cli.BoolFlag{Name: "ssh-agent-only", Usage: "Authenticate using only keys loaded in ssh-agent (never read private key files)"},
			&cli.StringFlag{Name: "email", Usage: "Authenticate by sending a sign-in approval link to this email address"},
			&cli.BoolFlag{Name: "token-stdin", Usage: "Read the API token from stdin instead of environment or saved credentials"},
			&cli.BoolFlag{Name: "create-api-key", Usage: "Mint and save a CLI API key after SSH login instead of authenticating with SSH on each command"},
			&cli.StringFlag{Name: "key-label", Usage: "Descriptive label for a CLI API key created during email or SSH login"},
			&cli.DurationFlag{Name: "timeout", Value: defaultEmailLoginTimeout, Usage: "Maximum time to wait for email sign-in approval"},
			&cli.StringFlag{Name: "team", Usage: "Default team handle (automatically selected for a single team)"},
			&cli.StringFlag{Name: "ssh-key-file", Usage: "Register this SSH public key file if it is not already registered"},
		},
		Action: app.setup,
	}
}

func interactiveInput(cmd *cli.Command) (*os.File, bool) {
	if cmd == nil {
		return nil, false
	}
	file, ok := cmd.Root().Reader.(*os.File)
	return file, ok && term.IsTerminal(int(file.Fd())) && !cmd.Bool("non-interactive") && !structuredOutput(cmd)
}

func prompt(ctx context.Context, reader *bufio.Reader, writer io.Writer, message string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if _, err := fmt.Fprint(writer, message); err != nil {
		return "", err
	}
	type readResult struct {
		line string
		err  error
	}
	done := make(chan readResult, 1)
	go func() {
		line, err := reader.ReadString('\n')
		done <- readResult{line, err}
	}()
	select {
	case res := <-done:
		if res.err != nil && (!errors.Is(res.err, io.EOF) || len(res.line) == 0) {
			if errors.Is(res.err, io.EOF) {
				_, _ = fmt.Fprintln(writer)
			}
			return "", res.err
		}
		return strings.TrimSpace(res.line), nil
	case <-ctx.Done():
		_, _ = fmt.Fprintln(writer)
		return "", ctx.Err()
	}
}

func readPassword(ctx context.Context, file *os.File, errWriter io.Writer) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fd := int(file.Fd())
	oldState, stateErr := term.GetState(fd)

	type readResult struct {
		data []byte
		err  error
	}
	done := make(chan readResult, 1)
	go func() {
		data, err := term.ReadPassword(fd)
		done <- readResult{data, err}
	}()
	select {
	case res := <-done:
		_, _ = fmt.Fprintln(errWriter)
		if res.err != nil {
			return nil, res.err
		}
		return res.data, nil
	case <-ctx.Done():
		if stateErr == nil {
			_ = term.Restore(fd, oldState)
		}
		_, _ = fmt.Fprintln(errWriter)
		return nil, ctx.Err()
	}
}

func readAllWithContext(ctx context.Context, r io.Reader, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	type readResult struct {
		data []byte
		err  error
	}
	done := make(chan readResult, 1)
	go func() {
		data, err := io.ReadAll(io.LimitReader(r, limit))
		done <- readResult{data, err}
	}()
	select {
	case res := <-done:
		return res.data, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (app *App) resolveSetupMethod(
	ctx context.Context,
	cmd *cli.Command,
	reader *bufio.Reader,
	interactive bool,
) (loginMethod, string, error) {
	wantSSH := cmd.Bool("ssh") || strings.TrimSpace(cmd.String("ssh-identity")) != "" || cmd.Bool("ssh-agent-only")
	wantEmail := cmd.IsSet("email")
	wantTokenStdin := cmd.Bool("token-stdin")

	selected := 0
	for _, flag := range []bool{wantSSH, wantEmail, wantTokenStdin} {
		if flag {
			selected++
		}
	}
	if selected > 1 {
		return "", "", invalid("choose only one of --ssh, --email, or --token-stdin")
	}
	if cmd.Bool("create-api-key") && wantTokenStdin {
		return "", "", invalid("--create-api-key cannot be used with --token-stdin")
	}
	if cmd.IsSet("timeout") && cmd.Duration("timeout") <= 0 {
		return "", "", invalid("--timeout must be greater than zero")
	}
	if cmd.IsSet("timeout") && !wantEmail && (wantSSH || wantTokenStdin) {
		return "", "", invalid("--timeout only applies to --email login")
	}
	if cmd.IsSet("key-label") && (wantTokenStdin || (wantSSH && !cmd.Bool("create-api-key"))) {
		return "", "", invalid("--key-label requires --email or --ssh --create-api-key")
	}

	if wantEmail {
		if structuredOutput(cmd) {
			return "", "", problem(
				"invalid_arguments",
				"Run hotaisle login --email in a terminal for browser approval, or use --ssh or HOTAISLE_API_TOKEN for structured automation.",
				errors.New("email login requires interactive browser verification and cannot run with --json or --agent"),
			)
		}
		parsed, err := parseLoginEmail(cmd.String("email"))
		if err != nil {
			return "", "", err
		}
		return loginMethodEmail, parsed, nil
	}
	if wantSSH {
		return loginMethodSSH, "", nil
	}
	if wantTokenStdin {
		return loginMethodToken, "", nil
	}
	if strings.TrimSpace(os.Getenv("HOTAISLE_API_TOKEN")) != "" {
		return loginMethodToken, "", nil
	}
	if app.Config != nil && app.Config.EffectiveAuthMethod() == config.AuthMethodSSH {
		return loginMethodSSH, "", nil
	}
	if app.token() != "" {
		return loginMethodToken, "", nil
	}
	if !interactive {
		return "", "", missingToken()
	}

	defaultChoice := "2"
	if sshauth.HasAgentKeys(ctx) {
		defaultChoice = "1"
	}
	_, _ = fmt.Fprintln(cmd.ErrWriter, "Select an authentication method:")
	_, _ = fmt.Fprintln(cmd.ErrWriter, "  1. SSH key (ssh-agent or local key)")
	_, _ = fmt.Fprintln(cmd.ErrWriter, "  2. Email link")
	_, _ = fmt.Fprintln(cmd.ErrWriter, "  3. API token")
	choice, err := prompt(ctx, reader, cmd.ErrWriter, fmt.Sprintf("Method [%s]: ", defaultChoice))
	if err != nil {
		return "", "", err
	}
	if choice == "" {
		choice = defaultChoice
	}
	switch strings.ToLower(choice) {
	case "1", "ssh":
		return loginMethodSSH, "", nil
	case "2", "email":
		rawEmail, err := prompt(ctx, reader, cmd.ErrWriter, "Email address: ")
		if err != nil {
			return "", "", err
		}
		parsed, err := parseLoginEmail(rawEmail)
		if err != nil {
			return "", "", err
		}
		return loginMethodEmail, parsed, nil
	case "3", "token", "api-key", "api_key":
		if cmd.Bool("create-api-key") || cmd.IsSet("key-label") {
			return "", "", invalid("--create-api-key and --key-label cannot be used with API token login")
		}
		return loginMethodToken, "", nil
	default:
		return "", "", invalid(fmt.Sprintf("unknown authentication method %q; choose 1 (ssh), 2 (email), or 3 (token)", choice))
	}
}

func parseLoginEmail(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", invalid("email address is required")
	}
	addr, err := mail.ParseAddress(trimmed)
	if err != nil || addr.Name != "" || addr.Address != trimmed {
		return "", invalid("enter a valid email address")
	}
	return api.NewEmail(addr.Address).String(), nil
}

func (app *App) setup(ctx context.Context, cmd *cli.Command) error {
	file, interactive := interactiveInput(cmd)
	reader := bufio.NewReader(cmd.Root().Reader)

	method, email, err := app.resolveSetupMethod(ctx, cmd, reader, interactive)
	if err != nil {
		return err
	}

	var (
		session       *hotaisle.Session
		token         string
		sshCandidate  sshauth.Candidate
		sshIdentity   string
		sshAgentOnly  bool
		apiKeyPrefix  string
		apiKeyLabel   string
		savedAuthMode string
	)

	switch method {
	case loginMethodToken:
		token = app.token()
		if cmd.Bool("token-stdin") {
			if file != nil && term.IsTerminal(int(file.Fd())) {
				return invalid("--token-stdin requires piped input; run setup without it for a hidden token prompt")
			}
			data, err := readAllWithContext(ctx, reader, 65537)
			if err != nil {
				return err
			}
			if len(data) > 65536 {
				return invalid("API token input exceeds 64 KiB")
			}
			token = strings.TrimSpace(string(data))
		} else if token == "" && interactive {
			_, _ = fmt.Fprint(cmd.ErrWriter, "Create an API key in personal settings via ssh admin.hotaisle.app.\nAPI token (hidden): ")
			data, err := readPassword(ctx, file, cmd.ErrWriter)
			if err != nil {
				return err
			}
			token = strings.TrimSpace(string(data))
		}
		session, err = app.authenticateWithToken(ctx, token)
		if err != nil {
			return err
		}
	case loginMethodSSH:
		explicitSSH := cmd.Bool("ssh") || strings.TrimSpace(cmd.String("ssh-identity")) != "" || cmd.Bool("ssh-agent-only")
		sshIdentity = strings.TrimSpace(cmd.String("ssh-identity"))
		sshAgentOnly = cmd.Bool("ssh-agent-only")
		var preferredFP string
		if !explicitSSH && app.Config != nil {
			sshIdentity = app.Config.SSHIdentity
			sshAgentOnly = app.Config.SSHAgentOnly
			preferredFP = app.Config.SSHKeyFingerprint
		} else if sshIdentity == "" && app.Config != nil {
			preferredFP = app.Config.SSHKeyFingerprint
		}
		sshOpts := sshauth.Options{
			Identity:             sshIdentity,
			PreferredFingerprint: preferredFP,
			AgentOnly:            sshAgentOnly,
			Interactive:          interactive,
		}
		if interactive {
			sshOpts.PassphrasePrompt = passphrasePrompter(file, cmd.ErrWriter)
		}
		session, sshCandidate, err = app.authenticateWithSSH(ctx, sshOpts)
		if err != nil {
			return err
		}
	case loginMethodEmail:
		session, err = app.authenticateWithEmail(ctx, cmd, email, cmd.Duration("timeout"))
		if err != nil {
			return err
		}
	}

	user, userTeams, err := session.GetUser(ctx)
	if err != nil {
		return err
	}
	userResp, err := buildGetUserResponse(user, userTeams)
	if err != nil {
		return err
	}
	teams := slices.DeleteFunc(slices.Clone(userResp.Teams), func(team api.UserTeam) bool { return team.Invitation })
	team := strings.TrimSpace(cmd.String("team"))
	explicitTeam := cmd.IsSet("team")
	if team == "" {
		if envTeam := strings.TrimSpace(os.Getenv("HOTAISLE_DEFAULT_TEAM")); envTeam != "" {
			team = envTeam
			explicitTeam = true
		} else {
			team = app.defaultTeam()
			if team != "" && !slices.ContainsFunc(teams, func(t api.UserTeam) bool { return t.Handle == team }) {
				team = ""
			}
		}
	}
	if team == "" && len(teams) == 1 {
		team = teams[0].Handle
	}
	if team == "" && interactive && len(teams) > 0 {
		for _, t := range teams {
			_, _ = fmt.Fprintf(cmd.ErrWriter, "  %s (%s)\n", t.Handle, t.Name)
		}
		team, err = prompt(ctx, reader, cmd.ErrWriter, "Default team handle: ")
		if err != nil {
			return err
		}
	}
	if len(teams) > 0 || explicitTeam || method == loginMethodToken {
		if err := validateTeam(teams, team); err != nil {
			return err
		}
	}

	rawKeys, err := session.ListSSHKeys(ctx)
	if err != nil {
		return err
	}
	keys, err := unwrapSSHKeys(rawKeys)
	if err != nil {
		return err
	}
	keyFile := cmd.String("ssh-key-file")
	if keyFile == "" && len(keys) == 0 && interactive {
		keyFile, err = prompt(ctx, reader, cmd.ErrWriter, "SSH public key file (Enter to skip): ")
		if err != nil {
			return err
		}
	}
	if keyFile != "" {
		key, err := readPublicKey(keyFile)
		if err != nil {
			return err
		}
		added, existing, err := registerSSHKey(ctx, session, key, keys)
		if err != nil {
			return err
		}
		if !existing {
			keys = append(keys, *added)
		}
	}

	switch {
	case method == loginMethodToken:
		app.Config.ClearCredentials()
		app.Config.ApiToken = token
		app.Config.DefaultTeam = team
		savedAuthMode = config.AuthMethodAPIKey
	case method == loginMethodSSH && !cmd.Bool("create-api-key"):
		app.Config.ClearCredentials()
		app.Config.AuthMethod = config.AuthMethodSSH
		app.Config.SSHKeyFingerprint = sshCandidate.Fingerprint
		app.Config.SSHIdentity = sshIdentity
		app.Config.SSHAgentOnly = sshAgentOnly
		app.Config.DefaultTeam = team
		savedAuthMode = config.AuthMethodSSH
	default:
		apiKeyLabel = strings.TrimSpace(cmd.String("key-label"))
		if apiKeyLabel == "" {
			apiKeyLabel = defaultCLIKeyLabel()
		}
		createdKey, mintedToken, err := session.CreateAPIKey(ctx, apiKeyLabel, api.RoleOwner, apiKeyTeamRoles(teams)...)
		if err != nil {
			return err
		}
		apiKeyPrefix = createdKey.Prefix
		app.Config.ClearCredentials()
		app.Config.AuthMethod = config.AuthMethodAPIKey
		app.Config.ApiToken = mintedToken.Token()
		app.Config.DefaultTeam = team
		savedAuthMode = config.AuthMethodAPIKey
	}

	if err := config.Save(app.Config); err != nil {
		return err
	}

	next := []string{}
	if team == "" {
		next = append(next, "Create a team (hotaisle team create) or accept a pending invitation (hotaisle team invitations)")
	}
	if len(keys) == 0 {
		next = append(next, "Register an SSH public key before provisioning: hotaisle setup --ssh-key-file ~/.ssh/id_ed25519.pub")
	}
	if team != "" {
		next = append(next, "hotaisle doctor", "hotaisle vm available")
	} else {
		next = append(next, "hotaisle whoami")
	}
	if savedAuthMode == config.AuthMethodSSH && strings.TrimSpace(os.Getenv("HOTAISLE_API_TOKEN")) != "" {
		next = append(next, "Unset HOTAISLE_API_TOKEN to use saved SSH authentication instead of the environment token")
	}

	if structuredOutput(cmd) {
		return app.printResult(struct {
			Success           bool     `json:"success"`
			AuthMethod        string   `json:"auth_method,omitempty"`
			SSHKeyFingerprint string   `json:"ssh_key_fingerprint,omitempty"`
			APIKeyPrefix      string   `json:"api_key_prefix,omitempty"`
			Team              string   `json:"team"`
			SSHReady          bool     `json:"ssh_ready"`
			Next              []string `json:"next_steps"`
		}{true, savedAuthMode, sshCandidate.Fingerprint, apiKeyPrefix, team, len(keys) > 0, next})
	}

	var out strings.Builder
	if team != "" {
		fmt.Fprintf(&out, "Setup complete for team %s.\n", team)
	} else {
		out.WriteString("Setup complete.\n")
	}
	switch {
	case savedAuthMode == config.AuthMethodSSH:
		fmt.Fprintf(&out, "Authentication: SSH (%s via %s).\n", sshCandidate.Fingerprint, sshCandidate.Source)
	case apiKeyPrefix != "":
		fmt.Fprintf(&out, "Created API key %s (%s) and saved credentials.\n", apiKeyPrefix, apiKeyLabel)
	}
	fmt.Fprintf(&out, "Next steps:\n  %s\n", strings.Join(next, "\n  "))
	_, err = io.WriteString(app.writer(), out.String())
	return err
}

func missingToken() error {
	return problem("authentication", "Run hotaisle login (with --ssh, --email, or in a terminal), set HOTAISLE_API_TOKEN, or pipe a token to hotaisle setup --token-stdin --non-interactive.", errors.New("no API token configured"))
}

func validateTeam(teams []api.UserTeam, team string) error {
	if len(teams) == 0 {
		return problem("configuration", "Accept a team invitation or check the API key's team permissions.", errors.New("no accessible teams found"))
	}
	if !slices.ContainsFunc(teams, func(t api.UserTeam) bool { return t.Handle == team && !t.Invitation }) {
		handles := make([]string, 0, len(teams))
		for _, t := range teams {
			if !t.Invitation {
				handles = append(handles, t.Handle)
			}
		}
		return problem("configuration", "Pass --team with one of: "+strings.Join(handles, ", "), fmt.Errorf("select an accessible team (requested %q)", team))
	}
	return nil
}

func readPublicKey(path string) (string, error) {
	path, err := config.ResolvePath(path)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read SSH public key: %w", err)
	}
	return validatePublicKey(string(data))
}

func validatePublicKey(value string) (string, error) {
	key := strings.TrimSpace(value)
	parts := strings.Fields(key)
	if strings.Contains(key, "PRIVATE KEY") || strings.ContainsAny(key, "\r\n") || len(parts) < 2 {
		return "", invalid("expected one SSH public key in authorized_keys format; choose the .pub file")
	}
	if _, err := base64.StdEncoding.DecodeString(parts[1]); err != nil {
		return "", invalid("SSH public key contains invalid base64")
	}
	return key, nil
}
