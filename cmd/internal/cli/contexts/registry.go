// Package contexts manages the CLI's named targets: which Latchkey server
// and tenant a command works against, kept apart from the credentials.
package contexts

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"gopkg.in/yaml.v3"

	"github.com/galaxy-io/latchkey/cmd/internal/cli/lockfile"
)

var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ErrNoContext means no context is selected yet. Logging in makes one.
var ErrNoContext = errors.New("no context is selected, so run latchkey auth login --server URL")

// Target holds the non-secret settings for one Latchkey server. AuthProfile
// is a credential-store key, never a token.
type Target struct {
	Server string `yaml:"server"`
	// Tenant is the tenant tenant-scoped commands act on. Operators, who
	// belong to none, leave it empty.
	Tenant      string `yaml:"tenant,omitempty"`
	AuthProfile string `yaml:"auth_profile,omitempty"`
}

// NamedTarget associates a target with its context name and selection state.
type NamedTarget struct {
	Name    string
	Current bool
	Target  Target
}

// Document is the persisted, secret-free context registry.
type Document struct {
	Current  string            `yaml:"current"`
	Contexts map[string]Target `yaml:"contexts"`
}

// Store atomically persists a context registry.
type Store struct {
	Path string
}

// Registry resolves and changes contexts.
type Registry struct {
	store Store
}

// NewRegistry constructs a registry over store.
func NewRegistry(store Store) *Registry {
	return &Registry{store: store}
}

// List returns all configured contexts sorted by name.
func (r *Registry) List() ([]NamedTarget, error) {
	doc, err := r.load()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(doc.Contexts))
	for name := range doc.Contexts {
		names = append(names, name)
	}
	sort.Strings(names)
	result := make([]NamedTarget, 0, len(names))
	for _, name := range names {
		result = append(result, NamedTarget{Name: name, Current: name == doc.Current, Target: doc.Contexts[name]})
	}
	return result, nil
}

// Resolve returns an explicit context, or the persisted active context when
// name is empty. With neither, it returns ErrNoContext.
func (r *Registry) Resolve(name string) (NamedTarget, error) {
	doc, err := r.load()
	if err != nil {
		return NamedTarget{}, err
	}
	if name == "" {
		name = doc.Current
	}
	if name == "" {
		return NamedTarget{}, ErrNoContext
	}
	target, ok := doc.Contexts[name]
	if !ok {
		return NamedTarget{}, fmt.Errorf("context %q does not exist", name)
	}
	return NamedTarget{Name: name, Current: name == doc.Current, Target: target}, nil
}

// Set validates and upserts a context without changing the selection.
func (r *Registry) Set(name string, target Target) error {
	if err := validate(name, target); err != nil {
		return err
	}
	unlock, err := lockfile.Lock(r.store.Path)
	if err != nil {
		return err
	}
	defer unlock()
	doc, err := r.load()
	if err != nil {
		return err
	}
	doc.Contexts[name] = target
	return r.store.Write(doc)
}

// SetAndUse validates and persists a context and its selection in one file
// replacement, avoiding a context that was added but not selected.
func (r *Registry) SetAndUse(name string, target Target) (NamedTarget, error) {
	if err := validate(name, target); err != nil {
		return NamedTarget{}, err
	}
	unlock, err := lockfile.Lock(r.store.Path)
	if err != nil {
		return NamedTarget{}, err
	}
	defer unlock()
	doc, err := r.load()
	if err != nil {
		return NamedTarget{}, err
	}
	doc.Contexts[name] = target
	doc.Current = name
	if err := r.store.Write(doc); err != nil {
		return NamedTarget{}, err
	}
	return NamedTarget{Name: name, Current: true, Target: target}, nil
}

