package cli

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/hotaisle/hotaisle-cli/test"
	"github.com/hotaisle/hotaisle-go/api"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUserGetCommand_Success(t *testing.T) {
	app, _ := setupTestApp(t)

	mockUser := &api.GetUserResponse{
		User: api.User{
			Name:    "Test User",
			Email:   "test@example.com",
			Created: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
		},
		Teams: []api.UserTeam{{
			Handle:                  "test-team",
			Name:                    "Test Team",
			Description:             "",
			MaximumVirtualMachines:  0,
			MaximumBareMetalServers: 0,
			Roles:                   []string{"owner"},
			EffectiveRoles:          []string{"operator"},
			Invitation:              true,
		}},
	}

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/user/", http.MethodGet, 200, mockUser)
	setMockSDKClient(t, app, mockClient)

	cmd, err := getCommand(app, userCommands, "get", nil)
	assert.NoError(t, err)

	output := executeJSONCommand(t, app, cmd)
	slog.Info(output)

	var result api.GetUserResponse
	err = json.Unmarshal([]byte(output), &result)
	assert.NoError(t, err, "output should be valid JSON")

	assert.Equal(t, "Test User", result.User.Name)
	assert.Equal(t, api.Email("test@example.com"), result.User.Email)
	assert.Len(t, result.Teams, 1)
	assert.Equal(t, "test-team", result.Teams[0].Handle)
}

func TestUserGetCommand_APIError(t *testing.T) {
	app, _ := setupTestApp(t)
	app.Config.ApiToken = "invalid-token"

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/user/", http.MethodGet, 401, nil)
	setMockSDKClient(t, app, mockClient)

	cmd, err := getCommand(app, userCommands, "get", nil)
	assert.NoError(t, err)

	err = cmd.Action(t.Context(), cmd)
	require.Error(t, err, "should return error for failed API call")
	slog.Info(err.Error())
}

func TestUserGetCommand_EmptyTeams(t *testing.T) {
	app, _ := setupTestApp(t)

	mockUser := &api.GetUserResponse{
		User: api.User{
			Name:    "Solo User",
			Email:   "solo@example.com",
			Created: time.Date(2024, 6, 15, 12, 30, 0, 0, time.UTC),
		},
		Teams: []api.UserTeam{},
	}

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/user/", http.MethodGet, 200, mockUser)
	setMockSDKClient(t, app, mockClient)

	cmd, err := getCommand(app, userCommands, "get", nil)
	assert.NoError(t, err)

	output := executeJSONCommand(t, app, cmd)

	var result api.GetUserResponse
	err = json.Unmarshal([]byte(output), &result)
	assert.NoError(t, err)

	assert.Equal(t, "Solo User", result.User.Name)
	assert.Empty(t, result.Teams)
}

func TestUserCommand_Structure(t *testing.T) {
	app, _ := setupTestApp(t)
	cmd := newCommandUser(app)

	assert.Equal(t, "user", cmd.Name)
	assert.Equal(t, "Manage user account.", cmd.Usage)
	assert.NotNil(t, cmd.Commands)
	assert.Len(t, cmd.Commands, 4)
}

func TestUserGetCommand_MultipleTeams(t *testing.T) {
	app, _ := setupTestApp(t)

	mockUser := &api.GetUserResponse{
		User: api.User{
			Name:    "Multi Team User",
			Email:   "multi@example.com",
			Created: time.Date(2024, 3, 10, 8, 15, 0, 0, time.UTC),
		},
		Teams: []api.UserTeam{
			{
				Handle:                  "team-one",
				Name:                    "Test Team",
				Description:             "",
				MaximumVirtualMachines:  0,
				MaximumBareMetalServers: 0,
				Roles:                   []string{"owner"},
				EffectiveRoles:          []string{"operator"},
				Invitation:              true,
			},
			{
				Handle:                  "team-two",
				Name:                    "Test Team",
				Description:             "",
				MaximumVirtualMachines:  0,
				MaximumBareMetalServers: 0,
				Roles:                   []string{"owner"},
				EffectiveRoles:          []string{"operator"},
				Invitation:              false,
			},
			{
				Handle:                  "team-three",
				Name:                    "Test Team",
				Description:             "",
				MaximumVirtualMachines:  0,
				MaximumBareMetalServers: 0,
				Roles:                   []string{"owner"},
				EffectiveRoles:          []string{"operator"},
				Invitation:              true,
			},
		},
	}

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/user/", http.MethodGet, 200, mockUser)
	setMockSDKClient(t, app, mockClient)

	cmd, err := getCommand(app, userCommands, "get", nil)
	assert.NoError(t, err)

	output := executeJSONCommand(t, app, cmd)

	var result api.GetUserResponse
	err = json.Unmarshal([]byte(output), &result)
	assert.NoError(t, err)

	assert.Equal(t, "Multi Team User", result.User.Name)
	assert.Len(t, result.Teams, 3)
	assert.Equal(t, "team-one", result.Teams[0].Handle)
	assert.Equal(t, "team-two", result.Teams[1].Handle)
	assert.Equal(t, "team-three", result.Teams[2].Handle)
	assert.True(t, result.Teams[0].Invitation)
	assert.False(t, result.Teams[1].Invitation)
	assert.True(t, result.Teams[2].Invitation)
}

