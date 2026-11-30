package auth

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func testStore(t *testing.T) Store {
	t.Helper()
	return Store{Path: filepath.Join(t.TempDir(), "latchkey", "credentials.yaml")}
}

func TestStoreMissingFileIsEmpty(t *testing.T) {
	doc, err := testStore(t).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Profiles) != 0 {
		t.Fatalf("got %d profiles, want none", len(doc.Profiles))
	}
}

func TestStoreRoundTrip(t *testing.T) {
	store := testStore(t)
	if err := store.Put("prod", Profile{Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get("prod")
	if err != nil || got.Token != "tok" {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	info, err := os.Stat(store.Path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("credentials file mode %o, want 600", perm)
	}
}

func TestStorePutValidates(t *testing.T) {
	store := testStore(t)
	if err := store.Put("", Profile{Token: "tok"}); !errors.Is(err, ErrProfileInvalid) {
		t.Fatalf("Put with no name = %v, want ErrProfileInvalid", err)
	}
	if err := store.Put("prod", Profile{}); !errors.Is(err, ErrProfileInvalid) {
		t.Fatalf("Put with no token = %v, want ErrProfileInvalid", err)
	}
}

func TestStoreGetUnknownProfile(t *testing.T) {
	if _, err := testStore(t).Get("nope"); !errors.Is(err, ErrProfileNotFound) {
		t.Fatalf("Get = %v, want ErrProfileNotFound", err)
	}
}

func TestStoreDelete(t *testing.T) {
	store := testStore(t)
	if err := store.Put("prod", Profile{Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete("prod"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get("prod"); !errors.Is(err, ErrProfileNotFound) {
		t.Fatalf("Get after Delete = %v, want ErrProfileNotFound", err)
	}
	if err := store.Delete("prod"); err != nil {
		t.Fatalf("deleting an absent profile: %v", err)
	}
}

func TestStoreCorruptFile(t *testing.T) {
	store := testStore(t)
	if err := os.MkdirAll(filepath.Dir(store.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.Path, []byte("profiles: [oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get("prod"); !errors.Is(err, ErrCredentialsCorrupt) {
		t.Fatalf("Get = %v, want ErrCredentialsCorrupt", err)
	}
	if err := os.WriteFile(store.Path, []byte("profiles: {}\n---\nprofiles: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get("prod"); !errors.Is(err, ErrCredentialsCorrupt) {
		t.Fatalf("Get of two documents = %v, want ErrCredentialsCorrupt", err)
	}
	if err := os.WriteFile(store.Path, []byte("profiles: {}\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get("prod"); !errors.Is(err, ErrProfileNotFound) {
		t.Fatalf("Get with a trailing separator = %v, want ErrProfileNotFound", err)
	}
}

func jwt(payload string) string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"none"}`)) + "." + enc([]byte(payload)) + ".sig"
}

func TestExpiry(t *testing.T) {
	at, ok := Expiry(jwt(`{"sub":"alice","exp":1795600000}`))
	if !ok || !at.Equal(time.Unix(1795600000, 0)) {
		t.Fatalf("Expiry = %v, %v", at, ok)
	}
	for name, token := range map[string]string{
		"an opaque token": "opaque-token",
		"no exp claim":    jwt(`{"sub":"alice"}`),
		"a bad payload":   "a.%%%.c",
		"a non-JSON body": jwt("not json"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, ok := Expiry(token); ok {
				t.Fatalf("Expiry(%q) reported an expiry", token)
			}
		})
	}
}

// Logins and logouts that overlap, each from its own process, all take
// effect: no write puts back or drops what another changed.
func TestStoreWritesAtOnceLoseNothing(t *testing.T) {
	s := testStore(t)
	const writers = 24
	at := func(prefix string, write func(Store, string) error) {
		t.Helper()
		var wg sync.WaitGroup
		errs := make([]error, writers)
		for i := range writers {
			wg.Go(func() { errs[i] = write(Store{Path: s.Path}, fmt.Sprintf("%s-%d", prefix, i)) })
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	put := func(s Store, name string) error { return s.Put(name, Profile{Token: "token"}) }
	at("old", put)
	var wg sync.WaitGroup
	wg.Go(func() { at("new", put) })
	wg.Go(func() { at("old", Store.Delete) })
	wg.Wait()
	doc, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	for i := range writers {
		if _, ok := doc.Profiles[fmt.Sprintf("new-%d", i)]; !ok || len(doc.Profiles) != writers {
			t.Fatalf("after %d puts and %d deletes at once the store holds %d profiles, new-%d among them: %v", writers, writers, len(doc.Profiles), i, ok)
		}
	}
}
