package cli_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json/v2"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hiddeco/sshsig"
	appcli "github.com/hotaisle/hotaisle-cli/cmd/cli"
	"github.com/hotaisle/hotaisle-cli/test"
	"github.com/hotaisle/hotaisle-go"
	"github.com/hotaisle/hotaisle-go/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func startCLIAuthAgent(t *testing.T, keys ...any) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Unix domain socket ssh-agent tests require a Unix platform")
	}
	keyring := agent.NewKeyring()
	for _, key := range keys {
		require.NoError(t, keyring.Add(agent.AddedKey{PrivateKey: key}))
	}
	dir, err := os.MkdirTemp("", "ha-cli-ag-*")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	sockPath := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sockPath)
	require.NoError(t, err)

	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			wg.Go(func() {
				defer func() { _ = conn.Close() }()
				_ = agent.ServeAgent(keyring, conn)
			})
		}
	})
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	return sockPath
}

func newTestED25519Key(t *testing.T) (ed25519.PrivateKey, ssh.PublicKey) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(priv)
	require.NoError(t, err)
	return priv, signer.PublicKey()
}

func testTokenPair() api.TokenPair {
	return api.TokenPair{
		AccessToken:           api.AccessToken("ha_at_" + strings.Repeat("a", 24) + "." + strings.Repeat("b", 64)),
		RefreshToken:          api.RefreshToken("ha_rt_" + strings.Repeat("c", 24) + "." + strings.Repeat("d", 64)),
		TokenType:             "Bearer",
		AccessTokenExpiresAt:  time.Now().Add(10 * time.Minute),
		RefreshTokenExpiresAt: time.Now().Add(20 * time.Minute),
		SessionExpiresAt:      time.Now().Add(12 * time.Hour),
		SessionHandle:         strings.Repeat("e", 24),
	}
}

