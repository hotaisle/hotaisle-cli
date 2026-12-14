// Package sshauth authenticates with Hot Aisle using SSH keys from ssh-agent
// or local OpenSSH identity files.
package sshauth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/hotaisle/hotaisle-cli/internal/config"
	"github.com/hotaisle/hotaisle-go"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

const (
	agentDialTimeout = 5 * time.Second
	maxKeyFileBytes  = 1 << 20
)

var (
	// ErrNoKeys indicates no usable SSH key was found for authentication.
	ErrNoKeys = errors.New("no supported SSH keys available")
	// ErrUnsupportedKey indicates an explicit key uses an algorithm or size rejected by Hot Aisle.
	ErrUnsupportedKey = errors.New("unsupported SSH key")
	// ErrPassphraseRequired indicates an encrypted key needs a passphrase in non-interactive mode.
	ErrPassphraseRequired = errors.New("encrypted SSH key requires passphrase")
	// ErrAgentUnavailable indicates SSH_AUTH_SOCK could not be contacted.
	ErrAgentUnavailable = errors.New("ssh-agent is unavailable")
	// ErrAuthRejected indicates Hot Aisle rejected every candidate SSH key.
	ErrAuthRejected = errors.New("SSH authentication failed")
)

var defaultIdentityFiles = []string{
	"~/.ssh/id_ed25519",
	"~/.ssh/id_ecdsa",
	"~/.ssh/id_rsa",
}

// Candidate describes one SSH signer ready for Hot Aisle SSH authentication.
type Candidate struct {
	Signer      ssh.Signer
	Fingerprint string
	Source      string
}

// Options configures SSH key discovery and authentication.
type Options struct {
	// Identity selects a specific private key file or matching .pub file.
	Identity string
	// PreferredFingerprint prioritizes a matching SHA256:... key when auto-discovering.
	PreferredFingerprint string
	// AgentOnly restricts discovery to keys loaded in ssh-agent.
	AgentOnly bool
	// Interactive allows prompting for encrypted private key passphrases.
	Interactive bool
	// PassphrasePrompt reads a passphrase for an encrypted private key file.
	PassphrasePrompt func(ctx context.Context, keyPath string) ([]byte, error)
}

type agentSession struct {
	conn             net.Conn
	candidates       []Candidate
	unsupportedCount int
}

func (a *agentSession) Close() error {
	if a == nil || a.conn == nil {
		return nil
	}
	return a.conn.Close()
}

// HasAgentKeys reports whether ssh-agent is reachable and has at least one key
// accepted by Hot Aisle.
func HasAgentKeys(ctx context.Context) bool {
	ag, err := openAgent(ctx)
	if err != nil || ag == nil {
		return false
	}
	defer func() { _ = ag.Close() }()
	return len(ag.candidates) > 0
}

// Authenticate proves possession of a registered SSH key via ssh-agent or local
// identity files and returns an authenticated Hot Aisle token session.
func Authenticate(ctx context.Context, client *hotaisle.Client, opts Options) (*hotaisle.Session, Candidate, error) {
	if client == nil {
		return nil, Candidate{}, errors.New("API client is required")
	}
	ag, agentErr := openAgent(ctx)
	defer func() { _ = ag.Close() }()

	if strings.TrimSpace(opts.Identity) != "" {
		return authenticateIdentity(ctx, client, ag, agentErr, opts)
	}
	return authenticateAuto(ctx, client, ag, agentErr, opts)
}

func openAgent(ctx context.Context) (*agentSession, error) {
	socket := strings.TrimSpace(os.Getenv("SSH_AUTH_SOCK"))
	if socket == "" {
		return nil, nil
	}
	dialer := net.Dialer{Timeout: agentDialTimeout}
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, fmt.Errorf("connect to ssh-agent: %w", err)
	}
	signers, err := agent.NewClient(conn).Signers()
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("list ssh-agent keys: %w", err)
	}
	seen := make(map[string]struct{}, len(signers))
	candidates := make([]Candidate, 0, len(signers))
	unsupported := 0
	for _, signer := range signers {
		if signer == nil {
			continue
		}
		pub := signer.PublicKey()
		if !hotaisle.SupportedSSHKey(pub) {
			unsupported++
			continue
		}
		fp := ssh.FingerprintSHA256(pub)
		if _, dup := seen[fp]; dup {
			continue
		}
		seen[fp] = struct{}{}
		candidates = append(candidates, Candidate{
			Signer:      signer,
			Fingerprint: fp,
			Source:      "ssh-agent",
		})
	}
	return &agentSession{
		conn:             conn,
		candidates:       candidates,
		unsupportedCount: unsupported,
	}, nil
}

