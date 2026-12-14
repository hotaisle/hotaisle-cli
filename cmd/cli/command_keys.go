package cli

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/hotaisle/hotaisle-go"
	"github.com/hotaisle/hotaisle-go/api"
	"github.com/urfave/cli/v3"
)

const sshKeyPropagation = "Managed instances fetch account SSH keys at the next login as hotaisle, including running instances, for teams where the account has the user role. No rebuild is required. Custom SSH configurations or an unavailable key service can prevent this; a guest may fall back to cached keys."

func newCommandWhoami(app *App) *cli.Command {
	def := *userCommands.findCommand("get")
	def.Name = "whoami"
	return buildCommand(app, def)
}

func newCommandAPIKeys(app *App) *cli.Command {
	cmd := buildCommand(app, *userCommands.findCommand("api-keys"))
	cmd.Aliases = []string{"api-key"}
	cmd.Usage = "Manage API credentials; use ssh-keys for instance access."
	return cmd
}

func newCommandSSHKeys(app *App) *cli.Command {
	cmd := buildCommand(app, *userCommands.findCommand("ssh-keys"))
	cmd.Aliases = []string{"ssh-key"}
	cmd.Usage = "Manage account SSH keys for new and running managed instances."
	cmd.Description = sshKeyPropagation + "\nAdding a key requires an API token with personal owner permission."
	for i, child := range cmd.Commands {
		if child.Name == "add" {
			cmd.Commands[i] = &cli.Command{
				Name: "add", Usage: "Register a public key once; optionally check the target team and instance.",
				ArgsUsage: "[PUBLIC_KEY_FILE]", OnUsageError: usageError,
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "file", Aliases: []string{"key-file"}, Usage: "SSH public key file (.pub)"},
					&cli.StringFlag{Name: "key", Usage: "SSH public key in authorized_keys format"},
					&cli.BoolFlag{Name: "stdin", Usage: "Read the public key from stdin"},
					&cli.StringFlag{Name: "team", Usage: "Check this team's SSH permissions (does not restrict the account key to this team)"},
					&cli.StringFlag{Name: "vm", Usage: "Check access to this existing VM and return SSH details"},
					&cli.StringFlag{Name: "server", Usage: "Check access to this existing bare metal server and return SSH details"},
				},
				Action: app.addSSHKey,
			}
		}
	}
	return cmd
}

func publicKeyInput(ctx context.Context, cmd *cli.Command) (string, error) {
	file := cmd.String("file")
	key := cmd.String("key")
	inputs := 0
	for _, set := range []bool{file != "", key != "", cmd.Bool("stdin"), cmd.Args().Present()} {
		if set {
			inputs++
		}
	}
	if inputs != 1 || cmd.NArg() > 1 {
		return "", invalid("provide exactly one public key file, --file, --key, or --stdin")
	}
	if cmd.Args().Present() {
		file = cmd.Args().First()
	}
	if file != "" {
		return readPublicKey(file)
	}
	if cmd.Bool("stdin") {
		data, err := readAllWithContext(ctx, cmd.Root().Reader, 65537)
		if err != nil {
			return "", err
		}
		if len(data) > 65536 {
			return "", invalid("public key input exceeds 64 KiB")
		}
		key = string(data)
	}
	return validatePublicKey(key)
}

func findSSHKey(keys []api.SSHKey, authorizedKey string) *api.SSHKey {
	parts := strings.Fields(authorizedKey)
	for i, key := range keys {
		stored := strings.Fields(key.PublicKey)
		if (key.Type == parts[0] && len(stored) == 1 && stored[0] == parts[1]) ||
			(len(stored) >= 2 && stored[0] == parts[0] && stored[1] == parts[1]) {
			return &keys[i]
		}
	}
	return nil
}

func ensureSSHKey(ctx context.Context, session *hotaisle.Session, key string) (*api.SSHKey, bool, error) {
	keys, err := session.ListSSHKeys(ctx)
	if err != nil {
		return nil, false, err
	}
	unwrapped, err := unwrapSSHKeys(keys)
	if err != nil {
		return nil, false, err
	}
	return registerSSHKey(ctx, session, key, unwrapped)
}