func TestSSHLoginWithAgentPersistsSSHConfigAndAuthenticatesSubsequentCommands(t *testing.T) {
	home := isolatedHome(t)
	priv1, _ := newTestED25519Key(t)
	priv2, pub2 := newTestED25519Key(t)
	t.Setenv("SSH_AUTH_SOCK", startCLIAuthAgent(t, priv1, priv2))

	pair := testTokenPair()
	var (
		mu         sync.Mutex
		challenges = map[string]ssh.PublicKey{}
		triedKeys  []string
		logouts    atomic.Int32
	)
	handler := func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/auth/ssh/challenges/":
			assert.Empty(t, req.Header.Get("Authorization"))
			var body api.SSHChallengeRequest
			raw, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(raw, &body))
			parsed, _, _, _, err := ssh.ParseAuthorizedKey([]byte(body.PublicKey))
			require.NoError(t, err)
			mu.Lock()
			triedKeys = append(triedKeys, ssh.FingerprintSHA256(parsed))
			challenge := "ssh-challenge-" + string(rune('a'+len(triedKeys)))
			challenges[challenge] = parsed
			mu.Unlock()
			return test.NewJSONResponse(t, http.StatusOK, api.SSHChallengeResponse{
				Challenge: challenge,
				ExpiresAt: time.Now().Add(time.Minute),
			}), nil
		case "/api/auth/ssh/sessions/":
			var proof api.SSHProofRequest
			raw, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(raw, &proof))
			mu.Lock()
			subject := challenges[proof.Challenge]
			mu.Unlock()
			block, _ := pem.Decode([]byte(proof.Signature))
			require.NotNil(t, block)
			sig, err := sshsig.ParseSignature(block.Bytes)
			require.NoError(t, err)
			require.NoError(t, sshsig.Verify(
				strings.NewReader(proof.Challenge), sig, subject, sshsig.HashSHA512, "hotaisle-api-login",
			))
			if ssh.FingerprintSHA256(subject) != ssh.FingerprintSHA256(pub2) {
				return test.NewEmptyResponse(http.StatusUnauthorized), nil
			}
			return test.NewJSONResponse(t, http.StatusOK, pair), nil
		case "/api/auth/logout/":
			var body api.LogoutRequest
			raw, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(raw, &body))
			assert.Equal(t, pair.RefreshToken, body.RefreshToken)
			logouts.Add(1)
			return test.NewEmptyResponse(http.StatusNoContent), nil
		case "/api/user/":
			assert.Equal(t, "Bearer "+pair.AccessToken.Token(), req.Header.Get("Authorization"))
			return test.NewJSONResponse(t, http.StatusOK, api.GetUserResponse{
				User:  api.User{Name: "SSH User", Email: "ssh@example.com"},
				Teams: []api.UserTeam{{Handle: "team-ssh", Name: "SSH Team", Roles: []string{api.RoleOwner}}},
			}), nil
		case "/api/user/ssh_keys/":
			assert.Equal(t, "Bearer "+pair.AccessToken.Token(), req.Header.Get("Authorization"))
			return test.NewJSONResponse(t, http.StatusOK, []api.SSHKey{
				{Type: pub2.Type(), PublicKey: strings.Fields(string(ssh.MarshalAuthorizedKey(pub2)))[1], Fingerprint: ssh.FingerprintSHA256(pub2)},
			}), nil
		case "/api/teams/team-ssh/balance/":
			assert.Equal(t, "Bearer "+pair.AccessToken.Token(), req.Header.Get("Authorization"))
			return test.NewJSONResponse(t, http.StatusOK, api.BalanceInfo{AvailableBalance: 5000}), nil
		default:
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL.Path)
			return nil, nil
		}
	}

	// 1. Log in with --ssh (in JSON mode too — ssh-agent needs no prompts!).
	code, stdout, stderr := execute(t, t.Context(), []string{"--json", "login", "--ssh", "--non-interactive"}, handler)
	require.Zero(t, code, stderr)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, `"auth_method": "ssh"`)
	assert.Contains(t, stdout, `"team": "team-ssh"`)
	assert.Contains(t, stdout, ssh.FingerprintSHA256(pub2))
	assert.Equal(t, int32(1), logouts.Load(), "login token session must be logged out cleanly on exit")

	// Verify saved config stores SSH metadata and NO api_token secret.
	rawCfg, err := os.ReadFile(filepath.Join(home, ".hotaisle", "config.json"))
	require.NoError(t, err)
	assert.NotContains(t, string(rawCfg), pair.AccessToken.Token())
	assert.NotContains(t, string(rawCfg), pair.RefreshToken.Token())
	var saved map[string]any
	require.NoError(t, json.Unmarshal(rawCfg, &saved))
	assert.Equal(t, "ssh", saved["auth_method"])
	assert.Equal(t, ssh.FingerprintSHA256(pub2), saved["ssh_key_fingerprint"])
	assert.Equal(t, "team-ssh", saved["default_team"])
	assert.Empty(t, saved["api_token"])

	// 2. Subsequent commands reuse saved fingerprint so pub2 succeeds on the FIRST attempt.
	mu.Lock()
	triedKeys = nil
	mu.Unlock()

	code, stdout, stderr = execute(t, t.Context(), []string{"--json", "doctor"}, handler)
	require.Zero(t, code, stderr)
	assert.Empty(t, stderr)
	assert.Contains(t, stdout, `"auth_method": "ssh"`)
	assert.Contains(t, stdout, ssh.FingerprintSHA256(pub2))
	assert.Equal(t, int32(2), logouts.Load())

	mu.Lock()
	assert.Equal(t, []string{ssh.FingerprintSHA256(pub2)}, triedKeys, "saved fingerprint should be tried first")
	mu.Unlock()

	// 3. `whoami` also authenticates transparently via ssh-agent.
	code, stdout, stderr = execute(t, t.Context(), []string{"whoami"}, handler)
	require.Zero(t, code, stderr)
	assert.Contains(t, stdout, "ssh@example.com")
	assert.Equal(t, int32(3), logouts.Load())
}