func authenticateIdentity(
	ctx context.Context,
	client *hotaisle.Client,
	ag *agentSession,
	agentErr error,
	opts Options,
) (*hotaisle.Session, Candidate, error) {
	resolved, err := config.ResolvePath(strings.TrimSpace(opts.Identity))
	if err != nil {
		return nil, Candidate{}, fmt.Errorf("resolve SSH identity path: %w", err)
	}
	data, err := readBoundedFile(resolved)
	if err != nil {
		return nil, Candidate{}, fmt.Errorf("read SSH identity %s: %w", opts.Identity, err)
	}

	if pubKey, ok := parseAuthorizedPublicKey(data); ok {
		if !hotaisle.SupportedSSHKey(pubKey) {
			return nil, Candidate{}, unsupportedKeyError(pubKey.Type())
		}
		fp := ssh.FingerprintSHA256(pubKey)
		if candidate, found := findAgentCandidate(ag, fp); found {
			return authenticateSingle(ctx, client, candidate)
		}
		if !opts.AgentOnly && strings.HasSuffix(resolved, ".pub") {
			privatePath := strings.TrimSuffix(resolved, ".pub")
			if privateData, readErr := readBoundedFile(privatePath); readErr == nil {
				signer, parseErr := parsePrivateKey(ctx, privateData, privatePath, opts)
				if parseErr != nil {
					return nil, Candidate{}, parseErr
				}
				if !hotaisle.SupportedSSHKey(signer.PublicKey()) {
					return nil, Candidate{}, unsupportedKeyError(signer.PublicKey().Type())
				}
				return authenticateSingle(ctx, client, Candidate{
					Signer:      signer,
					Fingerprint: ssh.FingerprintSHA256(signer.PublicKey()),
					Source:      privatePath,
				})
			}
		}
		if agentErr != nil {
			return nil, Candidate{}, fmt.Errorf("%w: %w", ErrAgentUnavailable, agentErr)
		}
		return nil, Candidate{}, fmt.Errorf("%w: key %s (%s) is not loaded in ssh-agent", ErrNoKeys, opts.Identity, fp)
	}

	// Prefer a matching key already loaded in ssh-agent so encrypted keys do not
	// prompt for a passphrase when the agent already holds them.
	if fp, ok := peekKeyFileFingerprint(resolved, data); ok {
		if candidate, found := findAgentCandidate(ag, fp); found {
			return authenticateSingle(ctx, client, candidate)
		}
	}
	if opts.AgentOnly {
		if agentErr != nil {
			return nil, Candidate{}, fmt.Errorf("%w: %w", ErrAgentUnavailable, agentErr)
		}
		return nil, Candidate{}, fmt.Errorf("%w: key %s is not loaded in ssh-agent", ErrNoKeys, opts.Identity)
	}

	signer, err := parsePrivateKey(ctx, data, resolved, opts)
	if err != nil {
		return nil, Candidate{}, err
	}
	if !hotaisle.SupportedSSHKey(signer.PublicKey()) {
		return nil, Candidate{}, unsupportedKeyError(signer.PublicKey().Type())
	}
	return authenticateSingle(ctx, client, Candidate{
		Signer:      signer,
		Fingerprint: ssh.FingerprintSHA256(signer.PublicKey()),
		Source:      resolved,
	})
}

