package write

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/mod/semver"

	"github.com/galaxy-io/latchkey/datastore"
	"github.com/galaxy-io/latchkey/engine"
)

// Names as the schema checks them: a domain, and a kind's type after the dot.
var nameRE = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

type instanceTx struct {
	q Queries
	txState
}

var _ datastore.InstanceTx = (*instanceTx)(nil)

func (t *instanceTx) Changes() ([]datastore.Change, error) {
	out := make([]datastore.Change, 0, len(t.changes))
	for _, c := range t.changes {
		change := datastore.Change{Operation: c.op}
		var err error
		if change.Before, err = marshal(c.before); err != nil {
			return nil, err
		}
		if change.After, err = marshal(c.after); err != nil {
			return nil, err
		}
		out = append(out, change)
	}
	return out, nil
}

func (t *instanceTx) SetDomainOwners(ctx context.Context, owners map[string]engine.Subject) (err error) {
	defer func() { t.track(err) }()
	for _, name := range slices.Sorted(maps.Keys(owners)) {
		owner := owners[name]
		if err := checkDomainName(name); err != nil {
			return err
		}
		if err := checkSubject(owner); err != nil {
			return err
		}
		before, found, err := t.q.GetDomain(ctx, name)
		if err != nil {
			return err
		}
		if found && before.Owner == owner {
			continue
		}
		if err := t.q.UpsertDomainOwner(ctx, name, owner); err != nil {
			return err
		}
		var was any
		after := Domain{Name: name, Owner: owner}
		if found {
			was = domainAudit(before)
			after = before
			after.Owner = owner
		}
		t.record("domain.owner", was, domainAudit(after))
	}
	return nil
}

func (t *instanceTx) SetDomainDBRole(ctx context.Context, domain, role string) (err error) {
	defer func() { t.track(err) }()
	if strings.TrimSpace(role) != role {
		return fmt.Errorf("%w: database role %q", datastore.ErrInvalid, role)
	}
	before, found, err := t.q.GetDomain(ctx, domain)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%w: domain %q", datastore.ErrNotFound, domain)
	}
	if before.DBRole == role {
		return nil
	}
	if role != "" {
		other, taken, err := t.q.DomainWithDBRole(ctx, role)
		if err != nil {
			return err
		}
		if taken {
			return fmt.Errorf("%w: database role %q already purges for domain %q", datastore.ErrConflict, role, other)
		}
	}
	if err := t.q.SetDomainDBRole(ctx, domain, role); err != nil {
		return err
	}
	after := before
	after.DBRole = role
	t.record("domain.db_role", domainAudit(before), domainAudit(after))
	return nil
}

func domainAudit(d Domain) domainPayload {
	return domainPayload{
		Name: d.Name, Owner: subjectRef{Type: string(d.Owner.Type), ID: d.Owner.ID},
		DisplayName: d.DisplayName, LogoURL: d.LogoURL, DBRole: d.DBRole,
	}
}

func (t *instanceTx) RegisterDomain(ctx context.Context, d datastore.DomainSpec) (_ bool, _ string, err error) {
	defer func() { t.track(err) }()
	if err := checkDomainName(d.Name); err != nil {
		return false, "", err
	}
	version, err := canonicalVersion(d.Version)
	if err != nil {
		return false, "", err
	}
	if err := checkDisplayName("domain "+d.Name, d.DisplayName); err != nil {
		return false, "", err
	}
	if err := checkLogoURL(d.Name, d.LogoURL); err != nil {
		return false, "", err
	}
	dom, found, err := t.q.GetDomain(ctx, d.Name)
	if err != nil {
		return false, "", err
	}
	if !found {
		return false, "", fmt.Errorf("%w: domain %q has no owner", datastore.ErrNotFound, d.Name)
	}
	if dom.NewestVersion != "" && semver.Compare(version, dom.NewestVersion) < 0 {
		return false, dom.NewestVersion, nil
	}

	upserted, err := t.upsertKinds(ctx, d)
	if err != nil {
		return false, "", err
	}
	retired, err := t.retire(ctx, d)
	if err != nil {
		return false, "", err
	}
	displayed, err := t.setDomainDisplay(ctx, dom, d)
	if err != nil {
		return false, "", err
	}
	// The version decides nothing, so a newer one is stored without a change.
	if dom.NewestVersion == "" || semver.Compare(version, dom.NewestVersion) > 0 {
		if err := t.q.SetDomainVersion(ctx, d.Name, version); err != nil {
			return false, "", err
		}
		dom.NewestVersion = version
	}
	return upserted || retired || displayed, dom.NewestVersion, nil
}

// setDomainDisplay stores a pushed display name and logo. A field the push
// leaves empty keeps the stored one.
func (t *instanceTx) setDomainDisplay(ctx context.Context, dom Domain, d datastore.DomainSpec) (bool, error) {
	next := dom
	next.DisplayName = cmp.Or(d.DisplayName, dom.DisplayName)
	next.LogoURL = cmp.Or(d.LogoURL, dom.LogoURL)
	if next.DisplayName == dom.DisplayName && next.LogoURL == dom.LogoURL {
		return false, nil
	}
	if err := t.q.SetDomainDisplay(ctx, d.Name, next.DisplayName, next.LogoURL); err != nil {
		return false, err
	}
	t.record("domain.display", domainAudit(dom), domainAudit(next))
	return true, nil
}