func TestSSHLoginCreateAPIKeyMintsAndSavesToken(t *testing.T) {
	home := isolatedHome(t)
	priv, pub := newTestED25519Key(t)
	t.Setenv("SSH_AUTH_SOCK", startCLIAuthAgent(t, priv))

	pair := testTokenPair()
	const mintedToken = "ha_ak_0123456789abcdef01234567." + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	var (
		createdReq api.UserAPIKeyRequest
		logouts    atomic.Int32
	)

	handler := func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/auth/ssh/challenges/":
			return test.NewJSONResponse(t, http.StatusOK, api.SSHChallengeResponse{
				Challenge: "ssh-challenge-mint",
				ExpiresAt: time.Now().Add(time.Minute),
			}), nil
		case "/api/auth/ssh/sessions/":
			return test.NewJSONResponse(t, http.StatusOK, pair), nil
		case "/api/auth/logout/":
			logouts.Add(1)
			return test.NewEmptyResponse(http.StatusNoContent), nil
		case "/api/user/":
			return test.NewJSONResponse(t, http.StatusOK, api.GetUserResponse{
				User: api.User{Name: "SSH User", Email: "ssh@example.com"},
				Teams: []api.UserTeam{
					{Handle: "team-a", Name: "Team A", Roles: []string{api.RoleOwner, api.RoleUser}},
					{Handle: "pending-invite", Name: "Pending", Roles: []string{api.RoleUser}, Invitation: true},
				},
			}), nil
		case "/api/user/ssh_keys/":
			return test.NewJSONResponse(t, http.StatusOK, []api.SSHKey{
				{Type: pub.Type(), PublicKey: strings.Fields(string(ssh.MarshalAuthorizedKey(pub)))[1], Fingerprint: ssh.FingerprintSHA256(pub)},
			}), nil
		case "/api/user/api_keys/":
			assert.Equal(t, http.MethodPost, req.Method)
			raw, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(raw, &createdReq))
			return test.NewJSONResponse(t, http.StatusOK, api.UserAPIKeyWithToken{
				Prefix:   "0123456789abcdef01234567",
				Label:    *createdReq.Label,
				UserRole: *createdReq.UserRole,
				Token:    mintedToken,
			}), nil
		default:
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL.Path)
			return nil, nil
		}
	}

	code, stdout, stderr := execute(t, t.Context(), []string{
		"--json", "login", "--ssh", "--create-api-key", "--key-label", "laptop-cli", "--non-interactive",
	}, handler)
	require.Zero(t, code, stderr)
	assert.Empty(t, stderr)
	assert.NotContains(t, stdout+stderr, mintedToken, "minted API token must never be printed")
	assert.Contains(t, stdout, `"auth_method": "api_key"`)
	assert.Contains(t, stdout, `"api_key_prefix": "0123456789abcdef01234567"`)
	assert.Equal(t, int32(1), logouts.Load())

	require.NotNil(t, createdReq.Label)
	assert.Equal(t, "laptop-cli", *createdReq.Label)
	require.NotNil(t, createdReq.UserRole)
	assert.Equal(t, api.RoleOwner, *createdReq.UserRole)
	require.NotNil(t, createdReq.Teams)
	assert.Equal(t, []api.UserAPIKeyTeamRoles{{Team: "team-a", Roles: []string{api.RoleOwner, api.RoleUser}}}, *createdReq.Teams)

	rawCfg, err := os.ReadFile(filepath.Join(home, ".hotaisle", "config.json"))
	require.NoError(t, err)
	var saved map[string]string
	require.NoError(t, json.Unmarshal(rawCfg, &saved))
	assert.Equal(t, "api_key", saved["auth_method"])
	assert.Equal(t, mintedToken, saved["api_token"])
	assert.Equal(t, "team-a", saved["default_team"])
}

