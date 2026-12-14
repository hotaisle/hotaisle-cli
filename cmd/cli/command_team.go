package cli

import (
	"context"
	"fmt"
	"strconv"

	"github.com/hotaisle/hotaisle-go/api"

	"github.com/urfave/cli/v3"
)

var teamCommands = commandDef{
	Name:  "team",
	Usage: "Manage teams.",
	Commands: []commandDef{
		{
			Name:  "list",
			Usage: "List all teams you belong to.",
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				teams, err := session.ListTeams(ctx)
				if err != nil {
					return err
				}
				unwrapped, err := unwrapTeams(teams)
				if err != nil {
					return err
				}
				return app.printList(unwrapped, "You do not belong to any teams.", "")
			},
		},
		{
			Name:  "create",
			Usage: "Create a new team.",
			Flags: []flagDef{
				{Name: "handle", Usage: "Team handle (slug)", Required: true},
				{Name: "name", Usage: "Team name", Required: true},
				{Name: "description", Usage: "Team description"},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				team, err := session.CreateTeam(ctx, cmd.String("name"), cmd.String("handle"), cmd.String("description"))
				if err != nil {
					return err
				}
				unwrapped, err := unwrapTeamWithMembers(team)
				if err != nil {
					return err
				}
				return app.printResult(unwrapped)
			},
		},
		{
			Name:  "get",
			Usage: "Get detailed information about a team.",
			Flags: []flagDef{
				{Name: "handle", Usage: "Team handle", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				team, err := session.GetTeamDetails(ctx, cmd.String("handle"))
				if err != nil {
					return err
				}
				unwrapped, err := unwrapTeamDetails(team)
				if err != nil {
					return err
				}
				return app.printResult(unwrapped)
			},
		},
		{
			Name:  "update",
			Usage: "Update team information.",
			Flags: []flagDef{
				{Name: "handle", Usage: "Team handle", Required: true},
				{Name: "name", Usage: "Team name"},
				{Name: "description", Usage: "Team description"},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				var req api.TeamUpdate
				if cmd.IsSet("name") {
					req.Name = new(cmd.String("name"))
				}
				if cmd.IsSet("description") {
					req.Description = new(cmd.String("description"))
				}
				team, err := session.UpdateTeam(ctx, cmd.String("handle"), req)
				if err != nil {
					return err
				}
				unwrapped, err := unwrapTeamWithMembers(team)
				if err != nil {
					return err
				}
				return app.printResult(unwrapped)
			},
		},
		{
			Name:  "invitations",
			Usage: "List your pending team invitations.",
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				invitations, err := session.ListPendingInvitations(ctx)
				if err != nil {
					return err
				}
				unwrapped, err := unwrapTeams(invitations)
				if err != nil {
					return err
				}
				return app.printList(unwrapped, "You have no pending team invitations.", "")
			},
		},
		{
			Name:  "accept",
			Usage: "Accept a team invitation.",
			Flags: []flagDef{
				{Name: "handle", Usage: "Team handle", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				team, members, err := session.AcceptTeamInvitation(ctx, cmd.String("handle"))
				if err != nil {
					return err
				}
				unwrapped, err := unwrapAcceptedTeam(team, members)
				if err != nil {
					return err
				}
				return app.printResult(unwrapped)
			},
		},
		{
			Name:  "balance",
			Usage: "Get team balance information.",
			Flags: []flagDef{
				{Name: "handle", Usage: "Team handle", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				balance, err := session.GetTeamBalance(ctx, cmd.String("handle"))
				if err != nil {
					return err
				}
				return app.printResult(balance)
			},
		},
		{
			Name:  "purchase-credits",
			Usage: "Create a checkout session to purchase team credits.",
			Flags: []flagDef{
				{Name: "handle", Usage: "Team handle", Required: true},
				{Name: "cents", Usage: "Amount in cents", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				cents, err := strconv.ParseInt(cmd.String("cents"), 10, 64)
				if err != nil || cents <= 0 {
					return invalid("--cents must be a positive whole number of cents")
				}
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				resp, err := session.PurchaseTeamCredits(ctx, cmd.String("handle"), cents)
				if err != nil {
					return err
				}
				return app.printResult(resp)
			},
		},
		{
			Name:  "members",
			Usage: "Manage team members.",
			Commands: []commandDef{
				{
					Name:  "list",
					Usage: "List team members and pending invitations.",
					Flags: []flagDef{
						{Name: "handle", Usage: "Team handle", Required: true},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						team, err := session.GetTeamDetails(ctx, cmd.String("handle"))
						if err != nil {
							return err
						}
						unwrapped, err := unwrapTeamDetails(team)
						if err != nil {
							return err
						}
						return app.printList(unwrapped.Members, fmt.Sprintf("No members were found for team %q.", cmd.String("handle")), cmd.String("handle"))
					},
				},
				{
					Name:  "invitations",
					Usage: "List pending team invitations.",
					Flags: []flagDef{
						{Name: "handle", Usage: "Team handle", Required: true},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						invitations, err := session.ListTeamInvitations(ctx, cmd.String("handle"))
						if err != nil {
							return err
						}
						unwrapped, err := unwrapTeamMembers(invitations)
						if err != nil {
							return err
						}
						return app.printList(unwrapped, fmt.Sprintf("No pending invitations were found for team %q.", cmd.String("handle")), cmd.String("handle"))
					},
				},
				{
					Name:  "invite",
					Usage: "Invite a new member to the team.",
					Flags: []flagDef{
						{Name: "handle", Usage: "Team handle", Required: true},
						{Name: "email", Usage: "User email", Required: true},
						{Name: "name", Usage: "User name", Required: true},
						{Name: "role", Usage: "User role (owner, admin, member, etc.)", Value: "member"},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						if err := session.InviteToTeam(ctx, cmd.String("handle"), cmd.String("name"), cmd.String("email"), []string{cmd.String("role")}); err != nil {
							return err
						}
						return app.success("Invitation sent successfully")
					},
				},
				{
					Name:  "update",
					Usage: "Update team member roles.",
					Flags: []flagDef{
						{Name: "handle", Usage: "Team handle", Required: true},
						{Name: "email", Usage: "User email", Required: true},
						{Name: "role", Usage: "User role", Required: true},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						member, err := session.UpdateTeamMember(ctx, cmd.String("handle"), cmd.String("email"), []string{cmd.String("role")})
						if err != nil {
							return err
						}
						if err := validateTeamMember(member.TeamMember); err != nil {
							return err
						}
						return app.printResult(member.TeamMember)
					},
				},
				{
					Name:  "remove",
					Usage: "Remove a member from the team.",
					Flags: []flagDef{
						{Name: "handle", Usage: "Team handle", Required: true},
						{Name: "email", Usage: "User email", Required: true},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						if err := session.DeleteTeamMember(ctx, cmd.String("handle"), cmd.String("email")); err != nil {
							return err
						}
						return app.success("Member removed successfully")
					},
				},
			},
		},
	},
}

func newCommandTeam(app *App) *cli.Command {
	return buildCommand(app, teamCommands)
}