// upsertKinds adds new kinds and new actions, parents before children.
// Pushes are additive: a kind or action missing from a push stays until a
// push retires it.
func (t *instanceTx) upsertKinds(ctx context.Context, d datastore.DomainSpec) (bool, error) {
	pushed := make(map[string]engine.Kind, len(d.Kinds))
	for _, k := range d.Kinds {
		if err := checkKind(d.Name, k); err != nil {
			return false, err
		}
		if err := checkNotRetired(d, k); err != nil {
			return false, err
		}
		if _, dup := pushed[k.Name]; dup {
			return false, fmt.Errorf("%w: kind %q is pushed twice", datastore.ErrInvalid, k.Name)
		}
		pushed[k.Name] = k
	}
	order, err := t.parentsFirst(ctx, pushed)
	if err != nil {
		return false, err
	}
	changed := false
	for _, name := range order {
		k := pushed[name]
		before, found, err := t.q.GetKind(ctx, name)
		if err != nil {
			return false, err
		}
		next := k
		next.Retired = before.Retired
		if next.DisplayName == "" {
			next.DisplayName = before.DisplayName
		}
		next.Actions = actions(append(slices.Clone(before.Actions), k.Actions...))
		if found && sameKind(before, next) {
			continue
		}
		if found && before.ResourceScoped && !next.ResourceScoped {
			bound, err := t.q.KindHasBindings(ctx, name)
			if err != nil {
				return false, err
			}
			if bound {
				return false, fmt.Errorf("%w: kind %s has resource bindings", datastore.ErrInUse, name)
			}
		}
		if err := t.q.UpsertKind(ctx, d.Name, next); err != nil {
			return false, err
		}
		var was any
		if found {
			was = kindAudit(before)
		}
		t.record("kind.upsert", was, kindAudit(next))
		changed = true
	}
	return changed, nil
}

// parentsFirst orders pushed kinds so each parent is written before its
// children. A parent must be in the push or already stored, and the parent
// links must not loop.
func (t *instanceTx) parentsFirst(ctx context.Context, pushed map[string]engine.Kind) ([]string, error) {
	parentOf := func(name string) (string, bool, error) {
		if k, ok := pushed[name]; ok {
			return k.ParentKind, true, nil
		}
		k, found, err := t.q.GetKind(ctx, name)
		return k.ParentKind, found, err
	}
	depth := map[string]int{}
	for _, name := range slices.Sorted(maps.Keys(pushed)) {
		seen := map[string]bool{name: true}
		n := 0
		for parent := pushed[name].ParentKind; parent != ""; n++ {
			if seen[parent] {
				return nil, fmt.Errorf("%w: kind %s has a parent loop", datastore.ErrInvalid, name)
			}
			seen[parent] = true
			next, found, err := parentOf(parent)
			if err != nil {
				return nil, err
			}
			if !found {
				return nil, fmt.Errorf("%w: kind %s has unknown parent %s", datastore.ErrInvalid, name, parent)
			}
			parent = next
		}
		depth[name] = n
	}
	order := slices.Sorted(maps.Keys(pushed))
	slices.SortStableFunc(order, func(a, b string) int { return cmp.Compare(depth[a], depth[b]) })
	return order, nil
}