func TestEmailLoginWaitsCompletesMintsAPIKeyAndNeverLeaksTicketOrToken(t *testing.T) {
	home := isolatedHome(t)
	pair := testTokenPair()
	const (
		claimTicket = "private-secret-claim-ticket-do-not-print"
		mintedToken = "ha_ak_fedcba9876543210fedcba98." + "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	)

	var (
		waitCalls  atomic.Int32
		logouts    atomic.Int32
		createdReq api.UserAPIKeyRequest
	)
	handler := func(req *http.Request) (*http.Response, error) {
		var raw []byte
		if req.Body != nil {
			var err error
			raw, err = io.ReadAll(req.Body)
			require.NoError(t, err)
		}
		switch req.URL.Path {
		case "/api/user/email/login/":
			assert.Equal(t, http.MethodPost, req.Method)
			assert.Empty(t, req.Header.Get("Authorization"))
			var body api.EmailLoginRequest
			require.NoError(t, json.Unmarshal(raw, &body))
			assert.Equal(t, "user@example.com", body.Email)
			return test.NewJSONResponse(t, http.StatusOK, api.EmailLoginResponse{
				Email:       api.NewEmail(body.Email),
				ClaimTicket: claimTicket,
				ExpiresAt:   time.Now().Add(10 * time.Minute),
			}), nil
		case "/api/user/email/wait/":
			var body api.EmailLoginClaimRequest
			require.NoError(t, json.Unmarshal(raw, &body))
			assert.Equal(t, claimTicket, body.ClaimTicket)
			if waitCalls.Add(1) == 1 {
				return test.NewEmptyResponse(http.StatusAccepted), nil
			}
			return test.NewEmptyResponse(http.StatusNoContent), nil
		case "/api/user/email/complete/":
			var body api.EmailLoginClaimRequest
			require.NoError(t, json.Unmarshal(raw, &body))
			assert.Equal(t, claimTicket, body.ClaimTicket)
			return test.NewJSONResponse(t, http.StatusOK, pair), nil
		case "/api/user/":
			assert.Equal(t, "Bearer "+pair.AccessToken.Token(), req.Header.Get("Authorization"))
			return test.NewJSONResponse(t, http.StatusOK, api.GetUserResponse{
				User: api.User{Name: "Email User", Email: "user@example.com"},
				Teams: []api.UserTeam{
					{Handle: "acme", Name: "Acme", Roles: []string{api.RoleOwner}},
				},
			}), nil
		case "/api/user/ssh_keys/":
			return test.NewJSONResponse(t, http.StatusOK, []api.SSHKey{}), nil
		case "/api/user/api_keys/":
			require.NoError(t, json.Unmarshal(raw, &createdReq))
			return test.NewJSONResponse(t, http.StatusOK, api.UserAPIKeyWithToken{
				Prefix:   "fedcba9876543210fedcba98",
				Label:    *createdReq.Label,
				UserRole: *createdReq.UserRole,
				Token:    mintedToken,
			}), nil
		case "/api/auth/logout/":
			logouts.Add(1)
			return test.NewEmptyResponse(http.StatusNoContent), nil
		default:
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL.Path)
			return nil, nil
		}
	}

	code, stdout, stderr := execute(t, t.Context(), []string{
		"login", "--email", "User@Example.COM", "--key-label", "email-cli", "--non-interactive",
	}, handler)
	require.Zero(t, code, stderr)
	assert.Equal(t, int32(2), waitCalls.Load())
	assert.Equal(t, int32(1), logouts.Load())

	// Request code must be displayed on stderr, while private claim ticket and minted token must never appear.
	assert.Contains(t, stderr, api.EmailLoginFingerprint(claimTicket))
	assert.NotContains(t, stdout+stderr, claimTicket)
	assert.NotContains(t, stdout+stderr, mintedToken)
	assert.Contains(t, stdout, "Setup complete for team acme.")
	assert.Contains(t, stdout, "fedcba9876543210fedcba98")

	rawCfg, err := os.ReadFile(filepath.Join(home, ".hotaisle", "config.json"))
	require.NoError(t, err)
	assert.NotContains(t, string(rawCfg), claimTicket)
	var saved map[string]string
	require.NoError(t, json.Unmarshal(rawCfg, &saved))
	assert.Equal(t, "api_key", saved["auth_method"])
	assert.Equal(t, mintedToken, saved["api_token"])
	assert.Equal(t, "acme", saved["default_team"])
}

