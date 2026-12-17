package cli_test

import (
	"encoding/json/v2"
	"net/http"
	"testing"

	appcli "github.com/hotaisle/hotaisle-cli/cmd/cli"
	"github.com/hotaisle/hotaisle-cli/test"
	"github.com/hotaisle/hotaisle-go"
	"github.com/hotaisle/hotaisle-go/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAPIKeyAuthorizationNormalizationAndHeaders(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  string
	}{
		{"lookup.secret", "Bearer lookup.secret"},
		{"ha_ak_lookup.secret", "Bearer ha_ak_lookup.secret"},
		{"Bearer lookup.secret", "Bearer lookup.secret"},
		{"bearer ha_ak_lookup.secret", "Bearer ha_ak_lookup.secret"},
		{"Token lookup.secret", "Bearer lookup.secret"},
		{"tOkEn ha_ak_lookup.secret", "Bearer ha_ak_lookup.secret"},
		{"  BEARER\tha_ak_lookup.secret  ", "Bearer ha_ak_lookup.secret"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			isolatedHome(t)
			t.Setenv("HOTAISLE_API_TOKEN", tc.input)
			requests := 0
			code, stdout, stderr := execute(t, t.Context(), []string{"--json", "api-keys", "list"}, func(req *http.Request) (*http.Response, error) {
				requests++
				assert.Equal(t, []string{tc.want}, req.Header.Values(api.HeaderAuthorization))
				assert.Equal(t, "1", req.Header.Get(api.HeaderAPIVersion))
				assert.Equal(t, "1", req.Header.Get(api.HeaderAPIRevision))
				assert.Equal(t, hotaisle.SDKVersion, req.Header.Get(api.HeaderSDKVersion))
				assert.Equal(t, "hotaisle/"+appcli.Version, req.Header.Get("User-Agent"))
				if req.URL.Path == "/api/user/" {
					return test.NewOkResponse(), nil
				}
				return test.NewJSONResponse(t, http.StatusOK, []api.UserAPIKey{}), nil
			})
			require.Zero(t, code, stderr)
			assert.Equal(t, 2, requests)
			assert.JSONEq(t, "[]", stdout)
		})
	}
}

func TestMissingTokenFailsLocallyWithoutNetwork(t *testing.T) {
	for _, input := range []string{"", " \t "} {
		t.Run(input, func(t *testing.T) {
			isolatedHome(t)
			t.Setenv("HOTAISLE_API_TOKEN", input)
			code, stdout, stderr := execute(t, t.Context(), []string{"--json", "api-keys", "list"}, noNetwork(t))
			assert.Equal(t, 3, code)
			assert.Empty(t, stdout)
			assert.Contains(t, stderr, `"code": "authentication"`)
		})
	}
}

func TestTeamUpdateOnlySendsExplicitlySetFields(t *testing.T) {
	authenticatedHome(t)
	var captured api.TeamUpdate
	code, stdout, stderr := execute(t, t.Context(), []string{"--json", "team", "update", "--handle", "acme", "--description", ""}, withAuth(func(req *http.Request) (*http.Response, error) {
		assert.Equal(t, http.MethodPatch, req.Method)
		assert.Equal(t, "/api/teams/acme/", req.URL.Path)
		require.NoError(t, json.UnmarshalRead(req.Body, &captured))
		return test.NewJSONResponse(t, http.StatusOK, api.UserTeamWithMembers{
			Handle: "acme",
			Name:   "Acme",
		}), nil
	}))
	require.Zero(t, code, stderr)
	assert.Nil(t, captured.Handle)
	assert.Nil(t, captured.Name)
	require.NotNil(t, captured.Description)
	assert.Empty(t, *captured.Description)
	assert.Contains(t, stdout, `"handle": "acme"`)
}

func TestAPIKeyUpdateOnlySendsExplicitlySetFields(t *testing.T) {
	authenticatedHome(t)
	var captured api.UserAPIKeyRequest
	code, stdout, stderr := execute(t, t.Context(), []string{"--json", "api-keys", "update", "--prefix", "abc123", "--label", ""}, withAuth(func(req *http.Request) (*http.Response, error) {
		assert.Equal(t, http.MethodPatch, req.Method)
		assert.Equal(t, "/api/user/api_keys/abc123/", req.URL.Path)
		require.NoError(t, json.UnmarshalRead(req.Body, &captured))
		return test.NewJSONResponse(t, http.StatusOK, api.UserAPIKey{
			Prefix:   "abc123",
			UserRole: api.RoleOwner,
		}), nil
	}))
	require.Zero(t, code, stderr)
	require.NotNil(t, captured.Label)
	assert.Empty(t, *captured.Label)
	assert.Nil(t, captured.UserRole)
	assert.Nil(t, captured.Teams)
	assert.Contains(t, stdout, `"prefix": "abc123"`)
}

func TestUnsupportedAPIVersionReportsCompatibilityHint(t *testing.T) {
	authenticatedHome(t)
	code, stdout, stderr := execute(t, t.Context(), []string{"--json", "whoami"}, func(*http.Request) (*http.Response, error) {
		resp := test.NewJSONResponse(t, http.StatusBadRequest, api.Problem{
			Type:            api.ProblemUnsupportedAPIVersion,
			Title:           "Unsupported API version",
			Status:          http.StatusBadRequest,
			SupportedMajors: []int{2},
		})
		resp.Header.Set("Content-Type", api.ProblemJSON)
		return resp, nil
	})
	assert.Equal(t, 1, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, `"code": "unsupported_api_version"`)
	assert.Contains(t, stderr, "Upgrade hotaisle")
}

func TestTeamCreateAndInvitePassArgumentsInSDKOrder(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		authenticatedHome(t)
		var reqBody api.Team
		code, stdout, stderr := execute(t, t.Context(), []string{"--json", "team", "create", "--handle", "my-slug", "--name", "My Team", "--description", "Desc"}, withAuth(func(req *http.Request) (*http.Response, error) {
			require.NoError(t, json.UnmarshalRead(req.Body, &reqBody))
			return test.NewJSONResponse(t, http.StatusOK, api.UserTeamWithMembers{
				Team: reqBody,
			}), nil
		}))
		require.Zero(t, code, stderr)
		assert.Equal(t, "my-slug", reqBody.Handle)
		assert.Equal(t, "My Team", reqBody.Name)
		assert.Equal(t, "Desc", reqBody.Description)
		assert.Contains(t, stdout, `"handle": "my-slug"`)
		assert.Contains(t, stdout, `"members": []`)
	})

	t.Run("invite", func(t *testing.T) {
		authenticatedHome(t)
		var reqBody api.TeamInvitationRequest
		code, _, stderr := execute(t, t.Context(), []string{"--json", "team", "members", "invite", "--handle", "my-slug", "--name", "Jane Doe", "--email", "Jane@Example.com", "--role", "operator"}, withAuth(func(req *http.Request) (*http.Response, error) {
			require.NoError(t, json.UnmarshalRead(req.Body, &reqBody))
			return test.NewEmptyResponse(http.StatusNoContent), nil
		}))
		require.Zero(t, code, stderr)
		assert.Equal(t, "Jane Doe", reqBody.Name)
		assert.Equal(t, "jane@example.com", reqBody.Email)
		assert.Equal(t, []string{"operator"}, reqBody.Roles)
	})
}
