package cli

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hotaisle/hotaisle-cli/internal/config"
	"github.com/hotaisle/hotaisle-go"

	"github.com/urfave/cli/v3"
)

func setupTestApp(t *testing.T) (*App, string) {
	t.Helper()
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)
	t.Setenv("HOTAISLE_API_TOKEN", "")
	t.Setenv("HOTAISLE_AUTH_METHOD", "")
	t.Setenv("HOTAISLE_DEFAULT_TEAM", "")
	t.Setenv("SSH_AUTH_SOCK", "")

	cfg := &config.Config{
		ApiToken:    "",
		LogLevel:    "info",
		DefaultTeam: "",
	}

	app := &App{
		Config: cfg,
	}

	return app, tmpDir
}

func setMockSDKClient(t *testing.T, app *App, httpClient *http.Client) {
	t.Helper()
	if app.Config != nil && app.Config.ApiToken == "" {
		app.Config.ApiToken = "test-token"
	}
	sdkClient, err := newSDKClient("1.0.0", hotaisle.WithHTTPClient(httpClient))
	require.NoError(t, err)
	app.Client = sdkClient
}

func TestMakeApp(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	app, err := makeApp()
	assert.NoError(t, err)
	assert.NotNil(t, app)

	assert.NotNil(t, app.Config)
	assert.GreaterOrEqual(t, len(app.Config.LogLevel), 0)

	assert.NotNil(t, app.Client)

	assert.NotNil(t, app.AppCli)
	assert.Equal(t, "Manage Hot Aisle resources from your terminal.", app.AppCli.Usage)
	assert.True(t, app.AppCli.EnableShellCompletion)
}

func TestMakeAppWithConfig(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	restoreVersion := Version
	restoreCommit := Commit
	restoreBranch := Branch
	defer func() {
		Version = restoreVersion
		Commit = restoreCommit
		Branch = restoreBranch
	}()

	Version = "1.2.3"
	Commit = "abc123"
	Branch = "main"

	app, err := makeApp()
	assert.NoError(t, err)
	assert.NotNil(t, app)

	versionInfo := app.AppCli.Version
	assert.Contains(t, versionInfo, "1.2.3")
	assert.Contains(t, versionInfo, "abc123")
	assert.Contains(t, versionInfo, "main")
	assert.Contains(t, versionInfo, "Go version")
}

func TestMakeAppCommands(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	app, err := makeApp()
	assert.NoError(t, err)
	assert.NotNil(t, app)

	assert.NotNil(t, app.AppCli.Commands)
	assert.Len(t, app.AppCli.Commands, 14)

	expectedCommands := []string{"config", "user", "team", "bm", "vm", "setup", "logout", "doctor", "ssh-keys", "api-keys", "whoami", "ssh", "rentals", "quickstart"}
	commandNames := []string{}
	for _, cmd := range app.AppCli.Commands {
		commandNames = append(commandNames, cmd.Name)
	}

	for _, expected := range expectedCommands {
		assert.Contains(t, commandNames, expected)
	}
}

func TestMakeAppConfigFileFlag(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	app, err := makeApp()
	assert.NoError(t, err)
	assert.NotNil(t, app)

	assert.NotNil(t, app.AppCli.Flags)
	assert.Len(t, app.AppCli.Flags, 3)
	var stringFlag *cli.StringFlag
	for _, flag := range app.AppCli.Flags {
		if candidate, ok := flag.(*cli.StringFlag); ok && candidate.Name == "config-file" {
			stringFlag = candidate
		}
	}
	require.NotNil(t, stringFlag)
	assert.Equal(t, "config-file", stringFlag.Name)
	assert.Contains(t, stringFlag.Value, config.Pretty)
}

func TestMakeAppWithLogLevel(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	app, err := makeApp()
	assert.NoError(t, err)
	assert.NotNil(t, app)

	assert.Equal(t, "info", app.Config.LogLevel)
}

func TestMakeAppWithInvalidConfig(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	configDir := filepath.Join(tmp, ".hotaisle")
	err := os.MkdirAll(configDir, 0o700)
	require.NoError(t, err)
	configPath := filepath.Join(configDir, "config.json")
	err = os.WriteFile(configPath, []byte("{invalid"), 0o600)
	require.NoError(t, err)

	app, err := makeApp()
	assert.NoError(t, err) // Configuration is loaded only when a command needs it.
	assert.NotNil(t, app)
}

func TestMakeCommands(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	cfg, _ := config.Load(nil)
	app := &App{
		Config: cfg,
	}

	commands := makeCommands(app)
	assert.NotNil(t, commands)
	assert.Len(t, commands, 14)

	expectedCommands := []string{"config", "user", "team", "bm", "vm"}
	commandNames := []string{}
	for _, cmd := range commands {
		commandNames = append(commandNames, cmd.Name)
	}

	for _, expected := range expectedCommands {
		assert.Contains(t, commandNames, expected)
	}
}

func TestMakeAppVersionFormat(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	restoreVersion := Version
	restoreCommit := Commit
	restoreBranch := Branch
	defer func() {
		Version = restoreVersion
		Commit = restoreCommit
		Branch = restoreBranch
	}()

	Version = "2.0.0"
	Commit = "def456"
	Branch = "release"

	app, err := makeApp()
	assert.NoError(t, err)
	assert.NotNil(t, app)

	versionInfo := app.AppCli.Version
	versions := strings.Split(versionInfo, "\n")
	assert.GreaterOrEqual(t, len(versions), 3)

	assert.Contains(t, versionInfo, "2.0.0")
	assert.Contains(t, versionInfo, "def456")
	assert.Contains(t, versionInfo, "release")
}

func TestMakeAppDefaultValues(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	app, err := makeApp()
	assert.NoError(t, err)
	assert.NotNil(t, app)

	assert.NotNil(t, app.AppCli.Action)
	assert.True(t, app.AppCli.EnableShellCompletion)
}

func TestUserAgentTransportSetsDefaultUserAgent(t *testing.T) {
	var captured string
	rt := userAgentTransport{
		base: testRoundTripper(func(req *http.Request) (*http.Response, error) {
			captured = req.Header.Get("User-Agent")
			return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Header: make(http.Header)}, nil
		}),
		userAgent: "hotaisle/2.0.0",
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://admin.hotaisle.app/api/user/", nil)
	require.NoError(t, err)
	resp, err := rt.RoundTrip(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, "hotaisle/2.0.0", captured)
	assert.Empty(t, req.Header.Get("User-Agent"), "must clone request before setting User-Agent")
}

type testRoundTripper func(*http.Request) (*http.Response, error)

func (f testRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestPromptUnblocksImmediatelyOnContextCancel(t *testing.T) {
	pr, pw := io.Pipe()
	t.Cleanup(func() {
		_ = pw.Close()
		_ = pr.Close()
	})

	ctx, cancel := context.WithCancel(t.Context())
	var stderr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		_, err := prompt(ctx, bufio.NewReader(pr), &stderr, "Default team handle: ")
		done <- err
	}()

	time.Sleep(15 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("prompt did not return promptly after context cancellation")
	}
	assert.Equal(t, "Default team handle: \n", stderr.String())
}

func TestReadAllWithContextUnblocksImmediatelyOnContextCancel(t *testing.T) {
	pr, pw := io.Pipe()
	t.Cleanup(func() {
		_ = pw.Close()
		_ = pr.Close()
	})

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := readAllWithContext(ctx, pr, 1024)
		done <- err
	}()

	time.Sleep(15 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("readAllWithContext did not return promptly after context cancellation")
	}
}
