package sshtargets

// CRUD and validation. The credential is sealed here, before a Target reaches
// the SQL layer; no function in this file returns the plaintext.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"golang.org/x/crypto/ssh"
)

// List returns every target, ordered by name.
func (s *Service) List(ctx context.Context) ([]View, error) {
	rows, err := s.repo.list(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]View, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.View())
	}
	return out, nil
}

// Get returns one public view; the credential never leaves the service.
func (s *Service) Get(ctx context.Context, id string) (View, error) {
	t, err := s.repo.get(ctx, id)
	if err != nil {
		return View{}, err
	}
	return t.View(), nil
}

func (s *Service) mustGet(ctx context.Context, id string) (Target, error) {
	if strings.TrimSpace(id) == "" {
		return Target{}, ErrNotFound
	}
	return s.repo.get(ctx, id)
}

// Create validates, seals and stores a target. The id is generated before the
// credential so the AEAD associated data can bind ciphertext to the row.
func (s *Service) Create(ctx context.Context, in Input, actor string) (View, error) {
	in, err := Validate(in, true)
	if err != nil {
		return View{}, err
	}
	if err := validateSecret(in.AuthType, in.Secret); err != nil {
		return View{}, err
	}
	if in.ProxyJump != "" {
		if err := s.checkJump(ctx, "", in.ProxyJump); err != nil {
			return View{}, err
		}
	}
	if err := s.keyGuard(ctx); err != nil {
		return View{}, err
	}
	id, err := randomID()
	if err != nil {
		return View{}, fmt.Errorf("create ssh target id: %w", err)
	}
	sealed, err := s.cipher.seal(in.Secret, id)
	if err != nil {
		return View{}, err
	}
	t, err := s.repo.create(ctx, Target{
		ID: id, Name: in.Name, Host: in.Host, Port: in.Port, User: in.User,
		AuthType: in.AuthType, SecretCipher: sealed, KnownHosts: in.KnownHosts,
		ProxyJump: in.ProxyJump, CreatedBy: actor,
	})
	if err != nil {
		return View{}, err
	}
	return t.View(), nil
}

// Update replaces the editable fields. An empty Secret keeps the stored one;
// changing auth_type without a new secret is refused rather than reusing a
// password as a key (or the reverse).
func (s *Service) Update(ctx context.Context, id string, in Input) (View, error) {
	current, err := s.mustGet(ctx, id)
	if err != nil {
		return View{}, err
	}
	in, err = Validate(in, false)
	if err != nil {
		return View{}, err
	}
	if in.ProxyJump == id {
		return View{}, fieldErr("proxy_jump", "a target cannot jump through itself")
	}
	if err := s.checkJump(ctx, id, in.ProxyJump); err != nil {
		return View{}, err
	}
	sealed := current.SecretCipher
	if in.Secret != "" {
		if err := validateSecret(in.AuthType, in.Secret); err != nil {
			return View{}, err
		}
		if err := s.keyGuard(ctx); err != nil {
			return View{}, err
		}
		sealed, err = s.cipher.seal(in.Secret, id)
		if err != nil {
			return View{}, err
		}
	} else if in.AuthType != current.AuthType {
		return View{}, fieldErr("secret", "is required when auth_type changes")
	}
	known := in.KnownHosts
	moved := in.Host != current.Host || in.Port != current.Port
	if moved && known == current.KnownHosts {
		// The old key belongs to the old address. A client that echoes the
		// previous known_hosts while moving the target must not pin it.
		known = ""
	}
	if !moved && known == "" {
		// An edit that does not move the host keeps the confirmed key.
		known = current.KnownHosts
	}
	updated, err := s.repo.update(ctx, Target{
		ID: id, Name: in.Name, Host: in.Host, Port: in.Port, User: in.User,
		AuthType: in.AuthType, SecretCipher: sealed, KnownHosts: known,
		ProxyJump: in.ProxyJump, CreatedBy: current.CreatedBy,
	})
	if err != nil {
		return View{}, err
	}
	return updated.View(), nil
}

