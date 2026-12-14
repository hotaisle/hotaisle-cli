package cli

import (
	"context"
	"fmt"
	"strconv"

	"github.com/hotaisle/hotaisle-cli/internal/config"
	"github.com/hotaisle/hotaisle-go/api"
	"github.com/urfave/cli/v3"
)

func newCommandDoctor(app *App) *cli.Command {
	return &cli.Command{
		Name: "doctor", Usage: "Check authentication, team access, balance, and registered SSH keys without changing anything.",
		OnUsageError: usageError,
		Action: func(ctx context.Context, cmd *cli.Command) error {
			session, err := app.authenticate(ctx)
			if err != nil {
				return err
			}
			user, userTeams, err := session.GetUser(ctx)
			if err != nil {
				return err
			}
			userResp, err := buildGetUserResponse(user, userTeams)
			if err != nil {
				return err
			}
			if err := validateTeam(userResp.Teams, app.defaultTeam()); err != nil {
				return err
			}
			keys, err := session.ListSSHKeys(ctx)
			if err != nil {
				return err
			}
			unwrappedKeys, err := unwrapSSHKeys(keys)
			if err != nil {
				return err
			}
			balance, err := session.GetTeamBalance(ctx, app.defaultTeam())
			if err != nil {
				return err
			}
			warnings := []string{}
			if len(unwrappedKeys) == 0 {
				warnings = append(warnings, "Register an SSH public key before provisioning: hotaisle setup --ssh-key-file ~/.ssh/id_ed25519.pub")
			}
			if balance.AvailableBalance <= balance.MinimumBalance {
				warnings = append(warnings, "Team balance is at or below the minimum; provisioning may be unavailable. Check hotaisle team balance --handle "+app.defaultTeam())
			}
			if structuredOutput(cmd) {
				return app.printResult(struct {
					Authenticated     bool             `json:"authenticated"`
					AuthMethod        string           `json:"auth_method,omitempty"`
					SSHKeyFingerprint string           `json:"ssh_key_fingerprint,omitempty"`
					Team              string           `json:"team"`
					SSHKeyCount       int              `json:"ssh_key_count"`
					Balance           *api.BalanceInfo `json:"balance"`
					Warnings          []string         `json:"warnings"`
				}{true, app.sessionMode, app.sessionSSHKey, app.defaultTeam(), len(unwrappedKeys), balance, warnings})
			}
			authSummary := "OK"
			switch app.sessionMode {
			case config.AuthMethodSSH:
				if app.sessionSSHKey != "" {
					authSummary = fmt.Sprintf("OK (ssh, %s)", app.sessionSSHKey)
				} else {
					authSummary = "OK (ssh)"
				}
			case config.AuthMethodAPIKey:
				authSummary = "OK (api_key)"
			}
			if _, err := fmt.Fprintf(
				app.writer(),
				"Authentication: %s\nTeam: %s\nRegistered SSH keys: %d\nBalance: %s USD\nCurrent spend: %s USD/hour\n",
				authSummary,
				app.defaultTeam(),
				len(unwrappedKeys),
				textMoney(strconv.FormatInt(balance.AvailableBalance, 10)),
				textMoney(strconv.FormatFloat(balance.HourlyRate, 'f', -1, 64)),
			); err != nil {
				return err
			}
			for _, warning := range warnings {
				if _, err := fmt.Fprintln(app.writer(), "Warning:", warning); err != nil {
					return err
				}
			}
			return nil
		},
	}
}