func TestEmailLoginAllowsNewUserWithoutTeams(t *testing.T) {
	home := isolatedHome(t)
	pair := testTokenPair()
	const mintedToken = "ha_ak_111111111111111111111111." + "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"

	handler := func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/user/email/login/":
			return test.NewJSONResponse(t, http.StatusOK, api.EmailLoginResponse{
				Email:       "new@example.com",
				ClaimTicket: "ticket-new-user",
				ExpiresAt:   time.Now().Add(10 * time.Minute),
			}), nil
		case "/api/user/email/wait/":
			return test.NewEmptyResponse(http.StatusNoContent), nil
		case "/api/user/email/complete/":
			return test.NewJSONResponse(t, http.StatusOK, pair), nil
		case "/api/user/":
			return test.NewJSONResponse(t, http.StatusOK, api.GetUserResponse{
				User:  api.User{Name: "new@example.com", Email: "new@example.com"},
				Teams: []api.UserTeam{},
			}), nil
		case "/api/user/ssh_keys/":
			return test.NewJSONResponse(t, http.StatusOK, []api.SSHKey{}), nil
		case "/api/user/api_keys/":
			return test.NewJSONResponse(t, http.StatusOK, api.UserAPIKeyWithToken{
				Prefix:   "111111111111111111111111",
				UserRole: api.RoleOwner,
				Token:    mintedToken,
			}), nil
		case "/api/auth/logout/":
			return test.NewEmptyResponse(http.StatusNoContent), nil
		default:
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL.Path)
			return nil, nil
		}
	}

	code, stdout, stderr := execute(t, t.Context(), []string{"login", "--email", "new@example.com", "--non-interactive"}, handler)
	require.Zero(t, code, stderr)
	assert.Contains(t, stdout, "Setup complete.")
	assert.Contains(t, stdout, "hotaisle team create")

	rawCfg, err := os.ReadFile(filepath.Join(home, ".hotaisle", "config.json"))
	require.NoError(t, err)
	var saved map[string]string
	require.NoError(t, json.Unmarshal(rawCfg, &saved))
	assert.Equal(t, mintedToken, saved["api_token"])
	assert.Empty(t, saved["default_team"])
}

func TestEmailLoginTimeoutAndUnauthorizedPreserveConfig(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		home := isolatedHome(t)
		code, stdout, stderr := execute(t, t.Context(), []string{"login", "--email", "user@example.com", "--timeout", "15ms"}, func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/api/user/email/login/" {
				return test.NewJSONResponse(t, http.StatusOK, api.EmailLoginResponse{
					Email: "user@example.com", ClaimTicket: "ticket-timeout", ExpiresAt: time.Now().Add(time.Minute),
				}), nil
			}
			<-req.Context().Done()
			return nil, req.Context().Err()
		})
		assert.NotZero(t, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "timed out waiting for email sign-in approval")
		_, err := os.Stat(filepath.Join(home, ".hotaisle"))
		assert.True(t, os.IsNotExist(err))
	})

	t.Run("expired_link_401", func(t *testing.T) {
		home := isolatedHome(t)
		code, stdout, stderr := execute(t, t.Context(), []string{"login", "--email", "user@example.com"}, func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/api/user/email/login/" {
				return test.NewJSONResponse(t, http.StatusOK, api.EmailLoginResponse{
					Email: "user@example.com", ClaimTicket: "ticket-expired", ExpiresAt: time.Now().Add(time.Minute),
				}), nil
			}
			return test.NewEmptyResponse(http.StatusUnauthorized), nil
		})
		assert.NotZero(t, code)
		assert.Empty(t, stdout)
		assert.Contains(t, stderr, "expired")
		_, err := os.Stat(filepath.Join(home, ".hotaisle"))
		assert.True(t, os.IsNotExist(err))
	})
}

