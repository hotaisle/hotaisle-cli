package cli_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	appcli "github.com/hotaisle/hotaisle-cli/cmd/cli"
	"github.com/hotaisle/hotaisle-cli/test"
	"github.com/hotaisle/hotaisle-go"
	"github.com/hotaisle/hotaisle-go/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func isolatedHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HOTAISLE_API_TOKEN", "")
	t.Setenv("HOTAISLE_AUTH_METHOD", "")
	t.Setenv("HOTAISLE_CONFIG_FILE", "")
	t.Setenv("HOTAISLE_DEFAULT_TEAM", "")
	t.Setenv("SSH_AUTH_SOCK", "")
	return home
}

func authenticatedHome(t *testing.T) string {
	t.Helper()
	home := isolatedHome(t)
	t.Setenv("HOTAISLE_API_TOKEN", "test-token")
	return home
}

func withAuth(handler func(*http.Request) (*http.Response, error)) func(*http.Request) (*http.Response, error) {
	authenticated := false
	return func(req *http.Request) (*http.Response, error) {
		if !authenticated && req.Method == http.MethodGet && req.URL.Path == "/api/user/" {
			authenticated = true
			return test.NewOkResponse(), nil
		}
		return handler(req)
	}
}

func execute(t *testing.T, ctx context.Context, args []string, handler func(*http.Request) (*http.Response, error)) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := appcli.Execute(ctx, append([]string{"hotaisle"}, args...), &stdout, &stderr,
		hotaisle.WithHTTPClient(test.NewMockHTTPClient(handler)))
	return code, stdout.String(), stderr.String()
}

func noNetwork(t *testing.T) func(*http.Request) (*http.Response, error) {
	t.Helper()
	return func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected API request")
		return nil, nil
	}
}

func saveConfig(t *testing.T, path, token, team string) {
	t.Helper()
	data, err := json.Marshal(map[string]string{"api_token": token, "default_team": team})
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, data, 0o600))
}

func TestHelpAndVersionDoNotReadOrWriteConfig(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"--version"}, {"vm", "provision", "--help"}, {"help", "setup"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			home := isolatedHome(t)
			t.Setenv("HOTAISLE_CONFIG_FILE", filepath.Join(home, "broken.json"))
			require.NoError(t, os.WriteFile(filepath.Join(home, "broken.json"), []byte("{broken"), 0o600))
			code, stdout, _ := execute(t, t.Context(), args, noNetwork(t))
			require.Zero(t, code)
			assert.NotEmpty(t, stdout)
			_, err := os.Stat(filepath.Join(home, ".hotaisle"))
			assert.True(t, os.IsNotExist(err))
		})
	}
}

func TestConfigOverridesSupplyCredentialsAndTeam(t *testing.T) {
	for _, source := range []string{"flag", "config_env", "token_env"} {
		t.Run(source, func(t *testing.T) {
			home := isolatedHome(t)
			saveConfig(t, filepath.Join(home, ".hotaisle/config.json"), "default-token", "default-team")
			custom := filepath.Join(home, "custom.json")
			saveConfig(t, custom, "custom-token", "custom-team")
			args := []string{"--json"}
			expectedToken, expectedTeam := "custom-token", "custom-team"
			switch source {
			case "flag":
				args = append(args, "--config-file", custom)
			case "config_env":
				t.Setenv("HOTAISLE_CONFIG_FILE", custom)
			default:
				t.Setenv("HOTAISLE_API_TOKEN", "  env-token  ")
				t.Setenv("HOTAISLE_DEFAULT_TEAM", "env-team")
				expectedToken, expectedTeam = "env-token", "env-team"
			}
			args = append(args, "vm", "list")
			code, stdout, stderr := execute(t, t.Context(), args, func(req *http.Request) (*http.Response, error) {
				assert.Equal(t, "Bearer "+expectedToken, req.Header.Get("Authorization"))
				if req.URL.Path == "/api/user/" {
					return test.NewOkResponse(), nil
				}
				assert.Equal(t, "/api/teams/"+expectedTeam+"/virtual_machines/", req.URL.Path)
				return test.NewJSONResponse(t, 200, []api.VirtualMachineDetails{}), nil
			})
			require.Zero(t, code, stderr)
			assert.JSONEq(t, "[]", stdout)
			assert.Empty(t, stderr)
		})
	}
}

