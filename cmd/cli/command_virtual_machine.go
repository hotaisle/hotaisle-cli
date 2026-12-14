package cli

import (
	"context"
	"fmt"
	"strconv"

	"github.com/hotaisle/hotaisle-go/api"

	"github.com/urfave/cli/v3"
)

var virtualMachineCommands = commandDef{
	Name:  "vm",
	Usage: "Manage virtual machines.",
	Commands: []commandDef{
		{
			Name:  "list",
			Usage: "List all virtual machines for a team.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				vms, err := session.ListVirtualMachines(ctx, cmd.String("team"))
				if err != nil {
					return err
				}
				unwrapped, err := unwrapVMDetails(vms)
				if err != nil {
					return err
				}
				return app.printList(unwrapped, fmt.Sprintf("No virtual machines were found for team %q.", cmd.String("team")), cmd.String("team"))
			},
		},
		{
			Name:  "get",
			Usage: "Get detailed information about a specific virtual machine.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
				{Name: "vm", Usage: "VM name", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				vm, err := session.GetVirtualMachine(ctx, cmd.String("team"), cmd.String("vm"))
				if err != nil {
					return err
				}
				if err := validateVMDetails(vm.VirtualMachineDetails); err != nil {
					return err
				}
				return app.printResult(vm.VirtualMachineDetails)
			},
		},
		{
			Name:  "provision",
			Usage: "Provision a new virtual machine.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
				{Name: "gpu-count", Usage: "GPU count", Required: true},
				{Name: "cpu-cores", Usage: "CPU cores"},
				{Name: "ram-gb", Usage: "RAM in GB"},
				{Name: "disk-gb", Usage: "Disk in GB"},
				{Name: "gpu-model", Usage: "GPU model"},
				{Name: "user-data-url", Usage: "URL for cloud-init user data"},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				var req api.VMProvisionRequest
				hasSpec := false
				if userDataURL := cmd.String("user-data-url"); userDataURL != "" {
					req.UserDataURL = new(userDataURL)
				}

				if cpuCoresStr := cmd.String("cpu-cores"); cpuCoresStr != "" {
					cpuCores, err := strconv.ParseUint(cpuCoresStr, 10, 64)
					if err != nil {
						return fmt.Errorf("invalid cpu-cores: %w", err)
					}
					req.CPUCores = cpuCores
					hasSpec = true
				}

				if ramGBStr := cmd.String("ram-gb"); ramGBStr != "" {
					ramGB, err := strconv.ParseUint(ramGBStr, 10, 64)
					if err != nil {
						return fmt.Errorf("invalid ram-gb: %w", err)
					}
					req.RAMCapacity = ramGB
					hasSpec = true
				}

				if diskGBStr := cmd.String("disk-gb"); diskGBStr != "" {
					diskGB, err := strconv.ParseUint(diskGBStr, 10, 64)
					if err != nil {
						return fmt.Errorf("invalid disk-gb: %w", err)
					}
					req.DiskCapacity = diskGB
					hasSpec = true
				}

				if gpuModel := cmd.String("gpu-model"); gpuModel != "" {
					gpuCountStr := cmd.String("gpu-count")
					if gpuCountStr == "" {
						return invalid("gpu-count is required when gpu-model is specified")
					}
					gpuCount, err := strconv.ParseUint(gpuCountStr, 10, 64)
					if err != nil {
						return fmt.Errorf("invalid gpu-count: %w", err)
					}
					req.GPUs = []*api.GPUs{{
						Model: gpuModel,
						Count: gpuCount,
					}}
					hasSpec = true
				}

				if !hasSpec {
					return invalid("at least one specification must be provided (cpu-cores, ram-gb, disk-gb, or gpu-model)")
				}

				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				resp, err := session.ProvisionVirtualMachine(ctx, cmd.String("team"), req, false)
				if err != nil {
					return err
				}
				if err := validateVMDetails(resp.VirtualMachineDetails); err != nil {
					return err
				}
				return app.printResult(resp.VirtualMachineDetails)
			},
		},
		{
			Name:  "update",
			Usage: "Update a virtual machine's description.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
				{Name: "vm", Usage: "VM name", Required: true},
				{Name: "description", Usage: "New description", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				if err := session.VirtualMachineSetDescription(ctx, cmd.String("team"), cmd.String("vm"), cmd.String("description")); err != nil {
					return err
				}
				return app.success("VM updated successfully")
			},
		},
		{
			Name:  "delete",
			Usage: "Delete a virtual machine and its resources. Ends billing.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
				{Name: "vm", Usage: "VM name", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				if err := session.DeleteVM(ctx, cmd.String("team"), cmd.String("vm"), false); err != nil {
					return err
				}
				return app.success("VM deleted successfully")
			},
		},
		{
			Name:  "available",
			Usage: "List available virtual machine types.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				available, err := session.ListAvailableVirtualMachines(ctx, cmd.String("team"))
				if err != nil {
					return err
				}
				unwrapped, err := unwrapAvailableVMs(available)
				if err != nil {
					return err
				}
				if len(unwrapped) == 0 {
					return app.emptyAvailability("virtual machines", cmd.String("team"))
				}
				return app.printResult(unwrapped)
			},
		},
		{
			Name:  "state",
			Usage: "Get current state of a virtual machine.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
				{Name: "vm", Usage: "VM name", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				state, err := session.GetVirtualMachineState(ctx, cmd.String("team"), cmd.String("vm"))
				if err != nil {
					return err
				}
				if err := validateVMState(state.VirtualMachineState); err != nil {
					return err
				}
				return app.printResult(state.VirtualMachineState)
			},
		},
		{
			Name:  "start",
			Usage: "Start a stopped virtual machine.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
				{Name: "vm", Usage: "VM name", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				if err := session.StartVM(ctx, cmd.String("team"), cmd.String("vm")); err != nil {
					return err
				}
				return app.success("VM start command sent")
			},
		},
		{
			Name:  "stop",
			Usage: "Forcefully stop a running virtual machine. Continues billing.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
				{Name: "vm", Usage: "VM name", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				if err := session.StopVM(ctx, cmd.String("team"), cmd.String("vm")); err != nil {
					return err
				}
				return app.success("VM stop command sent")
			},
		},
		{
			Name:  "shutdown",
			Usage: "Gracefully shutdown a virtual machine.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
				{Name: "vm", Usage: "VM name", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				if err := session.ShutdownVM(ctx, cmd.String("team"), cmd.String("vm")); err != nil {
					return err
				}
				return app.success("VM shutdown command sent")
			},
		},
		{
			Name:  "reboot",
			Usage: "Gracefully reboot a virtual machine.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
				{Name: "vm", Usage: "VM name", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				if err := session.RebootVM(ctx, cmd.String("team"), cmd.String("vm")); err != nil {
					return err
				}
				return app.success("VM reboot command sent")
			},
		},
		{
			Name:  "hard-reset",
			Usage: "Forcefully reset a virtual machine.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
				{Name: "vm", Usage: "VM name", Required: true},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				if err := session.HardResetVM(ctx, cmd.String("team"), cmd.String("vm")); err != nil {
					return err
				}
				return app.success("VM hard-reset command sent")
			},
		},
		{
			Name:  "rebuild",
			Usage: "Rebuild the virtual machine to its initial state.",
			Flags: []flagDef{
				{Name: "team", Usage: "Team handle", Required: true},
				{Name: "vm", Usage: "VM name", Required: true},
				{Name: "user-data-url", Usage: "New URL for cloud-init user data"},
			},
			Action: func(app *App, ctx context.Context, cmd *cli.Command) error {
				session, err := app.authenticate(ctx)
				if err != nil {
					return err
				}
				var req *api.VMResetRequest
				if userDataURL := cmd.String("user-data-url"); userDataURL != "" {
					req = &api.VMResetRequest{UserDataURL: new(userDataURL)}
				}
				if err := session.RebuildVM(ctx, cmd.String("team"), cmd.String("vm"), req); err != nil {
					return err
				}
				return app.success("VM rebuild command sent")
			},
		},
	},
}

func newCommandVirtualMachine(app *App) *cli.Command {
	cmd := buildCommand(app, virtualMachineCommands)
	cmd.Commands = append(cmd.Commands, newCommandVMWait(app), newCommandSSH(app, false))
	return cmd
}
