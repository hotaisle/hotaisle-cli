package cli

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/hotaisle/hotaisle-go"
	"github.com/hotaisle/hotaisle-go/api"
)

const defaultHTTPTimeout = 30 * time.Second

type userAgentTransport struct {
	base      http.RoundTripper
	userAgent string
}

func (t userAgentTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.userAgent != "" && req.Header.Get("User-Agent") == "" {
		req = req.Clone(req.Context())
		req.Header.Set("User-Agent", t.userAgent)
	}
	return t.base.RoundTrip(req)
}

func newSDKClient(version string, opts ...hotaisle.Option) (*hotaisle.Client, error) {
	defaultHTTP := &http.Client{
		Timeout: defaultHTTPTimeout,
		Transport: userAgentTransport{
			base:      http.DefaultTransport,
			userAgent: "hotaisle/" + version,
		},
	}
	allOpts := make([]hotaisle.Option, 0, len(opts)+1)
	allOpts = append(allOpts, hotaisle.WithHTTPClient(defaultHTTP))
	allOpts = append(allOpts, opts...)
	return hotaisle.NewClient(allOpts...)
}

// normalizeAPIToken accepts raw keys, typed ha_ak_ keys, and optional Bearer or
// legacy Token scheme prefixes without rewriting saved configuration.
func normalizeAPIToken(raw string) api.APIToken {
	token := strings.TrimSpace(raw)
	if sep := strings.IndexAny(token, " \t"); sep >= 0 {
		scheme := token[:sep]
		if strings.EqualFold(scheme, "Bearer") || strings.EqualFold(scheme, "Token") {
			token = strings.TrimSpace(token[sep+1:])
		}
	}
	return api.APIToken(token)
}

func invalidResponseError(message string) error {
	return problem(
		"invalid_response",
		"The API returned unusable data. Check resource state before retrying a mutation; report persistent failures.",
		fmt.Errorf("invalid API response: %s", message),
	)
}

func validateUser(user api.User) error {
	if user.Name == "" && user.Email == "" && user.Created.IsZero() {
		return invalidResponseError("user object is missing expected fields")
	}
	return nil
}

func buildGetUserResponse(user *hotaisle.User, teams []*hotaisle.Team) (api.GetUserResponse, error) {
	if user == nil {
		return api.GetUserResponse{}, invalidResponseError("expected a user object")
	}
	unwrappedTeams, err := unwrapTeams(teams)
	if err != nil {
		return api.GetUserResponse{}, err
	}
	if user.Name == "" && user.Email == "" && user.Created.IsZero() && len(unwrappedTeams) == 0 {
		return api.GetUserResponse{}, invalidResponseError("user response is missing expected fields")
	}
	return api.GetUserResponse{
		User:  user.User,
		Teams: unwrappedTeams,
	}, nil
}

func validateTeamRecord(team api.UserTeam) error {
	if team.Handle == "" && team.Name == "" {
		return invalidResponseError("team object is missing expected fields")
	}
	return nil
}

func unwrapTeams(teams []*hotaisle.Team) ([]api.UserTeam, error) {
	result := make([]api.UserTeam, 0, len(teams))
	for _, team := range teams {
		if team == nil {
			return nil, invalidResponseError("received an empty team object")
		}
		if err := validateTeamRecord(team.UserTeam); err != nil {
			return nil, err
		}
		result = append(result, team.UserTeam)
	}
	return result, nil
}

func validateTeamMember(member api.TeamMember) error {
	if member.Email == "" && member.Name == "" {
		return invalidResponseError("team member object is missing expected fields")
	}
	return nil
}

func unwrapTeamMembers(members []*hotaisle.TeamMember) ([]api.TeamMember, error) {
	result := make([]api.TeamMember, 0, len(members))
	for _, member := range members {
		if member == nil {
			return nil, invalidResponseError("received an empty team member object")
		}
		if err := validateTeamMember(member.TeamMember); err != nil {
			return nil, err
		}
		result = append(result, member.TeamMember)
	}
	return result, nil
}

func unwrapTeamWithMembers(team *hotaisle.TeamWithMembers) (api.UserTeamWithMembers, error) {
	if team == nil || team.Team == nil {
		return api.UserTeamWithMembers{}, invalidResponseError("expected a team object")
	}
	if err := validateTeamRecord(team.UserTeam); err != nil {
		return api.UserTeamWithMembers{}, err
	}
	members, err := unwrapTeamMembers(team.Members)
	if err != nil {
		return api.UserTeamWithMembers{}, err
	}
	return api.UserTeamWithMembers{
		UserTeam: team.UserTeam,
		Members:  members,
	}, nil
}

func unwrapAcceptedTeam(team *hotaisle.Team, members []*hotaisle.TeamMember) (api.UserTeamWithMembers, error) {
	if team == nil {
		return api.UserTeamWithMembers{}, invalidResponseError("expected a team object")
	}
	if err := validateTeamRecord(team.UserTeam); err != nil {
		return api.UserTeamWithMembers{}, err
	}
	unwrappedMembers, err := unwrapTeamMembers(members)
	if err != nil {
		return api.UserTeamWithMembers{}, err
	}
	return api.UserTeamWithMembers{
		UserTeam: team.UserTeam,
		Members:  unwrappedMembers,
	}, nil
}

