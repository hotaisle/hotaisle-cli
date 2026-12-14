package cli

import (
	"context"
	"fmt"
	"strconv"

	"github.com/hotaisle/hotaisle-go/api"

	"github.com/urfave/cli/v3"
)

var bareMetalCommands = commandDef{
	Name:  "bm",
	Usage: "Manage bare metal servers.",
	Commands: []commandDef{
		{
			Name:  "list",
			Usage: "List all bare metal servers for a team.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				servers, err := session.ListBareMetalServers(ctx, cmd.String("team"))
				if err != nil {
					return err
				}
				unwrapped, err := unwrapBMDetails(servers)
				if err != nil {
					return err
				}
				return app.printList(unwrapped, fmt.Sprintf("No bare metal servers were found for team %q.", cmd.String("team")), cmd.String("team"))
			},
		},
		{
			Name:  "get",
			Usage: "Get detailed information about a specific bare metal server.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
				{Name: "server", Usage: "Server name", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				server, err := session.GetBareMetalServer(ctx, cmd.String("team"), cmd.String("server"))
				if err != nil {
					return err
				}
				if err := validateBMDetails(server.BareMetalServerDetails); err != nil {
					return err
				}
				return app.printResult(server.BareMetalServerDetails)
			},
		},
		{
			Name:  "reserve",
			Usage: "Reserve a bare metal server.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
				{Name: "description", Usage: "Server description"},
				{Name: "cpu-cores", Usage: "Required CPU cores", Required: true},
				{Name: "ram-gb", Usage: "Required RAM in GB", Required: true},
				{Name: "disk-gb", Usage: "Required Disk in GB", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				cpuCores, err := strconv.ParseUint(cmd.String("cpu-cores"), 10, 64)
				if err != nil {
					return fmt.Errorf("invalid cpu-cores: %w", err)
				}
				ramGB, err := strconv.ParseUint(cmd.String("ram-gb"), 10, 64)
				if err != nil {
					return fmt.Errorf("invalid ram-gb: %w", err)
				}
				diskGB, err := strconv.ParseUint(cmd.String("disk-gb"), 10, 64)
				if err != nil {
					return fmt.Errorf("invalid disk-gb: %w", err)
				}

				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				resp, err := session.ReserveBareMetalServer(ctx, cmd.String("team"), api.BareMetalServerReservation{
					Description: cmd.String("description"),
					Specs: api.BareMetalServerSpecs{
						CPUCores:     cpuCores,
						RAMCapacity:  ramGB,
						DiskCapacity: diskGB,
					},
				}, false)
				if err != nil {
					return err
				}
				if err := validateBMDetails(resp.BareMetalServerDetails); err != nil {
					return err
				}
				return app.printResult(resp.BareMetalServerDetails)
			},
		},
		{
			Name:  "update",
			Usage: "Update a bare metal server's description.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
				{Name: "server", Usage: "Server name", Required: true},
				{Name: "description", Usage: "New description", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				if err := session.BareMetalServerSetDescription(ctx, cmd.String("team"), cmd.String("server"), cmd.String("description")); err != nil {
					return err
				}
				return app.success("Server updated successfully")
			},
		},
		{
			Name:  "delete",
			Usage: "Release a bare metal server back to the pool.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
				{Name: "server", Usage: "Server name", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				if err := session.ReleaseBareMetalServer(ctx, cmd.String("team"), cmd.String("server"), false); err != nil {
					return err
				}
				return app.success("Server deleted successfully")
			},
		},
		{
			Name:  "available",
			Usage: "List available bare metal server types.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				available, err := session.ListAvailableBareMetalServers(ctx, cmd.String("team"))
				if err != nil {
					return err
				}
				unwrapped, err := unwrapAvailableBMs(available)
				if err != nil {
					return err
				}
				if len(unwrapped) == 0 {
					return app.emptyAvailability("bare metal servers", cmd.String("team"))
				}
				return app.printResult(unwrapped)
			},
		},
		{
			Name:  "power",
			Usage: "Manage server power state.",
			Commands: []commandDef{
				{
					Name:  "status",
					Usage: "Get current power state.",
					Flags: []flagDef{
						{Name: "team", Usage: "Team handle", Required: true},
						{Name: "server", Usage: "Server name", Required: true},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						state, err := session.GetBareMetalServerPowerState(ctx, cmd.String("team"), cmd.String("server"))
						if err != nil {
							return err
						}
						return app.printResult(api.BareMetalServerPowerState{State: state})
					},
				},
				{
					Name:  "on",
					Usage: "Power on the server.",
					Flags: []flagDef{
						{Name: "team", Usage: "Team handle", Required: true},
						{Name: "server", Usage: "Server name", Required: true},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						if err := session.BareMetalServerPowerOn(ctx, cmd.String("team"), cmd.String("server")); err != nil {
							return err
						}
						return app.success("Power on command sent")
					},
				},
				{
					Name:  "shutdown",
					Usage: "Gracefully shutdown the server.",
					Flags: []flagDef{
						{Name: "team", Usage: "Team handle", Required: true},
						{Name: "server", Usage: "Server name", Required: true},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						if err := session.BareMetalServerGracefulShutdown(ctx, cmd.String("team"), cmd.String("server")); err != nil {
							return err
						}
						return app.success("Graceful shutdown command sent")
					},
				},
				{
					Name:  "force-shutdown",
					Usage: "Immediately power off the server.",
					Flags: []flagDef{
						{Name: "team", Usage: "Team handle", Required: true},
						{Name: "server", Usage: "Server name", Required: true},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						if err := session.BareMetalServerForceShutdown(ctx, cmd.String("team"), cmd.String("server")); err != nil {
							return err
						}
						return app.success("Force shutdown command sent")
					},
				},
				{
					Name:  "reboot",
					Usage: "Warm reboot the server.",
					Flags: []flagDef{
						{Name: "team", Usage: "Team handle", Required: true},
						{Name: "server", Usage: "Server name", Required: true},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						if err := session.BareMetalServerWarmReboot(ctx, cmd.String("team"), cmd.String("server")); err != nil {
							return err
						}
						return app.success("Warm reboot command sent")
					},
				},
				{
					Name:  "cold-reboot",
					Usage: "Cold reboot the server.",
					Flags: []flagDef{
						{Name: "team", Usage: "Team handle", Required: true},
						{Name: "server", Usage: "Server name", Required: true},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						if err := session.BareMetalServerColdReboot(ctx, cmd.String("team"), cmd.String("server")); err != nil {
							return err
						}
						return app.success("Cold reboot command sent")
					},
				},
				{
					Name:  "ac-reset",
					Usage: "Perform a complete AC reset.",
					Flags: []flagDef{
						{Name: "team", Usage: "Team handle", Required: true},
						{Name: "server", Usage: "Server name", Required: true},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						if err := session.BareMetalServerACReset(ctx, cmd.String("team"), cmd.String("server")); err != nil {
							return err
						}
						return app.success("AC reset command sent")
					},
				},
			},
		},
		{
			Name:  "reinstall",
			Usage: "Wipe all disks and reinstall the OS.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
				{Name: "server", Usage: "Server name", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				server, err := session.BareMetalServerReinstall(ctx, cmd.String("team"), cmd.String("server"))
				if err != nil {
					return err
				}
				if err := validateBMDetails(server.BareMetalServerDetails); err != nil {
					return err
				}
				return app.printResult(server.BareMetalServerDetails)
			},
		},
		{
			Name:  "console",
			Usage: "Get a temporary console URL.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
				{Name: "server", Usage: "Server name", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				consoleURL, err := session.GetBareMetalServerConsoleURL(ctx, cmd.String("team"), cmd.String("server"))
				if err != nil {
					return err
				}
				return app.printResult(api.BareMetalServerConsoleURL{URL: consoleURL})
			},
		},
		{
			Name:  "support-access",
			Usage: "Manage support access.",
			Commands: []commandDef{
				{
					Name:  "enable",
					Usage: "Enable Hot Aisle support access.",
					Flags: []flagDef{
						{Name: "team", Usage: "Team handle", Required: true},
						{Name: "server", Usage: "Server name", Required: true},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						if err := session.BareMetalServerSetSupportAccess(ctx, cmd.String("team"), cmd.String("server"), true); err != nil {
							return err
						}
						return app.success("Support access enabled")
					},
				},
				{
					Name:  "disable",
					Usage: "Disable Hot Aisle support access.",
					Flags: []flagDef{
						{Name: "team", Usage: "Team handle", Required: true},
						{Name: "server", Usage: "Server name", Required: true},
					},
					Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
						session, err := app.authenticate(ctx)
						if err != nil {
							return err
						}
						if err := session.BareMetalServerSetSupportAccess(ctx, cmd.String("team"), cmd.String("server"), false); err != nil {
							return err
						}
						return app.success("Support access disabled")
					},
				},
			},
		},
	},
}

func newCommandBareMetal(app *App) *cli.Command {
	cmd := buildCommand(app, bareMetalCommands)
	cmd.Commands = append(cmd.Commands, newCommandSSH(app, true))
	return cmd
}
