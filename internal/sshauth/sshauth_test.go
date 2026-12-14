package sshauth_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json/v2"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hiddeco/sshsig"
	"github.com/hotaisle/hotaisle-cli/internal/sshauth"
	"github.com/hotaisle/hotaisle-cli/test"
	"github.com/hotaisle/hotaisle-go"
	"github.com/hotaisle/hotaisle-go/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func startTestAgent(t *testing.T, keys ...any) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Unix domain socket ssh-agent tests require a Unix platform")
	}
	keyring := agent.NewKeyring()
	for _, key := range keys {
		require.NoError(t, keyring.Add(agent.AddedKey{PrivateKey: key}))
	}
	dir, err := os.MkdirTemp("", "ha-ag-*")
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

func generateED25519Key(t *testing.T) (ed25519.PrivateKey, ssh.PublicKey) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(priv)
	require.NoError(t, err)
	return priv, signer.PublicKey()
}

func generateECDSAKey(t *testing.T) (*ecdsa.PrivateKey, ssh.PublicKey) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(priv)
	require.NoError(t, err)
	return priv, signer.PublicKey()
}

func generateRSAKey(t *testing.T, bits int) (*rsa.PrivateKey, ssh.PublicKey) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, bits)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(priv)
	require.NoError(t, err)
	return priv, signer.PublicKey()
}

func validTokenPair() api.TokenPair {
	return api.TokenPair{
		AccessToken:           api.AccessToken("ha_at_" + strings.Repeat("1", 24) + "." + strings.Repeat("2", 64)),
		RefreshToken:          api.RefreshToken("ha_rt_" + strings.Repeat("3", 24) + "." + strings.Repeat("4", 64)),
		TokenType:             "Bearer",
		AccessTokenExpiresAt:  time.Now().Add(10 * time.Minute),
		RefreshTokenExpiresAt: time.Now().Add(20 * time.Minute),
		SessionExpiresAt:      time.Now().Add(12 * time.Hour),
		SessionHandle:         strings.Repeat("5", 24),
	}
}

func newSSHAuthMockClient(
	t *testing.T,
	accepted ssh.PublicKey,
	onChallenge func(pubKey string),
	overrideStatus int,
) *hotaisle.Client {
	t.Helper()
	var mu sync.Mutex
	challenges := map[string]ssh.PublicKey{}
	seq := 0

	httpClient := test.NewMockHTTPClient(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/auth/ssh/challenges/":
			if overrideStatus != 0 {
				return test.NewEmptyResponse(overrideStatus), nil
			}
			var body api.SSHChallengeRequest
			raw, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(raw, &body))
			if onChallenge != nil {
				onChallenge(body.PublicKey)
			}
			parsed, _, _, _, err := ssh.ParseAuthorizedKey([]byte(body.PublicKey))
			require.NoError(t, err)
			mu.Lock()
			seq++
			challenge := "challenge-token-" + string(rune('0'+seq))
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
			subject, ok := challenges[proof.Challenge]
			mu.Unlock()
			if !ok {
				return test.NewEmptyResponse(http.StatusUnauthorized), nil
			}
			block, rest := pem.Decode([]byte(proof.Signature))
			require.NotNil(t, block)
			require.Empty(t, rest)
			sig, err := sshsig.ParseSignature(block.Bytes)
			require.NoError(t, err)
			require.NoError(t, sshsig.Verify(
				strings.NewReader(proof.Challenge), sig, subject, sshsig.HashSHA512, "hotaisle-api-login",
			))
			if accepted == nil || ssh.FingerprintSHA256(subject) != ssh.FingerprintSHA256(accepted) {
				return test.NewEmptyResponse(http.StatusUnauthorized), nil
			}
			return test.NewJSONResponse(t, http.StatusOK, validTokenPair()), nil
		case "/api/auth/logout/":
			return test.NewEmptyResponse(http.StatusNoContent), nil
		default:
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL.Path)
			return nil, nil
		}
	})
	client, err := hotaisle.NewClient(hotaisle.WithHTTPClient(httpClient))
	require.NoError(t, err)
	return client
}

func TestAuthenticateViaSSHAgentKeyTypes(t *testing.T) {
	edPriv, edPub := generateED25519Key(t)
	ecPriv, ecPub := generateECDSAKey(t)
	rsaPriv, rsaPub := generateRSAKey(t, 2048)

	for _, tc := range []struct {
		name string
		priv any
		pub  ssh.PublicKey
	}{
		{"ed25519", edPriv, edPub},
		{"ecdsa-p256", ecPriv, ecPub},
		{"rsa-2048", rsaPriv, rsaPub},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("SSH_AUTH_SOCK", startTestAgent(t, tc.priv))

			assert.True(t, sshauth.HasAgentKeys(t.Context()))
			client := newSSHAuthMockClient(t, tc.pub, nil, 0)
			session, candidate, err := sshauth.Authenticate(t.Context(), client, sshauth.Options{AgentOnly: true})
			require.NoError(t, err)
			defer func() { _ = session.End(t.Context()) }()

			assert.Equal(t, ssh.FingerprintSHA256(tc.pub), candidate.Fingerprint)
			assert.Equal(t, "ssh-agent", candidate.Source)
			assert.NotEmpty(t, session.AccessToken())
		})
	}
}