func TestUserUpdateCommand_Success(t *testing.T) {
	app, _ := setupTestApp(t)

	mockUser := &api.User{
		Name:    "Updated Name",
		Email:   "test@example.com",
		Created: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
	}

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/user/", http.MethodPatch, 200, mockUser)
	setMockSDKClient(t, app, mockClient)

	cmd, err := getCommand(app, userCommands, "update", map[string]string{"name": "Updated Name"})
	assert.NoError(t, err)

	output := executeJSONCommand(t, app, cmd)

	var result api.User
	err = json.Unmarshal([]byte(output), &result)
	assert.NoError(t, err)

	assert.Equal(t, "Updated Name", result.Name)
}

func TestUserSSHKeysListCommand_Success(t *testing.T) {
	app, _ := setupTestApp(t)

	mockKeys := []api.SSHKey{
		{
			Type:        "ssh-rsa",
			PublicKey:   "AAAAB3NzaC1yc2EAAA...",
			Fingerprint: "SHA256:abc123",
			Comment:     "user@example.com",
		},
		{
			Type:        "ssh-ed25519",
			PublicKey:   "AAAAC3NzaC1lZDI1NTE5...",
			Fingerprint: "SHA256:def456",
			Comment:     "user@work.com",
		},
	}

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/user/ssh_keys/", http.MethodGet, 200, mockKeys)
	setMockSDKClient(t, app, mockClient)

	cmd, err := getCommand(app, userCommands, "ssh-keys.list", nil)
	assert.NoError(t, err)

	output := executeJSONCommand(t, app, cmd)

	var result []api.SSHKey
	err = json.Unmarshal([]byte(output), &result)
	assert.NoError(t, err)

	assert.Len(t, result, 2)
	assert.Equal(t, "SHA256:abc123", result[0].Fingerprint)
	assert.Equal(t, "SHA256:def456", result[1].Fingerprint)
}

func TestUserSSHKeysAddCommand_Success(t *testing.T) {
	app, _ := setupTestApp(t)

	mockKey := &api.SSHKey{
		Type:        "ssh-rsa",
		PublicKey:   "AAAAB3NzaC1yc2EAAA...",
		Fingerprint: "SHA256:abc123",
		Comment:     "user@example.com",
	}

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/user/ssh_keys/", http.MethodPost, 200, mockKey)
	setMockSDKClient(t, app, mockClient)

	cmd, err := getCommand(app, userCommands, "ssh-keys.add", map[string]string{
		"key": "ssh-rsa AAAAB3NzaC1yc2EAAA... user@example.com",
	})
	assert.NoError(t, err)

	output := executeJSONCommand(t, app, cmd)

	var result api.SSHKey
	err = json.Unmarshal([]byte(output), &result)
	assert.NoError(t, err)

	assert.Equal(t, "SHA256:abc123", result.Fingerprint)
}

func TestUserSSHKeysDeleteCommand_Success(t *testing.T) {
	app, _ := setupTestApp(t)

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/user/ssh_keys/SHA256:abc123/", http.MethodDelete, 204, nil)
	setMockSDKClient(t, app, mockClient)

	cmd, err := getCommand(app, userCommands, "ssh-keys.delete", map[string]string{"fingerprint": "SHA256:abc123"})
	assert.NoError(t, err)

	output := executeCommand(t, cmd)

	assert.Contains(t, output, "SSH key deleted successfully")
}