func TestConfigWritesSelectedFileAndPreservesDefault(t *testing.T) {
	home := isolatedHome(t)
	defaultPath := filepath.Join(home, ".hotaisle/config.json")
	saveConfig(t, defaultPath, "default-token", "default-team")
	before, err := os.ReadFile(defaultPath)
	require.NoError(t, err)
	custom := filepath.Join(home, "new", "custom.json")
	code, stdout, stderr := execute(t, t.Context(), []string{"--json", "-c", custom, "config", "set", "default-team", "custom-team"}, noNetwork(t))
	require.Zero(t, code, stderr)
	assert.Contains(t, stdout, `"success": true`)
	data, err := os.ReadFile(custom)
	require.NoError(t, err)
	assert.Contains(t, string(data), "custom-team")
	after, err := os.ReadFile(defaultPath)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

func TestJSONMutationsAndLegacyOutput(t *testing.T) {
	for _, machine := range []bool{false, true} {
		t.Run(fmt.Sprint(machine), func(t *testing.T) {
			authenticatedHome(t)
			args := []string{"vm", "start", "--team", "team", "--vm", "vm-1"}
			if machine {
				args = append([]string{"--json"}, args...)
			}
			code, stdout, stderr := execute(t, t.Context(), args, withAuth(func(req *http.Request) (*http.Response, error) {
				assert.Equal(t, http.MethodPost, req.Method)
				return test.NewEmptyResponse(204), nil
			}))
			require.Zero(t, code, stderr)
			if machine {
				assert.JSONEq(t, `{"success":true,"message":"VM start command sent"}`, stdout)
			} else {
				assert.Equal(t, "VM start command sent\n", stdout)
			}
		})
	}
}

func TestJSONErrorsUseStderrAndCategorizedExitCodes(t *testing.T) {
	for _, tc := range []struct {
		status, exit int
		kind         string
	}{
		{400, 2, "invalid_arguments"},
		{401, 3, "authentication"},
		{403, 3, "authentication"},
		{404, 4, "not_found"},
		{409, 5, "conflict"},
		{422, 2, "invalid_arguments"},
		{429, 6, "temporary_failure"},
		{503, 6, "temporary_failure"},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			authenticatedHome(t)
			code, stdout, stderr := execute(t, t.Context(), []string{"--json", "user", "get"}, withAuth(func(*http.Request) (*http.Response, error) {
				return test.NewJSONResponse(t, tc.status, api.Problem{
					Type:   "about:blank",
					Title:  http.StatusText(tc.status),
					Status: tc.status,
					Detail: "request failed",
				}), nil
			}))
			assert.Equal(t, tc.exit, code)
			assert.Empty(t, stdout)
			var body struct {
				Error struct {
					Code       string `json:"code"`
					HTTPStatus int    `json:"http_status"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal([]byte(stderr), &body))
			assert.Equal(t, tc.kind, body.Error.Code)
			assert.Equal(t, tc.status, body.Error.HTTPStatus)
		})
	}
}

func TestJSONUsageErrorsDoNotPrintHelpToStdout(t *testing.T) {
	for _, args := range [][]string{{"--json", "vm", "get"}, {"--json", "vm", "get", "--unknown"}, {"--json", "--unknown"}, {"--json", "unknown"}, {"--json", "vm", "unknown"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			isolatedHome(t)
			code, stdout, stderr := execute(t, t.Context(), args, noNetwork(t))
			assert.Equal(t, 2, code, stderr)
			assert.Empty(t, stdout)
			var body map[string]any
			require.NoError(t, json.Unmarshal([]byte(stderr), &body))
		})
	}
}

func TestEnvironmentOverridesAreNotSavedByOtherConfigCommands(t *testing.T) {
	home := isolatedHome(t)
	path := filepath.Join(home, ".hotaisle", "config.json")
	saveConfig(t, path, "stored-token", "stored-team")
	t.Setenv("HOTAISLE_API_TOKEN", "ephemeral-token")
	t.Setenv("HOTAISLE_DEFAULT_TEAM", "ephemeral-team")
	code, _, stderr := execute(t, t.Context(), []string{"--json", "config", "set", "log-level", "debug"}, noNetwork(t))
	require.Zero(t, code, stderr)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotContains(t, string(data), "ephemeral")
	assert.Contains(t, string(data), "stored-token")
	assert.Contains(t, string(data), "stored-team")
}

func TestExplicitTeamOverridesEnvironment(t *testing.T) {
	authenticatedHome(t)
	t.Setenv("HOTAISLE_DEFAULT_TEAM", "env-team")
	code, _, stderr := execute(t, t.Context(), []string{"--json", "vm", "list", "--team", "explicit-team"}, withAuth(func(req *http.Request) (*http.Response, error) {
		assert.Equal(t, "/api/teams/explicit-team/virtual_machines/", req.URL.Path)
		return test.NewJSONResponse(t, 200, []api.VirtualMachineDetails{}), nil
	}))
	require.Zero(t, code, stderr)
}

func TestSetupRequiresCredentialsWithoutPrompting(t *testing.T) {
	home := isolatedHome(t)
	code, stdout, stderr := execute(t, t.Context(), []string{"--json", "setup", "--non-interactive"}, noNetwork(t))
	assert.Equal(t, 3, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, "no API token configured")
	_, err := os.Stat(filepath.Join(home, ".hotaisle"))
	assert.True(t, os.IsNotExist(err))
}

func TestSetupRegistersPublicKeyOnlyWhenMissing(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprint(existing), func(t *testing.T) {
			home := authenticatedHome(t)
			key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA example"
			keyPath := filepath.Join(home, "test.pub")
			require.NoError(t, os.WriteFile(keyPath, []byte(key+"\n"), 0o600))
			posts := 0
			code, stdout, stderr := execute(t, t.Context(), []string{"--json", "setup", "--non-interactive", "--ssh-key-file", keyPath}, func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/api/user/ssh_keys/" {
					saved := api.SSHKey{Type: "ssh-ed25519", PublicKey: strings.Fields(key)[1]}
					if req.Method == http.MethodPost {
						posts++
						data, err := io.ReadAll(req.Body)
						require.NoError(t, err)
						var body api.SSHKeyRequest
						require.NoError(t, json.Unmarshal(data, &body))
						assert.Equal(t, key, body.AuthorizedKey)
						return test.NewJSONResponse(t, 200, saved), nil
					}
					keys := []api.SSHKey{}
					if existing {
						keys = append(keys, saved)
					}
					return test.NewJSONResponse(t, 200, keys), nil
				}
				return setupResponse(t, req, []api.UserTeam{{Handle: "team"}})
			})
			require.Zero(t, code, stderr)
			assert.Contains(t, stdout, `"ssh_ready": true`)
			if existing {
				assert.Zero(t, posts)
			} else {
				assert.Equal(t, 1, posts)
			}
		})
	}
}

func TestSetupRejectsPrivateKeysWithoutWritingConfig(t *testing.T) {
	home := authenticatedHome(t)
	keyPath := filepath.Join(home, "private-key")
	require.NoError(t, os.WriteFile(keyPath, []byte("-----BEGIN OPENSSH PRIVATE KEY-----\nsecret-private-content"), 0o600))
	code, stdout, stderr := execute(t, t.Context(), []string{"--json", "setup", "--non-interactive", "--ssh-key-file", keyPath}, func(req *http.Request) (*http.Response, error) {
		assert.Equal(t, http.MethodGet, req.Method)
		return setupResponse(t, req, []api.UserTeam{{Handle: "team"}})
	})
	assert.Equal(t, 2, code)
	assert.Empty(t, stdout)
	assert.NotContains(t, stderr, "secret-private-content")
	_, err := os.Stat(filepath.Join(home, ".hotaisle"))
	assert.True(t, os.IsNotExist(err))
}

func TestSetupAuthenticationFailurePreservesConfig(t *testing.T) {
	home := isolatedHome(t)
	path := filepath.Join(home, ".hotaisle", "config.json")
	saveConfig(t, path, "stored-token", "stored-team")
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	t.Setenv("HOTAISLE_API_TOKEN", "invalid-token")
	code, _, _ := execute(t, t.Context(), []string{"--json", "setup", "--non-interactive"}, func(*http.Request) (*http.Response, error) {
		return test.NewEmptyResponse(401), nil
	})
	assert.Equal(t, 3, code)
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

func setupResponse(t *testing.T, req *http.Request, teams []api.UserTeam) (*http.Response, error) {
	t.Helper()
	switch req.URL.Path {
	case "/api/user/":
		return test.NewJSONResponse(t, 200, api.GetUserResponse{Teams: teams}), nil
	case "/api/user/ssh_keys/":
		return test.NewJSONResponse(t, 200, []api.SSHKey{}), nil
	default:
		t.Fatalf("unexpected request: %s %s", req.Method, req.URL.Path)
		return nil, nil
	}
}

func TestSetupUsesEnvironmentAndSelectsOnlyTeam(t *testing.T) {
	home := isolatedHome(t)
	t.Setenv("HOTAISLE_API_TOKEN", "Token ha_ak_lookup.secret")
	code, stdout, stderr := execute(t, t.Context(), []string{"--json", "setup", "--non-interactive"}, func(req *http.Request) (*http.Response, error) {
		assert.Equal(t, "Bearer ha_ak_lookup.secret", req.Header.Get("Authorization"))
		return setupResponse(t, req, []api.UserTeam{{Handle: "team"}})
	})
	require.Zero(t, code, stderr)
	assert.NotContains(t, stdout+stderr, "ha_ak_lookup.secret")
	assert.Contains(t, stdout, `"team": "team"`)
	assert.Contains(t, stdout, `"ssh_ready": false`)
	data, err := os.ReadFile(filepath.Join(home, ".hotaisle/config.json"))
	require.NoError(t, err)
	var saved map[string]string
	require.NoError(t, json.Unmarshal(data, &saved))
	assert.Equal(t, "Token ha_ak_lookup.secret", saved["api_token"])
}

func TestSetupNeverGuessesBetweenTeams(t *testing.T) {
	home := isolatedHome(t)
	t.Setenv("HOTAISLE_API_TOKEN", "secret-token")
	code, stdout, stderr := execute(t, t.Context(), []string{"--json", "setup", "--non-interactive"}, func(req *http.Request) (*http.Response, error) {
		return setupResponse(t, req, []api.UserTeam{{Handle: "one"}, {Handle: "two"}})
	})
	assert.Equal(t, 2, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, "one, two")
	_, err := os.Stat(filepath.Join(home, ".hotaisle"))
	assert.True(t, os.IsNotExist(err))
}

func TestSetupReadsTokenFromStdin(t *testing.T) {
	home := isolatedHome(t)
	var stdout, stderr bytes.Buffer
	cmd := appcli.NewCommand(hotaisle.WithHTTPClient(test.NewMockHTTPClient(func(req *http.Request) (*http.Response, error) {
		assert.Equal(t, "Bearer ha_ak_stdin.secret", req.Header.Get("Authorization"))
		return setupResponse(t, req, []api.UserTeam{{Handle: "team"}})
	})))
	cmd.Reader = strings.NewReader("ha_ak_stdin.secret\n")
	cmd.Writer, cmd.ErrWriter = &stdout, &stderr
	require.NoError(t, cmd.Run(t.Context(), []string{"hotaisle", "--json", "setup", "--token-stdin", "--non-interactive"}))
	assert.NotContains(t, stdout.String()+stderr.String(), "ha_ak_stdin.secret")
	data, err := os.ReadFile(filepath.Join(home, ".hotaisle/config.json"))
	require.NoError(t, err)
	var saved map[string]string
	require.NoError(t, json.Unmarshal(data, &saved))
	assert.Equal(t, "ha_ak_stdin.secret", saved["api_token"])
}

func TestDoctorIsReadOnlyAndWarnsAboutMissingSSHKeys(t *testing.T) {
	home := authenticatedHome(t)
	t.Setenv("HOTAISLE_DEFAULT_TEAM", "team")
	code, stdout, stderr := execute(t, t.Context(), []string{"--json", "doctor"}, func(req *http.Request) (*http.Response, error) {
		assert.Equal(t, http.MethodGet, req.Method)
		if strings.HasSuffix(req.URL.Path, "/balance/") {
			return test.NewJSONResponse(t, 200, api.BalanceInfo{AvailableBalance: 2000}), nil
		}
		return setupResponse(t, req, []api.UserTeam{{Handle: "team"}})
	})
	require.Zero(t, code, stderr)
	assert.Contains(t, stdout, `"ssh_key_count": 0`)
	assert.Contains(t, stdout, "Register an SSH public key")
	_, err := os.Stat(filepath.Join(home, ".hotaisle"))
	assert.True(t, os.IsNotExist(err))
}

func TestWaitHandlesProgressTerminalStatesAndDeadline(t *testing.T) {
	for _, tc := range []struct {
		name   string
		states []string
		exit   int
	}{
		{"progress", []string{"starting", "running"}, 0},
		{"terminal", []string{"crashed"}, 1},
		{"deadline", []string{"starting"}, 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authenticatedHome(t)
			calls := 0
			code, stdout, stderr := execute(t, t.Context(), []string{"--json", "vm", "wait", "--team", "team", "--vm", "vm", "--interval", "1ms", "--timeout", "30ms"}, withAuth(func(*http.Request) (*http.Response, error) {
				state := tc.states[min(calls, len(tc.states)-1)]
				calls++
				return test.NewJSONResponse(t, 200, api.VirtualMachineState{State: state}), nil
			}))
			assert.Equal(t, tc.exit, code, stderr)
			if tc.exit == 0 {
				assert.Contains(t, stdout, `"state": "running"`)
			} else {
				assert.Empty(t, stdout)
			}
		})
	}
}

func TestWaitCancelsInFlightRequest(t *testing.T) {
	authenticatedHome(t)
	code, stdout, stderr := execute(t, t.Context(), []string{"--json", "vm", "wait", "--team", "team", "--vm", "vm", "--timeout", "5ms"}, func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	assert.Equal(t, 7, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, `"code": "timeout"`)
}

func TestSSHUsesAdvertisedHostPortAndHotAisleUser(t *testing.T) {
	for _, resource := range []string{"vm", "bm"} {
		t.Run(resource, func(t *testing.T) {
			authenticatedHome(t)
			flag := "--vm"
			if resource == "bm" {
				flag = "--server"
			}
			code, stdout, stderr := execute(t, t.Context(), []string{"--json", resource, "ssh", "--team", "team", flag, "resource"}, withAuth(func(*http.Request) (*http.Response, error) {
				return test.NewJSONResponse(t, 200, map[string]any{"ssh_access": api.ExternalService{DNSName: "ssh.example.com", Port: 2222}}), nil
			}))
			require.Zero(t, code, stderr)
			assert.JSONEq(t, `{"host":"ssh.example.com","port":2222,"user":"hotaisle","argv":["ssh","-p","2222","--","hotaisle@ssh.example.com"]}`, stdout)
		})
	}
}

func TestSSHRejectsShellSyntaxInConnectionMetadata(t *testing.T) {
	authenticatedHome(t)
	code, stdout, stderr := execute(t, t.Context(), []string{"--json", "vm", "ssh", "--team", "team", "--vm", "vm"}, withAuth(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ssh_access":{"dns_name":"host;echo bad","port":22}}`)), Header: make(http.Header)}, nil
	}))
	assert.Equal(t, 2, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, "invalid SSH")
}