// Delete removes the row and closes every live session to it first.
func (s *Service) Delete(ctx context.Context, id string) error {
	if err := s.repo.delete(ctx, id); err != nil {
		return err
	}
	s.closeTarget(id, "target_deleted")
	return nil
}

func (s *Service) checkJump(ctx context.Context, self, jump string) error {
	seen := map[string]bool{self: true}
	for jump != "" {
		t, err := s.repo.get(ctx, jump)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return fieldErr("proxy_jump", "does not name an existing target")
			}
			return err
		}
		if seen[t.ID] {
			return fieldErr("proxy_jump", "would create a jump cycle")
		}
		seen[t.ID] = true
		jump = t.ProxyJump
	}
	return nil
}

// Probe dials the target and returns the host key fingerprint without storing
// it. It works through a jump target whose own key is already confirmed.
func (s *Service) Probe(ctx context.Context, id string) (ProbeResult, error) {
	t, err := s.mustGet(ctx, id)
	if err != nil {
		return ProbeResult{}, err
	}
	key, err := s.probeHostKey(ctx, t, 0, map[string]bool{})
	if err != nil {
		return ProbeResult{}, err
	}
	line := knownHostsLine(t.Host, t.Port, key)
	fp, _ := fingerprintOf(line)
	return ProbeResult{
		Host: t.Host, Port: t.Port, Fingerprint: fp,
		KnownHostsLine: line, AlreadyConfirmed: t.KnownHosts != "",
	}, nil
}

// ConfirmHostKey re-probes and stores only when the fingerprint the operator
// accepted is the one the host presents now.
func (s *Service) ConfirmHostKey(ctx context.Context, id, fingerprint string) (ProbeResult, error) {
	if strings.TrimSpace(fingerprint) == "" {
		return ProbeResult{}, fieldErr("fingerprint", "is required")
	}
	t, err := s.mustGet(ctx, id)
	if err != nil {
		return ProbeResult{}, err
	}
	key, err := s.probeHostKey(ctx, t, 0, map[string]bool{})
	if err != nil {
		return ProbeResult{}, err
	}
	fp := ssh.FingerprintSHA256(key)
	if fp != strings.TrimSpace(fingerprint) {
		return ProbeResult{}, fmt.Errorf("%w: presented %s, expected %s",
			ErrHostKeyMismatch, fp, fingerprint)
	}
	t.KnownHosts = knownHostsLine(t.Host, t.Port, key)
	if _, err := s.repo.update(ctx, t); err != nil {
		return ProbeResult{}, err
	}
	return ProbeResult{Host: t.Host, Port: t.Port, Fingerprint: fp,
		KnownHostsLine: t.KnownHosts, AlreadyConfirmed: true}, nil
}

// keyGuard refuses to generate a key when rows already hold ciphertext. The
// first target creates the key; after that a missing file is data loss, not a
// fresh start.
func (s *Service) keyGuard(ctx context.Context) error {
	if _, err := os.Stat(s.cipher.path); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("stat ssh target key: %w", err)
	}
	n, err := s.repo.countSecrets(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		return ErrKeyMissing
	}
	return nil
}

func validateSecret(kind AuthType, secret string) error {
	if secret == "" {
		return fieldErr("secret", "is required")
	}
	if len(secret) > MaxSecretBytes {
		return fieldErr("secret", "is larger than 64 KiB")
	}
	if kind == AuthKey {
		if _, err := ssh.ParsePrivateKey([]byte(secret)); err != nil {
			if strings.Contains(err.Error(), "encrypted") {
				return fieldErr("private_key", "is passphrase-protected; remove the passphrase or use a password target")
			}
			return fieldErr("private_key", "is not a usable private key")
		}
	}
	return nil
}

func randomID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "ssh_" + hex.EncodeToString(raw[:]), nil
}