func unwrapTeamDetails(team *hotaisle.TeamDetails) (api.UserTeamDetails, error) {
	if team == nil {
		return api.UserTeamDetails{}, invalidResponseError("expected a team details object")
	}
	base, err := unwrapTeamWithMembers(team.TeamWithMembers)
	if err != nil {
		return api.UserTeamDetails{}, err
	}
	servers := make([]api.BareMetalServer, 0, len(team.BareMetalServers))
	for _, server := range team.BareMetalServers {
		if server != nil {
			servers = append(servers, server.BareMetalServer)
		}
	}
	vms := make([]api.VirtualMachine, 0, len(team.VirtualMachines))
	for _, vm := range team.VirtualMachines {
		if vm != nil {
			vms = append(vms, vm.VirtualMachine)
		}
	}
	return api.UserTeamDetails{
		UserTeamWithMembers: base,
		BareMetalServers:    servers,
		VirtualMachines:     vms,
	}, nil
}

func validateSSHKey(key api.SSHKey) error {
	if key.Fingerprint == "" && key.PublicKey == "" && key.Type == "" {
		return invalidResponseError("SSH key object is missing expected fields")
	}
	return nil
}

func unwrapSSHKeys(keys []*hotaisle.SSHKey) ([]api.SSHKey, error) {
	result := make([]api.SSHKey, 0, len(keys))
	for _, key := range keys {
		if key == nil {
			return nil, invalidResponseError("received an empty SSH key object")
		}
		if err := validateSSHKey(key.SSHKey); err != nil {
			return nil, err
		}
		result = append(result, key.SSHKey)
	}
	return result, nil
}

func validateAPIKey(key api.UserAPIKey) error {
	if key.Prefix == "" && key.UserRole == "" && key.Label == "" {
		return invalidResponseError("API key object is missing expected fields")
	}
	return nil
}

func unwrapAPIKeys(keys []*hotaisle.APIKey) ([]api.UserAPIKey, error) {
	result := make([]api.UserAPIKey, 0, len(keys))
	for _, key := range keys {
		if key == nil {
			return nil, invalidResponseError("received an empty API key object")
		}
		if err := validateAPIKey(key.UserAPIKey); err != nil {
			return nil, err
		}
		result = append(result, key.UserAPIKey)
	}
	return result, nil
}

func validateVMDetails(vm api.VirtualMachineDetails) error {
	if vm.Name == "" && vm.SSHAccess == nil && vm.CPUCores == 0 && vm.RAMCapacity == 0 && vm.DiskCapacity == 0 && len(vm.GPUs) == 0 {
		return invalidResponseError("virtual machine object is missing expected fields")
	}
	return nil
}

func unwrapVMDetails(vms []*hotaisle.VirtualMachineDetails) ([]api.VirtualMachineDetails, error) {
	result := make([]api.VirtualMachineDetails, 0, len(vms))
	for _, vm := range vms {
		if vm == nil {
			return nil, invalidResponseError("received an empty virtual machine object")
		}
		if err := validateVMDetails(vm.VirtualMachineDetails); err != nil {
			return nil, err
		}
		result = append(result, vm.VirtualMachineDetails)
	}
	return result, nil
}

func validateVMState(state api.VirtualMachineState) error {
	if state.State == "" {
		return invalidResponseError("virtual machine state object is missing expected fields")
	}
	return nil
}

func validateBMDetails(server api.BareMetalServerDetails) error {
	if server.Name == "" && server.SSHAccess == nil && server.CPUCores == 0 && server.RAMCapacity == 0 && server.DiskCapacity == 0 && len(server.GPUs) == 0 {
		return invalidResponseError("bare metal server object is missing expected fields")
	}
	return nil
}

func unwrapBMDetails(servers []*hotaisle.BareMetalServerDetails) ([]api.BareMetalServerDetails, error) {
	result := make([]api.BareMetalServerDetails, 0, len(servers))
	for _, server := range servers {
		if server == nil {
			return nil, invalidResponseError("received an empty bare metal server object")
		}
		if err := validateBMDetails(server.BareMetalServerDetails); err != nil {
			return nil, err
		}
		result = append(result, server.BareMetalServerDetails)
	}
	return result, nil
}

func unwrapAvailableVMs(items []*api.AvailableVirtualMachineTypes) ([]api.AvailableVirtualMachineTypes, error) {
	result := make([]api.AvailableVirtualMachineTypes, 0, len(items))
	for _, item := range items {
		if item == nil {
			return nil, invalidResponseError("received an empty virtual machine availability object")
		}
		if item.Quantity == 0 && item.MinimumReservationMinutes == 0 && item.OnDemandPrice == 0 &&
			item.Specs.CPUCores == 0 && item.Specs.RAMCapacity == 0 && item.Specs.DiskCapacity == 0 && len(item.Specs.GPUs) == 0 {
			return nil, invalidResponseError("virtual machine availability object is missing expected fields")
		}
		result = append(result, *item)
	}
	return result, nil
}

func unwrapAvailableBMs(items []*api.AvailableBareMetalTypes) ([]api.AvailableBareMetalTypes, error) {
	result := make([]api.AvailableBareMetalTypes, 0, len(items))
	for _, item := range items {
		if item == nil {
			return nil, invalidResponseError("received an empty bare metal availability object")
		}
		if item.Quantity == 0 && item.MinimumReservationMinutes == 0 && item.OnDemandPrice == 0 &&
			item.Specs.CPUCores == 0 && item.Specs.RAMCapacity == 0 && item.Specs.DiskCapacity == 0 && len(item.Specs.GPUs) == 0 {
			return nil, invalidResponseError("bare metal availability object is missing expected fields")
		}
		result = append(result, *item)
	}
	return result, nil
}