func authenticateAuto(
	ctx context.Context,
	client *hotaisle.Client,
	ag *agentSession,
	agentErr error,
	opts Options,
) (*hotaisle.Session, Candidate, error) {
	tried := make(map[string]struct{})
	var lastAuthErr error
	var signErrs []error
	unsupportedCount := 0

	if ag != nil {
		unsupportedCount += ag.unsupportedCount
		candidates := prioritizeCandidates(ag.candidates, opts.PreferredFingerprint)
		for _, candidate := range candidates {
			session, err := client.AuthenticateSSH(ctx, candidate.Signer)
			if err == nil {
				return session, candidate, nil
			}
			if stopRetrying(err) {
				return nil, Candidate{}, err
			}
			if hotaisle.IsStatus(err, http.StatusUnauthorized) {
				tried[candidate.Fingerprint] = struct{}{}
				lastAuthErr = err
				continue
			}
			signErrs = append(signErrs, fmt.Errorf("%s (%s): %w", candidate.Source, candidate.Fingerprint, err))
		}
	}

	var passphraseErr error
	if !opts.AgentOnly {
		files := collectDefaultIdentityFiles(opts.PreferredFingerprint)
		for _, path := range files {
			if fp, ok := peekPubFileFingerprint(path); ok {
				if _, already := tried[fp]; already {
					continue
				}
			}
			data, err := readBoundedFile(path)
			if err != nil {
				continue
			}
			if fp, ok := peekUnencryptedFingerprint(data); ok {
				if _, already := tried[fp]; already {
					continue
				}
			}
			signer, err := parsePrivateKey(ctx, data, path, opts)
			if err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					return nil, Candidate{}, err
				}
				if errors.Is(err, ErrPassphraseRequired) && passphraseErr == nil {
					passphraseErr = err
				}
				continue
			}
			pub := signer.PublicKey()
			if !hotaisle.SupportedSSHKey(pub) {
				unsupportedCount++
				continue
			}
			fp := ssh.FingerprintSHA256(pub)
			if _, already := tried[fp]; already {
				continue
			}
			candidate := Candidate{
				Signer:      signer,
				Fingerprint: fp,
				Source:      path,
			}
			session, err := client.AuthenticateSSH(ctx, candidate.Signer)
			if err == nil {
				return session, candidate, nil
			}
			if stopRetrying(err) {
				return nil, Candidate{}, err
			}
			if hotaisle.IsStatus(err, http.StatusUnauthorized) {
				tried[fp] = struct{}{}
				lastAuthErr = err
				continue
			}
			signErrs = append(signErrs, fmt.Errorf("%s (%s): %w", candidate.Source, candidate.Fingerprint, err))
		}
	}

	if lastAuthErr != nil {
		return nil, Candidate{}, fmt.Errorf(
			"%w: none of the %d tried SSH key(s) matched a registered Hot Aisle key: %w",
			ErrAuthRejected, len(tried), lastAuthErr,
		)
	}
	if len(signErrs) > 0 {
		return nil, Candidate{}, fmt.Errorf("%w: %w", ErrAuthRejected, errors.Join(signErrs...))
	}
	if passphraseErr != nil {
		return nil, Candidate{}, passphraseErr
	}
	if agentErr != nil {
		return nil, Candidate{}, fmt.Errorf("%w: %w", ErrAgentUnavailable, agentErr)
	}
	if unsupportedCount > 0 {
		return nil, Candidate{}, fmt.Errorf(
			"%w: found %d unsupported SSH key(s) (Hot Aisle accepts Ed25519, ECDSA P-256/P-384/P-521, and RSA 2048-8192 bit keys)",
			ErrNoKeys, unsupportedCount,
		)
	}
	if opts.AgentOnly {
		if strings.TrimSpace(os.Getenv("SSH_AUTH_SOCK")) == "" {
			return nil, Candidate{}, fmt.Errorf("%w: SSH_AUTH_SOCK is not set", ErrAgentUnavailable)
		}
		return nil, Candidate{}, fmt.Errorf("%w: ssh-agent has no loaded keys", ErrNoKeys)
	}
	return nil, Candidate{}, fmt.Errorf("%w: no usable keys found in ssh-agent or ~/.ssh", ErrNoKeys)
}

func authenticateSingle(
	ctx context.Context,
	client *hotaisle.Client,
	candidate Candidate,
) (*hotaisle.Session, Candidate, error) {
	session, err := client.AuthenticateSSH(ctx, candidate.Signer)
	if err != nil {
		if hotaisle.IsStatus(err, http.StatusUnauthorized) {
			return nil, Candidate{}, fmt.Errorf(
				"%w: key %s (%s) was rejected by Hot Aisle: %w",
				ErrAuthRejected, candidate.Source, candidate.Fingerprint, err,
			)
		}
		return nil, Candidate{}, err
	}
	return session, candidate, nil
}

func stopRetrying(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if _, ok := errors.AsType[*hotaisle.CompatibilityError](err); ok {
		return true
	}
	if apiErr, ok := errors.AsType[*hotaisle.Error](err); ok {
		return apiErr.StatusCode != http.StatusUnauthorized
	}
	if _, ok := errors.AsType[net.Error](err); ok {
		return true
	}
	return false
}