func TestAuthenticateViaSSHAgentTriesMultipleKeysAndHonorsPreferredFingerprint(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	priv1, pub1 := generateED25519Key(t)
	priv2, pub2 := generateED25519Key(t)
	weakRSA, _ := generateRSAKey(t, 1024)
	t.Setenv("SSH_AUTH_SOCK", startTestAgent(t, weakRSA, priv1, priv2))

	var tried []string
	client := newSSHAuthMockClient(t, pub2, func(pubKey string) {
		parsed, _, _, _, err := ssh.ParseAuthorizedKey([]byte(pubKey))
		require.NoError(t, err)
		tried = append(tried, ssh.FingerprintSHA256(parsed))
	}, 0)

	session, candidate, err := sshauth.Authenticate(t.Context(), client, sshauth.Options{AgentOnly: true})
	require.NoError(t, err)
	_ = session.End(t.Context())
	assert.Equal(t, ssh.FingerprintSHA256(pub2), candidate.Fingerprint)
	// Weak RSA-1024 key must be filtered out before any HTTP request; pub1 gets 401 then pub2 succeeds.
	assert.Equal(t, []string{ssh.FingerprintSHA256(pub1), ssh.FingerprintSHA256(pub2)}, tried)

	// With PreferredFingerprint set to pub2, it must authenticate on the very first attempt.
	tried = nil
	session2, candidate2, err := sshauth.Authenticate(t.Context(), client, sshauth.Options{
		AgentOnly:            true,
		PreferredFingerprint: ssh.FingerprintSHA256(pub2),
	})
	require.NoError(t, err)
	_ = session2.End(t.Context())
	assert.Equal(t, ssh.FingerprintSHA256(pub2), candidate2.Fingerprint)
	assert.Equal(t, []string{ssh.FingerprintSHA256(pub2)}, tried)
}

func TestAuthenticateStopsImmediatelyOnNon401ServerErrors(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	priv1, _ := generateED25519Key(t)
	priv2, _ := generateED25519Key(t)
	t.Setenv("SSH_AUTH_SOCK", startTestAgent(t, priv1, priv2))

	attempts := 0
	client := newSSHAuthMockClient(t, nil, func(string) { attempts++ }, http.StatusTooManyRequests)
	_, _, err := sshauth.Authenticate(t.Context(), client, sshauth.Options{AgentOnly: true})
	require.Error(t, err)
	assert.True(t, hotaisle.IsStatus(err, http.StatusTooManyRequests))
	assert.Equal(t, 0, attempts)
}

func TestAuthenticateIdentityPrefersAgentForEncryptedKeyWithPubFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	priv, pub := generateED25519Key(t)
	t.Setenv("SSH_AUTH_SOCK", startTestAgent(t, priv))

	keyPath := filepath.Join(home, "encrypted_id_ed25519")
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "test", []byte("secret-pass"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(keyPath, pem.EncodeToMemory(block), 0o600))
	require.NoError(t, os.WriteFile(keyPath+".pub", ssh.MarshalAuthorizedKey(pub), 0o600))

	prompted := false
	client := newSSHAuthMockClient(t, pub, nil, 0)
	session, candidate, err := sshauth.Authenticate(t.Context(), client, sshauth.Options{
		Identity:    keyPath,
		Interactive: true,
		PassphrasePrompt: func(context.Context, string) ([]byte, error) {
			prompted = true
			return nil, errors.New("should not prompt when key is in ssh-agent")
		},
	})
	require.NoError(t, err)
	_ = session.End(t.Context())
	assert.False(t, prompted)
	assert.Equal(t, "ssh-agent", candidate.Source)
	assert.Equal(t, ssh.FingerprintSHA256(pub), candidate.Fingerprint)
}

func TestAuthenticateIdentityPubFileMatchesAgent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	priv, pub := generateED25519Key(t)
	t.Setenv("SSH_AUTH_SOCK", startTestAgent(t, priv))

	pubPath := filepath.Join(home, "agent-only.pub")
	require.NoError(t, os.WriteFile(pubPath, ssh.MarshalAuthorizedKey(pub), 0o600))

	client := newSSHAuthMockClient(t, pub, nil, 0)
	session, candidate, err := sshauth.Authenticate(t.Context(), client, sshauth.Options{
		Identity:  pubPath,
		AgentOnly: true,
	})
	require.NoError(t, err)
	_ = session.End(t.Context())
	assert.Equal(t, "ssh-agent", candidate.Source)
	assert.Equal(t, ssh.FingerprintSHA256(pub), candidate.Fingerprint)
}