func TestUserAPIKeysListCommand_Success(t *testing.T) {
	app, _ := setupTestApp(t)

	mockKeys := []api.UserAPIKey{
		{
			Prefix:   "abc123",
			Label:    "Development key",
			UserRole: "owner",
			Teams:    []api.UserAPIKeyTeam{},
		},
		{
			Prefix:   "def456",
			Label:    "Production key",
			UserRole: "user",
			Teams:    []api.UserAPIKeyTeam{},
		},
	}

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/user/api_keys/", http.MethodGet, 200, mockKeys)
	setMockSDKClient(t, app, mockClient)

	cmd, err := getCommand(app, userCommands, "api-keys.list", nil)
	assert.NoError(t, err)

	output := executeJSONCommand(t, app, cmd)

	var result []api.UserAPIKey
	err = json.Unmarshal([]byte(output), &result)
	assert.NoError(t, err)

	assert.Len(t, result, 2)
	assert.Equal(t, "abc123", result[0].Prefix)
	assert.Equal(t, "def456", result[1].Prefix)
	assert.NotContains(t, output, `"token"`)
	assert.NotContains(t, output, "ha_ak_")
}

func TestUserAPIKeysGetCommand_Success(t *testing.T) {
	app, _ := setupTestApp(t)

	mockKey := &api.UserAPIKey{
		Prefix:   "abc123",
		Label:    "Development key",
		UserRole: "owner",
		Teams:    []api.UserAPIKeyTeam{},
	}

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/user/api_keys/abc123/", http.MethodGet, 200, mockKey)
	setMockSDKClient(t, app, mockClient)

	cmd, err := getCommand(app, userCommands, "api-keys.get", map[string]string{"prefix": "abc123"})
	assert.NoError(t, err)

	output := executeJSONCommand(t, app, cmd)

	var result api.UserAPIKey
	err = json.Unmarshal([]byte(output), &result)
	assert.NoError(t, err)

	assert.Equal(t, "abc123", result.Prefix)
	assert.Equal(t, "Development key", result.Label)
	assert.NotContains(t, output, `"token"`)
	assert.NotContains(t, output, "ha_ak_")
}

func TestUserAPIKeysCreateCommand_Success(t *testing.T) {
	app, _ := setupTestApp(t)

	mockKey := &api.UserAPIKeyWithToken{
		Prefix:   "abc123",
		Label:    "New key",
		UserRole: "user",
		Teams:    []api.UserAPIKeyTeam{},
		Token:    "ha_ak_abc123.full-token-here",
	}

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/user/api_keys/", http.MethodPost, 200, mockKey)
	setMockSDKClient(t, app, mockClient)

	cmd, err := getCommand(app, userCommands, "api-keys.create", map[string]string{
		"label":     "New key",
		"user-role": "user",
	})
	assert.NoError(t, err)

	output := executeJSONCommand(t, app, cmd)

	var result api.UserAPIKeyWithToken
	err = json.Unmarshal([]byte(output), &result)
	assert.NoError(t, err)

	assert.Equal(t, "abc123", result.Prefix)
	assert.Equal(t, "ha_ak_abc123.full-token-here", result.Token)
}

func TestUserAPIKeysUpdateCommand_Success(t *testing.T) {
	app, _ := setupTestApp(t)

	mockKey := &api.UserAPIKey{
		Prefix:   "abc123",
		Label:    "Updated key",
		UserRole: "owner",
		Teams:    []api.UserAPIKeyTeam{},
	}

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/user/api_keys/abc123/", http.MethodPatch, 200, mockKey)
	setMockSDKClient(t, app, mockClient)

	cmd, err := getCommand(app, userCommands, "api-keys.update", map[string]string{
		"prefix":    "abc123",
		"label":     "Updated key",
		"user-role": "owner",
	})
	assert.NoError(t, err)

	output := executeJSONCommand(t, app, cmd)

	var result api.UserAPIKey
	err = json.Unmarshal([]byte(output), &result)
	assert.NoError(t, err)

	assert.Equal(t, "abc123", result.Prefix)
	assert.Equal(t, "Updated key", result.Label)
}

func TestUserAPIKeysDeleteCommand_Success(t *testing.T) {
	app, _ := setupTestApp(t)

	mockClient := test.NewMockHTTPClientWithAssertions(t, "/api/user/api_keys/abc123/", http.MethodDelete, 204, nil)
	setMockSDKClient(t, app, mockClient)

	cmd, err := getCommand(app, userCommands, "api-keys.delete", map[string]string{"prefix": "abc123"})
	assert.NoError(t, err)

	output := executeCommand(t, cmd)

	assert.Contains(t, output, "API key deleted successfully")
}
