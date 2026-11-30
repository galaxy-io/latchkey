// Package auth stores the bearer tokens the CLI sends to Latchkey, one per
// profile, apart from the contexts that name them.
package auth

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/galaxy-io/latchkey/cmd/internal/cli/lockfile"
)

// Sentinel errors separate "no credentials" from a damaged store, so the
// CLI never tells a user to log in when logging in would not help.
// Producers wrap them with %w and callers match with errors.Is.
var (
	// ErrProfileNotFound: no stored profile under that name. Login fixes it.
	ErrProfileNotFound = errors.New("no stored credentials")
	// ErrProfileInvalid: a profile lacks a name or a token.
	ErrProfileInvalid = errors.New("credentials are incomplete")
	// ErrCredentialsCorrupt: the credentials file exists but does not parse.
	ErrCredentialsCorrupt = errors.New("credentials file is damaged")
)

// Profile holds one stored bearer token.
type Profile struct {
	Token string `yaml:"token"`
}

// Document is the persisted credential file, keyed by auth profile name.
// Context registries reference profiles by name and never hold secrets.
type Document struct {
	Profiles map[string]Profile `yaml:"profiles"`
}

// Store atomically persists credentials with owner-only permissions.
type Store struct {
	Path string
}

// Get returns a stored profile.
func (s Store) Get(name string) (Profile, error) {
	doc, err := s.Load()
	if err != nil {
		return Profile{}, err
	}
	profile, ok := doc.Profiles[name]
	if !ok {
		return Profile{}, fmt.Errorf("%w for %s", ErrProfileNotFound, name)
	}
	return profile, nil
}

// Put validates and stores a profile, replacing any previous token under
// the same name.
func (s Store) Put(name string, profile Profile) error {
	if name == "" {
		return fmt.Errorf("%w: name is required", ErrProfileInvalid)
	}
	if profile.Token == "" {
		return fmt.Errorf("%w: %s needs a token", ErrProfileInvalid, name)
	}
	unlock, err := lockfile.Lock(s.Path)
	if err != nil {
		return err
	}
	defer unlock()
	doc, err := s.Load()
	if err != nil {
		return err
	}
	doc.Profiles[name] = profile
	return s.Write(doc)
}

// Delete removes a profile. Deleting an absent profile is not an error.
func (s Store) Delete(name string) error {
	unlock, err := lockfile.Lock(s.Path)
	if err != nil {
		return err
	}
	defer unlock()
	doc, err := s.Load()
	if err != nil {
		return err
	}
	if _, ok := doc.Profiles[name]; !ok {
		return nil
	}
	delete(doc.Profiles, name)
	return s.Write(doc)
}

// Load reads the credential document. A missing file is an empty store
// rather than an error.
func (s Store) Load() (Document, error) {
	doc := Document{Profiles: map[string]Profile{}}
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return doc, nil
	}
	if err != nil {
		return Document{}, fmt.Errorf("read credentials: %w", err)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&doc); err != nil {
		return Document{}, fmt.Errorf("%w: %s: %w", ErrCredentialsCorrupt, s.Path, err)
	}
	// A second document would be dropped by the next write. An empty one
	// after a trailing separator holds nothing to lose.
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) && (err != nil || extra != nil) {
		return Document{}, fmt.Errorf("%w: %s must hold one document", ErrCredentialsCorrupt, s.Path)
	}
	if doc.Profiles == nil {
		doc.Profiles = map[string]Profile{}
	}
	return doc, nil
}

// Write atomically replaces the credential document with owner-only
// permissions.
func (s Store) Write(doc Document) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return fmt.Errorf("create credentials directory: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.Path), ".credentials-*.yaml")
	if err != nil {
		return fmt.Errorf("create temporary credentials: %w", err)
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		_ = tmp.Close()
		if !committed {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	encoder := yaml.NewEncoder(tmp)
	encoder.SetIndent(2)
	if err := encoder.Encode(doc); err != nil {
		return fmt.Errorf("encode credentials: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.Path); err != nil {
		return fmt.Errorf("replace credentials: %w", err)
	}
	committed = true
	return nil
}

// Expiry reads the exp claim of a JWT without verifying the token, for
// display only. It reports false for a token that is not a JWT or has no
// expiry.
func Expiry(token string) (time.Time, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}, false
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Exp == 0 {
		return time.Time{}, false
	}
	return time.Unix(claims.Exp, 0), true
}