func registerSSHKey(ctx context.Context, session *hotaisle.Session, key string, keys []api.SSHKey) (*api.SSHKey, bool, error) {
	if existing := findSSHKey(keys, key); existing != nil {
		return existing, true, nil
	}
	added, err := session.AddSSHKey(ctx, key)
	if hotaisle.IsStatus(err, http.StatusConflict) {
		// A concurrent registration is successful only if this account can read
		// the same key. A key belonging to a different account remains a conflict.
		if current, readErr := session.ListSSHKeys(ctx); readErr == nil {
			if unwrapped, unwrapErr := unwrapSSHKeys(current); unwrapErr == nil {
				if existing := findSSHKey(unwrapped, key); existing != nil {
					return existing, true, nil
				}
			}
		}
	}
	if err != nil {
		if hotaisle.IsStatus(err, http.StatusForbidden) {
			return nil, false, problem("authentication", "Use an API token with personal owner permission to register SSH keys.", err)
		}
		return nil, false, err
	}
	if err := validateSSHKey(added.SSHKey); err != nil {
		return nil, false, err
	}
	return &added.SSHKey, false, nil
}

type sshKeyTarget struct {
	Team       string         `json:"team"`
	Kind       string         `json:"kind"`
	Name       string         `json:"name"`
	Connection *sshConnection `json:"connection"`
}

func (app *App) addSSHKey(ctx context.Context, cmd *cli.Command) error {
	if cmd.String("vm") != "" && cmd.String("server") != "" {
		return invalid("choose either --vm or --server")
	}
	key, err := publicKeyInput(ctx, cmd)
	if err != nil {
		return err
	}
	var target *sshKeyTarget
	team := strings.TrimSpace(cmd.String("team"))
	if cmd.String("vm") != "" || cmd.String("server") != "" {
		team, err = app.resourceTeam(cmd)
		if err != nil {
			return err
		}
		target = &sshKeyTarget{Team: team, Kind: "vm", Name: cmd.String("vm")}
		if cmd.String("server") != "" {
			target.Kind, target.Name = "bm", cmd.String("server")
		}
	}
	session, err := app.authenticate(ctx)
	if err != nil {
		return err
	}
	if team != "" {
		user, userTeams, err := session.GetUser(ctx)
		if err != nil {
			return err
		}
		userResp, err := buildGetUserResponse(user, userTeams)
		if err != nil {
			return err
		}
		if err := validateTeam(userResp.Teams, team); err != nil {
			return err
		}
		for _, membership := range userResp.Teams {
			if membership.Handle == team && !membership.Invitation && !canUseSSH(membership) {
				return problem("authentication", "Ask a team owner for the user role; registering a key does not grant team permissions.", fmt.Errorf("account lacks SSH access to team %q", team))
			}
		}
	}
	if target != nil {
		// Validate the named instance before mutating the account. SSH metadata
		// may legitimately be absent until the account has a registered key.
		if _, err := sshAccess(ctx, session, team, target.Name, target.Kind == "bm"); err != nil {
			return err
		}
	}
	registered, existing, err := ensureSSHKey(ctx, session, key)
	if err != nil {
		return err
	}
	if target != nil {
		access, err := sshAccess(ctx, session, team, target.Name, target.Kind == "bm")
		if err != nil {
			return fmt.Errorf("key registered, but could not refresh instance SSH details; run hotaisle ssh again: %w", err)
		}
		if access != nil {
			target.Connection, err = connectionFor(access, "hotaisle")
			if err != nil {
				return fmt.Errorf("key registered, but instance SSH details are invalid: %w", err)
			}
		}
	}
	return app.printResult(struct {
		Key                *api.SSHKey   `json:"key"`
		AlreadyRegistered  bool          `json:"already_registered"`
		Scope              string        `json:"scope"`
		Propagation        string        `json:"propagation"`
		Target             *sshKeyTarget `json:"target,omitzero"`
		GuestLoginVerified bool          `json:"guest_login_verified"`
	}{registered, existing, "account", sshKeyPropagation, target, false})
}

func canUseSSH(team api.UserTeam) bool {
	if len(team.EffectiveRoles) > 0 {
		return slices.Contains(team.EffectiveRoles, api.RoleUser)
	}
	return slices.ContainsFunc(team.Roles, func(role string) bool {
		return role == api.RoleUser || role == api.RoleOperator || role == api.RoleOwner
	})
}