// Rename moves a context to a new name, carrying the current selection
// with it.
func (r *Registry) Rename(oldName, newName string) error {
	unlock, err := lockfile.Lock(r.store.Path)
	if err != nil {
		return err
	}
	defer unlock()
	doc, err := r.load()
	if err != nil {
		return err
	}
	target, ok := doc.Contexts[oldName]
	if !ok {
		return fmt.Errorf("context %q does not exist", oldName)
	}
	if _, exists := doc.Contexts[newName]; exists {
		return fmt.Errorf("context %q already exists", newName)
	}
	if err := validate(newName, target); err != nil {
		return err
	}
	delete(doc.Contexts, oldName)
	doc.Contexts[newName] = target
	if doc.Current == oldName {
		doc.Current = newName
	}
	return r.store.Write(doc)
}

// Delete removes a context. The current selection cannot be deleted.
func (r *Registry) Delete(name string) error {
	unlock, err := lockfile.Lock(r.store.Path)
	if err != nil {
		return err
	}
	defer unlock()
	doc, err := r.load()
	if err != nil {
		return err
	}
	if _, ok := doc.Contexts[name]; !ok {
		return fmt.Errorf("context %q does not exist", name)
	}
	if doc.Current == name {
		return fmt.Errorf("context %q is the current context, so switch away from it first", name)
	}
	delete(doc.Contexts, name)
	return r.store.Write(doc)
}

// Use persists name as the active context.
func (r *Registry) Use(name string) (NamedTarget, error) {
	unlock, err := lockfile.Lock(r.store.Path)
	if err != nil {
		return NamedTarget{}, err
	}
	defer unlock()
	doc, err := r.load()
	if err != nil {
		return NamedTarget{}, err
	}
	target, ok := doc.Contexts[name]
	if !ok {
		return NamedTarget{}, fmt.Errorf("context %q does not exist", name)
	}
	doc.Current = name
	if err := r.store.Write(doc); err != nil {
		return NamedTarget{}, err
	}
	return NamedTarget{Name: name, Current: true, Target: target}, nil
}

func (r *Registry) load() (Document, error) {
	doc, err := r.store.Load()
	if err != nil {
		return Document{}, err
	}
	if doc.Contexts == nil {
		doc.Contexts = map[string]Target{}
	}
	for name, target := range doc.Contexts {
		if err := validate(name, target); err != nil {
			return Document{}, err
		}
	}
	if _, exists := doc.Contexts[doc.Current]; doc.Current != "" && !exists {
		return Document{}, fmt.Errorf("current context %q does not exist", doc.Current)
	}
	return doc, nil
}

// Load reads the context document. A missing file is an empty registry
// rather than an error.
func (s Store) Load() (Document, error) {
	doc := Document{Contexts: map[string]Target{}}
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return doc, nil
	}
	if err != nil {
		return Document{}, fmt.Errorf("read contexts: %w", err)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&doc); err != nil {
		return Document{}, fmt.Errorf("parse %s: %w", s.Path, err)
	}
	// A second document would be dropped by the next write. An empty one
	// after a trailing separator holds nothing to lose.
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) && (err != nil || extra != nil) {
		return Document{}, fmt.Errorf("parse %s: it must hold one document", s.Path)
	}
	return doc, nil
}

// Write atomically replaces the context document with owner-only permissions.
func (s Store) Write(doc Document) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return fmt.Errorf("create contexts directory: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.Path), ".contexts-*.yaml")
	if err != nil {
		return fmt.Errorf("create temporary contexts: %w", err)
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
		return fmt.Errorf("encode contexts: %w", err)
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
		return fmt.Errorf("replace contexts: %w", err)
	}
	committed = true
	return nil
}

func validate(name string, target Target) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("context name %q must match %s", name, namePattern)
	}
	if err := ValidateServer(target.Server); err != nil {
		return fmt.Errorf("context %q: %w", name, err)
	}
	return nil
}

// ValidateServer reports whether server is an absolute HTTP(S) URL.
func ValidateServer(server string) error {
	parsed, err := url.ParseRequestURI(server)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return errors.New("--server must be an absolute HTTP(S) URL")
	}
	return nil
}