func TestLoginFlagValidationAndStructuredEmailRejection(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"ssh_and_email", []string{"--json", "login", "--ssh", "--email", "a@b.com"}, "choose only one"},
		{"ssh_and_token_stdin", []string{"--json", "login", "--ssh", "--token-stdin"}, "choose only one"},
		{"email_in_json", []string{"--json", "login", "--email", "user@example.com"}, "cannot run with --json or --agent"},
		{"email_in_agent", []string{"--agent", "login", "--email", "user@example.com"}, "cannot run with --json or --agent"},
		{"invalid_email", []string{"login", "--email", "not-an-email"}, "valid email address"},
		{"key_label_without_create", []string{"--json", "login", "--ssh", "--key-label", "foo"}, "--key-label requires"},
		{"create_key_with_token_stdin", []string{"--json", "login", "--token-stdin", "--create-api-key"}, "--create-api-key"},
		{"non_positive_timeout", []string{"login", "--email", "user@example.com", "--timeout", "0s"}, "--timeout must be greater than zero"},
		{"timeout_with_ssh", []string{"--json", "login", "--ssh", "--timeout", "1m"}, "--timeout only applies"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolatedHome(t)
			code, stdout, stderr := execute(t, t.Context(), tc.args, noNetwork(t))
			assert.NotZero(t, code)
			if tc.args[0] == "--json" || tc.args[0] == "--agent" {
				assert.Equal(t, 2, code)
			}
			assert.Empty(t, stdout)
			assert.Contains(t, stderr, tc.want)
		})
	}
}

func TestSSHLoginAgentUnavailableReturnsAuthExitCode(t *testing.T) {
	isolatedHome(t)
	code, stdout, stderr := execute(t, t.Context(), []string{"--json", "login", "--ssh", "--ssh-agent-only"}, noNetwork(t))
	assert.Equal(t, 3, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, `"code": "authentication"`)
}

func TestAuthMethodEnvOverridesAndLogout(t *testing.T) {
	home := isolatedHome(t)
	priv, pub := newTestED25519Key(t)
	t.Setenv("SSH_AUTH_SOCK", startCLIAuthAgent(t, priv))

	// Invalid HOTAISLE_AUTH_METHOD fails with configuration exit code 2.
	t.Setenv("HOTAISLE_AUTH_METHOD", "bogus")
	code, stdout, stderr := execute(t, t.Context(), []string{"--json", "whoami"}, noNetwork(t))
	assert.Equal(t, 2, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, "HOTAISLE_AUTH_METHOD")

	// HOTAISLE_AUTH_METHOD=ssh authenticates with ssh-agent even without saved config.
	t.Setenv("HOTAISLE_AUTH_METHOD", "ssh")
	pair := testTokenPair()
	code, stdout, stderr = execute(t, t.Context(), []string{"--json", "whoami"}, func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/auth/ssh/challenges/":
			return test.NewJSONResponse(t, http.StatusOK, api.SSHChallengeResponse{Challenge: "env-ssh-chal", ExpiresAt: time.Now().Add(time.Minute)}), nil
		case "/api/auth/ssh/sessions/":
			return test.NewJSONResponse(t, http.StatusOK, pair), nil
		case "/api/user/":
			return test.NewJSONResponse(t, http.StatusOK, api.GetUserResponse{
				User: api.User{Name: "Env SSH", Email: "env-ssh@example.com"},
			}), nil
		case "/api/auth/logout/":
			return test.NewEmptyResponse(http.StatusNoContent), nil
		default:
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL.Path)
			return nil, nil
		}
	})
	require.Zero(t, code, stderr)
	assert.Contains(t, stdout, "env-ssh@example.com")
	t.Setenv("HOTAISLE_AUTH_METHOD", "")

	// Logout on an empty home does not create ~/.hotaisle.
	code, stdout, stderr = execute(t, t.Context(), []string{"--json", "logout"}, noNetwork(t))
	require.Zero(t, code, stderr)
	assert.JSONEq(t, `{"success":true,"cleared":false}`, stdout)
	_, err := os.Stat(filepath.Join(home, ".hotaisle"))
	assert.True(t, os.IsNotExist(err))

	// Save SSH config, then logout clears credentials while preserving default_team.
	cfgPath := filepath.Join(home, ".hotaisle", "config.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(cfgPath), 0o700))
	require.NoError(t, os.WriteFile(cfgPath, []byte(`{"log_level":"warn","auth_method":"ssh","ssh_key_fingerprint":"`+ssh.FingerprintSHA256(pub)+`","default_team":"keep-team"}`), 0o600))

	code, stdout, stderr = execute(t, t.Context(), []string{"logout"}, noNetwork(t))
	require.Zero(t, code, stderr)
	assert.Contains(t, stdout, "Cleared saved credentials.")

	data, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	var after map[string]string
	require.NoError(t, json.Unmarshal(data, &after))
	assert.Equal(t, "keep-team", after["default_team"])
	assert.Equal(t, "warn", after["log_level"])
	assert.Empty(t, after["auth_method"])
	assert.Empty(t, after["ssh_key_fingerprint"])
	assert.Empty(t, after["api_token"])
}

