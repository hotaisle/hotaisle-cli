package cli

import (
	"context"

	"github.com/hotaisle/hotaisle-go/api"

	"github.com/urfave/cli/v3"
)

var userCommands = commandDef{
	Name:  "user",
	Usage: "Manage user account.",
	Commands: []commandDef{
		{
			Name:  "get",
			Usage: "Get information about the currently authenticated user.",
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				user, teams, err := session.GetUser(ctx)
				if err != nil {
					return err
				}
				resp, err := buildGetUserResponse(user, teams)
				if err != nil {
					return err
				}
				return app.printResult(resp)
			},
		},
		{
			Name:  "update",
			Usage: "Update user profile information.",
			Flags: []flagDef{
				{Name: "name", Usage: "User's full name", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				user, err := session.UpdateUser(ctx, cmd.String("name"))
				if err != nil {
					return err
				}
				if err := validateUser(user.User); err != nil {
					return err
				}
				return app.printResult(user.User)
			},
		},
		{
			Name:  "ssh-keys",
			Usage: "Manage SSH keys.",
			Commands: []commandDef{
				{
					Name:  "list",
					Usage: "List all SSH keys.",
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						keys, err := session.ListSSHKeys(ctx)
						if err != nil {
							return err
						}
						unwrapped, err := unwrapSSHKeys(keys)
						if err != nil {
							return err
						}
						return app.printList(unwrapped, "No SSH keys are registered. Add one with hotaisle ssh-keys add KEY.pub.", "")
					},
				},
				{
					Name:  "add",
					Usage: "Add a new SSH key.",
					Flags: []flagDef{
						{Name: "key", Usage: "SSH public key in authorized_keys format", Required: true},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						result, err := session.AddSSHKey(ctx, cmd.String("key"))
						if err != nil {
							return err
						}
						if err := validateSSHKey(result.SSHKey); err != nil {
							return err
						}
						return app.printResult(result.SSHKey)
					},
				},
				{
					Name:  "delete",
					Usage: "Delete an SSH key by fingerprint.",
					Flags: []flagDef{
						{Name: "fingerprint", Usage: "SSH key fingerprint", Required: true},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						if err := session.DeleteSSHKey(ctx, cmd.String("fingerprint")); err != nil {
							return err
						}
						return app.success("SSH key deleted successfully")
					},
				},
			},
		},
		{
			Name:  "api-keys",
			Usage: "Manage API keys.",
			Commands: []commandDef{
				{
					Name:  "list",
					Usage: "List all API keys.",
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						keys, err := session.ListAPIKeys(ctx)
						if err != nil {
							return err
						}
						unwrapped, err := unwrapAPIKeys(keys)
						if err != nil {
							return err
						}
						return app.printList(unwrapped, "No API keys were found.", "")
					},
				},
				{
					Name:  "get",
					Usage: "Get detailed information about a specific API key.",
					Flags: []flagDef{
						{Name: "prefix", Usage: "API key prefix identifier", Required: true},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						key, err := session.GetAPIKey(ctx, cmd.String("prefix"))
						if err != nil {
							return err
						}
						if err := validateAPIKey(key.UserAPIKey); err != nil {
							return err
						}
						return app.printResult(key.UserAPIKey)
					},
				},
				{
					Name:  "create",
					Usage: "Create a new API key.",
					Flags: []flagDef{
						{Name: "label", Usage: "Descriptive label for the API key"},
						{Name: "user-role", Usage: "User role (owner or user)", Value: "user"},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						key, token, err := session.CreateAPIKey(ctx, cmd.String("label"), cmd.String("user-role"))
						if err != nil {
							return err
						}
						return app.printResult(api.UserAPIKeyWithToken{
							UserAPIKey: key.UserAPIKey,
							Token:      token.Token(),
						})
					},
				},
				{
					Name:  "update",
					Usage: "Update an existing API key.",
					Flags: []flagDef{
						{Name: "prefix", Usage: "API key prefix identifier", Required: true},
						{Name: "label", Usage: "Descriptive label for the API key"},
						{Name: "user-role", Usage: "User role (owner or user)"},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						var req api.UserAPIKeyRequest
						if cmd.IsSet("label") {
							req.Label = new(cmd.String("label"))
						}
						if cmd.IsSet("user-role") {
							req.UserRole = new(cmd.String("user-role"))
						}
						key, err := session.UpdateAPIKey(ctx, cmd.String("prefix"), req)
						if err != nil {
							return err
						}
						if err := validateAPIKey(key.UserAPIKey); err != nil {
							return err
						}
						return app.printResult(key.UserAPIKey)
					},
				},
				{
					Name:  "delete",
					Usage: "Delete an API key.",
					Flags: []flagDef{
						{Name: "prefix", Usage: "API key prefix identifier", Required: true},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						if err := session.DeleteAPIKey(ctx, cmd.String("prefix")); err != nil {
							return err
						}
						return app.success("API key deleted successfully")
					},
				},
			},
		},
	},
}

func newCommandUser(app *App) *cli.Command {
	return buildCommand(app, userCommands)
}
