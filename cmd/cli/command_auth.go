package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/hotaisle/hotaisle-cli/internal/config"
	"github.com/hotaisle/hotaisle-cli/internal/sshauth"
	"github.com/hotaisle/hotaisle-go"
	"github.com/hotaisle/hotaisle-go/api"
	"github.com/urfave/cli/v3"
	"golang.org/x/term"
)

const (
	defaultEmailLoginTimeout = 10 * time.Minute
	maxCLIKeyLabelBytes      = 100
)

func newCommandLogout(app *App) *cli.Command {
	return &cli.Command{
		Name:         "logout",
		Usage:        "Remove saved credentials from the selected configuration file.",
		Description:  "Clears stored API tokens and SSH authentication settings locally without revoking API keys on the server.",
		OnUsageError: usageError,
		Action:       app.logout,
	}
}

func (app *App) logout(ctx context.Context, cmd *cli.Command) error {
	_ = ctx
	hadToken := app.Config != nil && strings.TrimSpace(app.Config.ApiToken) != ""
	hadCreds := app.Config != nil && app.Config.HasCredentials()
	envTokenSet := strings.TrimSpace(os.Getenv("HOTAISLE_API_TOKEN")) != ""
	if hadCreds {
		app.Config.ClearCredentials()
		if err := config.Save(app.Config); err != nil {
			return err
		}
	}
	if structuredOutput(cmd) {
		return app.printResult(struct {
			Success             bool `json:"success"`
			Cleared             bool `json:"cleared"`
			EnvTokenStillActive bool `json:"env_token_still_active,omitzero"`
		}{true, hadCreds, envTokenSet})
	}
	if !hadCreds {
		if _, err := fmt.Fprintln(app.writer(), "No saved credentials were configured."); err != nil {
			return err
		}
	} else {
		if _, err := fmt.Fprintln(app.writer(), "Cleared saved credentials."); err != nil {
			return err
		}
		if hadToken {
			if _, err := fmt.Fprintln(app.writer(), "Note: API keys remain active on the server until deleted with 'hotaisle api-keys delete' or ssh admin.hotaisle.app."); err != nil {
				return err
			}
		}
	}
	if envTokenSet {
		if _, err := fmt.Fprintln(app.writer(), "Note: HOTAISLE_API_TOKEN is still set in your environment."); err != nil {
			return err
		}
	}
	return nil
}

func (app *App) authenticateWithEmail(ctx context.Context, cmd *cli.Command, email string, timeout time.Duration) (*hotaisle.Session, error) {
	sdkClient, err := app.sdkClient()
	if err != nil {
		return nil, err
	}
	app.closeSession(ctx)

	login, err := sdkClient.BeginEmailLogin(ctx, email)
	if err != nil {
		return nil, err
	}
	_, _ = fmt.Fprintf(
		cmd.ErrWriter,
		"Sign-in email sent to %s.\nOpen the email, compare request code %s on the approval page, and approve only this sign-in.\nWaiting for browser approval...\n",
		terminalCell(login.Email.String()),
		terminalCell(login.Fingerprint()),
	)

	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		approved, err := login.Wait(waitCtx)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				return nil, problem(
					"timeout",
					"Run hotaisle login --email again to request a new approval link.",
					errors.New("timed out waiting for email sign-in approval"),
				)
			}
			if hotaisle.IsStatus(err, http.StatusUnauthorized) {
				return nil, problem(
					"authentication",
					"The email sign-in link expired or is no longer valid. Run hotaisle login --email again.",
					err,
				)
			}
			return nil, err
		}
		if approved {
			break
		}
	}

	session, err := login.Complete(ctx)
	if err != nil {
		if hotaisle.IsStatus(err, http.StatusUnauthorized) {
			return nil, problem(
				"authentication",
				"The email sign-in link expired or was rejected. Run hotaisle login --email again.",
				err,
			)
		}
		return nil, err
	}
	app.session = session
	app.sessionToken = ""
	app.sessionMode = "email"
	app.sessionSSHKey = ""
	return session, nil
}

func passphrasePrompter(file *os.File, errWriter io.Writer) func(string) ([]byte, error) {
	return func(keyPath string) ([]byte, error) {
		if _, err := fmt.Fprintf(errWriter, "Enter passphrase for %s: ", keyPath); err != nil {
			return nil, err
		}
		passphrase, err := term.ReadPassword(int(file.Fd()))
		_, _ = fmt.Fprintln(errWriter)
		if err != nil {
			return nil, err
		}
		return passphrase, nil
	}
}

func classifySSHError(err error) error {
	switch {
	case errors.Is(err, sshauth.ErrUnsupportedKey):
		return problem(
			"invalid_arguments",
			"Use an Ed25519, ECDSA (P-256/P-384/P-521), or RSA (2048-8192 bit) SSH key.",
			err,
		)
	case errors.Is(err, sshauth.ErrPassphraseRequired):
		return problem(
			"authentication",
			"Load the key into ssh-agent with ssh-add, or run in an interactive terminal.",
			err,
		)
	case errors.Is(err, sshauth.ErrAgentUnavailable):
		return problem(
			"authentication",
			"Start ssh-agent and load a registered key with ssh-add, or omit --ssh-agent-only.",
			err,
		)
	case errors.Is(err, sshauth.ErrNoKeys):
		return problem(
			"authentication",
			"Load a registered key into ssh-agent (ssh-add), pass --ssh-identity PATH, or log in with --email or HOTAISLE_API_TOKEN.",
			err,
		)
	case errors.Is(err, sshauth.ErrAuthRejected):
		return problem(
			"authentication",
			"Ensure the SSH public key is registered on your Hot Aisle account, pass --ssh-identity PATH, or log in with --email.",
			err,
		)
	case os.IsNotExist(err):
		return problem(
			"configuration",
			"Check the --ssh-identity file path.",
			err,
		)
	default:
		return err
	}
}

func defaultCLIKeyLabel() string {
	host, err := os.Hostname()
	if err != nil {
		return "hotaisle-cli"
	}
	host = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(host))
	if host == "" {
		return "hotaisle-cli"
	}
	label := "hotaisle-cli (" + host + ")"
	if len(label) > maxCLIKeyLabelBytes {
		label = label[:maxCLIKeyLabelBytes-1] + ")"
	}
	return label
}

func apiKeyTeamRoles(teams []api.UserTeam) []api.UserAPIKeyTeamRoles {
	grants := make([]api.UserAPIKeyTeamRoles, 0, len(teams))
	for _, team := range teams {
		if team.Invitation || team.Handle == "" {
			continue
		}
		sourceRoles := team.Roles
		if len(sourceRoles) == 0 {
			sourceRoles = team.EffectiveRoles
		}
		roles := make([]string, 0, len(sourceRoles))
		for _, role := range sourceRoles {
			if api.ValidTeamRole(role) && !slices.Contains(roles, role) {
				roles = append(roles, role)
			}
		}
		if len(roles) > 0 {
			grants = append(grants, api.UserAPIKeyTeamRoles{
				Team:  team.Handle,
				Roles: roles,
			})
		}
	}
	return grants
}
