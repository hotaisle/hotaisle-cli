package cli

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/hotaisle/hotaisle-cli/test"
	"github.com/hotaisle/hotaisle-go/api"

	"github.com/stretchr/testify/assert"
)

func TestTeamListCommand_Success(t *testing.T) {
	app, _ := setupTestApp(t)

	mockTeams := []api.UserTeam{
		{
			Handle: "team-1",
			Name:   "Team 1",
			Roles:  []string{"owner"},
		},
		{
			Handle: "team-2",
			Name:   "Team 2",
			Roles:  []string{"member"},
		},
	}

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/teams/", http.MethodGet, 200, mockTeams)
	setMockSDKClient(t, app, mockClient)

	cmd, err := getCommand(app, teamCommands, "list", nil)
	assert.NoError(t, err)

	output := executeJSONCommand(t, app, cmd)

	var result []api.UserTeam
	err = json.Unmarshal([]byte(output), &result)
	assert.NoError(t, err)
	assert.Len(t, result, 2)
	assert.Equal(t, "team-1", result[0].Handle)
}

func TestTeamCreateCommand_Success(t *testing.T) {
	app, _ := setupTestApp(t)

	mockTeam := &api.UserTeamWithMembers{
		Handle:      "new-team",
		Name:        "New Team",
		Description: "A new team",
	}

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/teams/", http.MethodPost, 200, mockTeam)
	setMockSDKClient(t, app, mockClient)

	flags := map[string]string{
		"handle": "new-team",
		"name":   "New Team",
	}
	cmd, err := getCommand(app, teamCommands, "create", flags)
	assert.NoError(t, err)

	output := executeJSONCommand(t, app, cmd)

	var result api.UserTeamWithMembers
	err = json.Unmarshal([]byte(output), &result)
	assert.NoError(t, err)
	assert.Equal(t, "new-team", result.Handle)
}

func TestTeamGetCommand_Success(t *testing.T) {
	app, _ := setupTestApp(t)

	mockTeam := &api.UserTeamDetails{
		Handle: "test-team",
		Name:   "Test Team",
		Members: []api.TeamMember{
			{Name: "User 1", Email: "user1@example.com"},
		},
	}

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/teams/test-team/", http.MethodGet, 200, mockTeam)
	setMockSDKClient(t, app, mockClient)

	flags := map[string]string{
		"handle": "test-team",
	}
	cmd, err := getCommand(app, teamCommands, "get", flags)
	assert.NoError(t, err)

	output := executeJSONCommand(t, app, cmd)

	var result api.UserTeamDetails
	err = json.Unmarshal([]byte(output), &result)
	assert.NoError(t, err)
	assert.Equal(t, "test-team", result.Handle)
	assert.Len(t, result.Members, 1)
}

func TestTeamBalanceCommand_Success(t *testing.T) {
	app, _ := setupTestApp(t)

	mockBalance := &api.BalanceInfo{
		AvailableBalance:     1000,
		HourlyRate:           10,
		BareMetalServerCount: 2,
		VirtualMachineCount:  3,
	}

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/teams/test-team/balance/", http.MethodGet, 200, mockBalance)
	setMockSDKClient(t, app, mockClient)

	flags := map[string]string{
		"handle": "test-team",
	}
	cmd, err := getCommand(app, teamCommands, "balance", flags)
	assert.NoError(t, err)

	output := executeJSONCommand(t, app, cmd)

	var result api.BalanceInfo
	err = json.Unmarshal([]byte(output), &result)
	assert.NoError(t, err)
	assert.Equal(t, int64(1000), result.AvailableBalance)
	assert.Equal(t, 2, result.BareMetalServerCount)
	assert.Equal(t, 3, result.VirtualMachineCount)
}

func TestTeamMembersInviteCommand_Success(t *testing.T) {
	app, _ := setupTestApp(t)

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/teams/test-team/members/invitations/", http.MethodPost, 200, nil)
	setMockSDKClient(t, app, mockClient)

	flags := map[string]string{
		"handle": "test-team",
		"email":  "new@example.com",
		"name":   "New User",
		"role":   "member",
	}
	cmd, err := getCommand(app, teamCommands, "members.invite", flags)
	assert.NoError(t, err)

	output := executeCommand(t, cmd)

	assert.Contains(t, output, "Invitation sent successfully")
}

func TestTeamMembersRemoveCommand_Success(t *testing.T) {
	app, _ := setupTestApp(t)

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/teams/test-team/members/user@example.com/", http.MethodDelete, 200, nil)
	setMockSDKClient(t, app, mockClient)

	flags := map[string]string{
		"handle": "test-team",
		"email":  "user@example.com",
	}
	cmd, err := getCommand(app, teamCommands, "members.remove", flags)
	assert.NoError(t, err)

	output := executeCommand(t, cmd)

	assert.Contains(t, output, "Member removed successfully")
}