func TestAuthenticateEncryptedPrivateKeyPromptsWhenInteractiveAndFailsWhenNot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SSH_AUTH_SOCK", "")

	priv, pub := generateED25519Key(t)
	keyPath := filepath.Join(home, "id_ed25519")
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "test", []byte("correct-pass"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(keyPath, pem.EncodeToMemory(block), 0o600))

	client := newSSHAuthMockClient(t, pub, nil, 0)

	_, _, err = sshauth.Authenticate(t.Context(), client, sshauth.Options{
		Identity:    keyPath,
		Interactive: false,
	})
	require.ErrorIs(t, err, sshauth.ErrPassphraseRequired)

	session, candidate, err := sshauth.Authenticate(t.Context(), client, sshauth.Options{
		Identity:    keyPath,
		Interactive: true,
		PassphrasePrompt: func(_ context.Context, path string) ([]byte, error) {
			assert.Equal(t, keyPath, path)
			return []byte("correct-pass"), nil
		},
	})
	require.NoError(t, err)
	_ = session.End(t.Context())
	assert.Equal(t, keyPath, candidate.Source)
	assert.Equal(t, ssh.FingerprintSHA256(pub), candidate.Fingerprint)

	// Canceling context during PassphrasePrompt returns context.Canceled immediately.
	cancelCtx, cancel := context.WithCancel(t.Context())
	_, _, err = sshauth.Authenticate(cancelCtx, client, sshauth.Options{
		Identity:    keyPath,
		Interactive: true,
		PassphrasePrompt: func(ctx context.Context, _ string) ([]byte, error) {
			cancel()
			<-ctx.Done()
			return nil, ctx.Err()
		},
	})
	require.ErrorIs(t, err, context.Canceled)
}

func TestAuthenticateFallsBackToDefaultKeyFileAndDeduplicatesAgentKeys(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	sshDir := filepath.Join(home, ".ssh")
	require.NoError(t, os.MkdirAll(sshDir, 0o700))

	priv, pub := generateED25519Key(t)
	block, err := ssh.MarshalPrivateKey(priv, "test")
	require.NoError(t, err)
	keyPath := filepath.Join(sshDir, "id_ed25519")
	require.NoError(t, os.WriteFile(keyPath, pem.EncodeToMemory(block), 0o600))
	require.NoError(t, os.WriteFile(keyPath+".pub", ssh.MarshalAuthorizedKey(pub), 0o600))

	// With no agent, default key file succeeds.
	t.Setenv("SSH_AUTH_SOCK", "")
	client := newSSHAuthMockClient(t, pub, nil, 0)
	session, candidate, err := sshauth.Authenticate(t.Context(), client, sshauth.Options{})
	require.NoError(t, err)
	_ = session.End(t.Context())
	assert.Equal(t, keyPath, candidate.Source)

	// With AgentOnly and no agent, fails without reading default files.
	_, _, err = sshauth.Authenticate(t.Context(), client, sshauth.Options{AgentOnly: true})
	require.ErrorIs(t, err, sshauth.ErrAgentUnavailable)

	// When the exact same key is in ssh-agent and rejected (401), do not try it twice via disk.
	t.Setenv("SSH_AUTH_SOCK", startTestAgent(t, priv))
	challenges := 0
	rejectClient := newSSHAuthMockClient(t, nil, func(string) { challenges++ }, 0)
	_, _, err = sshauth.Authenticate(t.Context(), rejectClient, sshauth.Options{})
	require.ErrorIs(t, err, sshauth.ErrAuthRejected)
	assert.Equal(t, 1, challenges)
}

func TestAuthenticateRejectsUnsupportedExplicitKeyWithoutNetwork(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SSH_AUTH_SOCK", "")

	_, weakPub := generateRSAKey(t, 1024)
	pubPath := filepath.Join(home, "weak.pub")
	require.NoError(t, os.WriteFile(pubPath, ssh.MarshalAuthorizedKey(weakPub), 0o600))

	client := newSSHAuthMockClient(t, nil, func(string) {
		t.Fatal("unsupported key must be rejected before requesting a challenge")
	}, 0)
	_, _, err := sshauth.Authenticate(t.Context(), client, sshauth.Options{Identity: pubPath})
	require.ErrorIs(t, err, sshauth.ErrUnsupportedKey)
}