// retire applies a push's retired actions and kinds, refusing an action a
// custom role names exactly, or a kind a role or binding names. A binding
// whose role no longer grants anything on the kind is left to deny.
// Retiring a kind of the domain that was never stored changes nothing, so a
// product that once retired a kind still registers on a fresh install.
func (t *instanceTx) retire(ctx context.Context, d datastore.DomainSpec) (bool, error) {
	changed := false
	for _, name := range slices.Sorted(maps.Keys(d.RetiredActions)) {
		before, found, err := t.kindOf(ctx, d.Name, name)
		if err != nil {
			return false, err
		}
		if !found {
			continue
		}
		next := before
		next.Actions = slices.DeleteFunc(slices.Clone(before.Actions), func(a engine.Action) bool {
			return slices.Contains(d.RetiredActions[name], a)
		})
		if len(next.Actions) == len(before.Actions) {
			continue
		}
		if len(next.Actions) == 0 {
			return false, fmt.Errorf("%w: retiring every action of %s; retire the kind instead", datastore.ErrInvalid, name)
		}
		for _, a := range before.Actions {
			if slices.Contains(next.Actions, a) {
				continue
			}
			inUse, err := t.q.ActionInUse(ctx, name, a)
			if err != nil {
				return false, err
			}
			if inUse {
				return false, fmt.Errorf("%w: %s on %s is in a custom role", datastore.ErrInUse, a, name)
			}
		}
		if err := t.q.UpsertKind(ctx, d.Name, next); err != nil {
			return false, err
		}
		t.record("kind.upsert", kindAudit(before), kindAudit(next))
		changed = true
	}
	for _, name := range d.RetiredKinds {
		before, found, err := t.kindOf(ctx, d.Name, name)
		if err != nil {
			return false, err
		}
		if !found || before.Retired {
			continue
		}
		inUse, err := t.q.KindInUse(ctx, name)
		if err != nil {
			return false, err
		}
		if inUse {
			return false, fmt.Errorf("%w: kind %s has bindings or roles", datastore.ErrInUse, name)
		}
		if err := t.setRetired(ctx, before, true); err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

func (t *instanceTx) RetireKind(ctx context.Context, kind string) (err error) {
	defer func() { t.track(err) }()
	return t.setRetiredByName(ctx, kind, true)
}

func (t *instanceTx) RestoreKind(ctx context.Context, kind string) (err error) {
	defer func() { t.track(err) }()
	return t.setRetiredByName(ctx, kind, false)
}

func (t *instanceTx) setRetiredByName(ctx context.Context, kind string, retired bool) error {
	before, found, err := t.q.GetKind(ctx, kind)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%w: kind %q", datastore.ErrNotFound, kind)
	}
	if before.Retired == retired {
		return nil
	}
	return t.setRetired(ctx, before, retired)
}

func (t *instanceTx) setRetired(ctx context.Context, before engine.Kind, retired bool) error {
	if err := t.q.SetKindRetired(ctx, before.Name, retired); err != nil {
		return err
	}
	after := before
	after.Retired = retired
	t.record("kind.upsert", kindAudit(before), kindAudit(after))
	return nil
}

// kindOf finds a kind of domain by name. A name that is not
// <domain>.<type> is invalid. A valid name never stored is not found.
func (t *instanceTx) kindOf(ctx context.Context, domain, name string) (engine.Kind, bool, error) {
	typ, ok := strings.CutPrefix(name, domain+".")
	if !ok || !nameRE.MatchString(typ) {
		return engine.Kind{}, false, fmt.Errorf("%w: kind %q is not in domain %q", datastore.ErrInvalid, name, domain)
	}
	return t.q.GetKind(ctx, name)
}

func checkDomainName(name string) error {
	if !nameRE.MatchString(name) || name == "latchkey" {
		return fmt.Errorf("%w: domain name %q", datastore.ErrInvalid, name)
	}
	return nil
}

// checkKind checks one pushed kind on its own: its name, its actions, and
// that a child kind, controlled through its parent, is not resource scoped.
func checkKind(domain string, k engine.Kind) error {
	typ, ok := strings.CutPrefix(k.Name, domain+".")
	if !ok || !nameRE.MatchString(typ) {
		return fmt.Errorf("%w: kind %q is not %s.<type>", datastore.ErrInvalid, k.Name, domain)
	}
	if len(k.Actions) == 0 {
		return fmt.Errorf("%w: kind %q has no actions", datastore.ErrInvalid, k.Name)
	}
	if err := checkDisplayName("kind "+k.Name, k.DisplayName); err != nil {
		return err
	}
	for _, a := range k.Actions {
		if !a.Valid() {
			return fmt.Errorf("%w: kind %q action %q", datastore.ErrInvalid, k.Name, a)
		}
	}
	if k.ParentKind != "" {
		if k.ParentKind == k.Name || !strings.HasPrefix(k.ParentKind, domain+".") {
			return fmt.Errorf("%w: kind %q parent %q", datastore.ErrInvalid, k.Name, k.ParentKind)
		}
		if k.ResourceScoped {
			return fmt.Errorf("%w: child kind %q cannot be resource scoped", datastore.ErrInvalid, k.Name)
		}
	}
	return nil
}

// checkNotRetired refuses a pushed kind the same push retires, or one of
// whose actions it retires: applying both would change rows only to change
// them back.
func checkNotRetired(d datastore.DomainSpec, k engine.Kind) error {
	if slices.Contains(d.RetiredKinds, k.Name) {
		return fmt.Errorf("%w: kind %q is both pushed and retired", datastore.ErrInvalid, k.Name)
	}
	retired := d.RetiredActions[k.Name]
	if slices.ContainsFunc(k.Actions, func(a engine.Action) bool { return slices.Contains(retired, a) }) {
		return fmt.Errorf("%w: kind %q both pushes and retires an action", datastore.ErrInvalid, k.Name)
	}
	return nil
}

// canonicalVersion accepts semver with or without the leading v.
func canonicalVersion(v string) (string, error) {
	withV := v
	if !strings.HasPrefix(withV, "v") {
		withV = "v" + withV
	}
	if !semver.IsValid(withV) {
		return "", fmt.Errorf("%w: version %q is not semver", datastore.ErrInvalid, v)
	}
	return semver.Canonical(withV), nil
}

// actions sorts a kind's actions and drops duplicates.
func actions(as []engine.Action) []engine.Action {
	slices.Sort(as)
	return slices.Compact(as)
}

func sameKind(a, b engine.Kind) bool {
	return slices.Equal(actions(slices.Clone(a.Actions)), b.Actions) &&
		a.AdminOnly == b.AdminOnly && a.ResourceScoped == b.ResourceScoped && a.ParentKind == b.ParentKind &&
		a.DisplayName == b.DisplayName
}