func findAgentCandidate(ag *agentSession, fingerprint string) (Candidate, bool) {
	if ag == nil || fingerprint == "" {
		return Candidate{}, false
	}
	for _, candidate := range ag.candidates {
		if candidate.Fingerprint == fingerprint {
			return candidate, true
		}
	}
	return Candidate{}, false
}

func prioritizeCandidates(candidates []Candidate, preferredFingerprint string) []Candidate {
	ordered := slices.Clone(candidates)
	if preferredFingerprint == "" || len(ordered) < 2 {
		return ordered
	}
	idx := slices.IndexFunc(ordered, func(c Candidate) bool {
		return c.Fingerprint == preferredFingerprint
	})
	if idx > 0 {
		preferred := ordered[idx]
		copy(ordered[1:idx+1], ordered[0:idx])
		ordered[0] = preferred
	}
	return ordered
}

func collectDefaultIdentityFiles(preferredFingerprint string) []string {
	var matching, others []string
	for _, raw := range defaultIdentityFiles {
		resolved, err := config.ResolvePath(raw)
		if err != nil {
			continue
		}
		info, err := os.Stat(resolved)
		if err != nil || info.IsDir() {
			continue
		}
		if preferredFingerprint != "" {
			if fp, ok := peekPubFileFingerprint(resolved); ok && fp == preferredFingerprint {
				matching = append(matching, resolved)
				continue
			}
		}
		others = append(others, resolved)
	}
	return append(matching, others...)
}

func readBoundedFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%s is a directory", path)
	}
	if info.Size() > maxKeyFileBytes {
		return nil, fmt.Errorf("file exceeds %d bytes", maxKeyFileBytes)
	}
	return os.ReadFile(path)
}

func parseAuthorizedPublicKey(data []byte) (ssh.PublicKey, bool) {
	if bytes.Contains(data, []byte("PRIVATE KEY")) {
		return nil, false
	}
	pubKey, _, _, _, err := ssh.ParseAuthorizedKey(bytes.TrimSpace(data))
	if err != nil {
		return nil, false
	}
	return pubKey, true
}

func peekPubFileFingerprint(privatePath string) (string, bool) {
	pubData, err := readBoundedFile(privatePath + ".pub")
	if err != nil {
		return "", false
	}
	pubKey, ok := parseAuthorizedPublicKey(pubData)
	if !ok {
		return "", false
	}
	return ssh.FingerprintSHA256(pubKey), true
}

func peekUnencryptedFingerprint(privateData []byte) (string, bool) {
	signer, err := ssh.ParsePrivateKey(privateData)
	if err != nil {
		return "", false
	}
	return ssh.FingerprintSHA256(signer.PublicKey()), true
}

func peekKeyFileFingerprint(privatePath string, privateData []byte) (string, bool) {
	if fp, ok := peekPubFileFingerprint(privatePath); ok {
		return fp, true
	}
	return peekUnencryptedFingerprint(privateData)
}

func parsePrivateKey(ctx context.Context, keyData []byte, keyPath string, opts Options) (ssh.Signer, error) {
	signer, err := ssh.ParsePrivateKey(keyData)
	if err == nil {
		return signer, nil
	}
	if _, ok := errors.AsType[*ssh.PassphraseMissingError](err); !ok {
		return nil, fmt.Errorf("parse SSH private key %s: %w", keyPath, err)
	}
	if !opts.Interactive || opts.PassphrasePrompt == nil {
		return nil, fmt.Errorf("%w for %s", ErrPassphraseRequired, keyPath)
	}
	passphrase, err := opts.PassphrasePrompt(ctx, keyPath)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, fmt.Errorf("read passphrase for %s: %w", keyPath, err)
	}
	defer clear(passphrase)
	signer, err = ssh.ParsePrivateKeyWithPassphrase(keyData, passphrase)
	if err != nil {
		return nil, fmt.Errorf("unlock SSH private key %s: %w", keyPath, err)
	}
	return signer, nil
}

func unsupportedKeyError(keyType string) error {
	return fmt.Errorf(
		"%w: %s (Hot Aisle accepts Ed25519, ECDSA P-256/P-384/P-521, and RSA 2048-8192 bit keys)",
		ErrUnsupportedKey, keyType,
	)
}