func TestSSHLoginFailurePreservesConfigAndConfigSetTokenClearsSSHMode(t *testing.T) {
	home := isolatedHome(t)
	cfgPath := filepath.Join(home, ".hotaisle", "config.json")
	saveConfig(t, cfgPath, "original-token", "original-team")
	before, err := os.ReadFile(cfgPath)
	require.NoError(t, err)

	priv, pub := newTestED25519Key(t)
	t.Setenv("SSH_AUTH_SOCK", startCLIAuthAgent(t, priv))

	// Rejected SSH key must preserve existing config untouched.
	code, stdout, stderr := execute(t, t.Context(), []string{"--json", "login", "--ssh", "--non-interactive"}, func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/auth/ssh/challenges/":
			return test.NewJSONResponse(t, http.StatusOK, api.SSHChallengeResponse{Challenge: "reject-chal", ExpiresAt: time.Now().Add(time.Minute)}), nil
		case "/api/auth/ssh/sessions/":
			return test.NewEmptyResponse(http.StatusUnauthorized), nil
		default:
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL.Path)
			return nil, nil
		}
	})
	assert.Equal(t, 3, code)
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, `"code": "authentication"`)

	after, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	assert.Equal(t, before, after)

	// Write SSH config, then run `config set token` and verify SSH fields are cleared.
	require.NoError(t, os.WriteFile(cfgPath, []byte(`{"auth_method":"ssh","ssh_key_fingerprint":"`+ssh.FingerprintSHA256(pub)+`","ssh_identity":"/tmp/key.pub","ssh_agent_only":true,"default_team":"team-1"}`), 0o600))
	t.Setenv("HOTAISLE_API_TOKEN", "ha_ak_new.token")
	code, _, stderr = execute(t, t.Context(), []string{"--json", "config", "set", "token"}, noNetwork(t))
	require.Zero(t, code, stderr)

	updated, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	var parsed map[string]string
	require.NoError(t, json.Unmarshal(updated, &parsed))
	assert.Equal(t, "ha_ak_new.token", parsed["api_token"])
	assert.Empty(t, parsed["auth_method"])
	assert.Empty(t, parsed["ssh_key_fingerprint"])
	assert.Empty(t, parsed["ssh_identity"])
}

func TestSetupTokenStdinCancelsOnContextCancel(t *testing.T) {
	home := isolatedHome(t)
	pr, pw := io.Pipe()
	t.Cleanup(func() {
		_ = pw.Close()
		_ = pr.Close()
	})

	ctx, cancel := context.WithCancel(t.Context())
	var stdout, stderr bytes.Buffer
	cmd := appcli.NewCommand(hotaisle.WithHTTPClient(test.NewMockHTTPClient(noNetwork(t))))
	cmd.Reader = pr
	cmd.Writer, cmd.ErrWriter = &stdout, &stderr

	done := make(chan error, 1)
	go func() {
		done <- cmd.Run(ctx, []string{"hotaisle", "setup", "--token-stdin"})
	}()

	time.Sleep(15 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("setup --token-stdin did not exit promptly after context cancellation")
	}
	_, err := os.Stat(filepath.Join(home, ".hotaisle"))
	assert.True(t, os.IsNotExist(err))
}
