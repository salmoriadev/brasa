package files

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/salmoriadev/brasa/internal/store"
	"github.com/salmoriadev/brasa/internal/store/storetest"
)

func open(t *testing.T, dir string) *Profiles {
	t.Helper()
	p, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	})
	return p
}

func TestContract(t *testing.T) {
	storetest.TestProfiles(t, func(t *testing.T) storetest.ProfilesEnv {
		dir := filepath.Join(t.TempDir(), "new", "profiles")
		return storetest.ProfilesEnv{
			Profiles: open(t, dir),
			Damage: func(id store.ProfileID) {
				if err := os.WriteFile(filepath.Join(dir, string(id[:2]), string(id)), []byte("ab"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		}
	})
}

func TestPutLeavesOneFile(t *testing.T) {
	dir := t.TempDir()
	p := open(t, dir)
	var id store.ProfileID
	for range 3 {
		var err error
		if id, err = p.Put(context.Background(), []byte("profile")); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, string(id[:2])))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != string(id) {
		t.Fatalf("got %v, want only %s", entries, id)
	}
	// Another process, or the same one after a restart.
	if _, err := open(t, dir).Get(context.Background(), id); err != nil {
		t.Fatal(err)
	}
}

// A failed write reports the error and leaves neither a profile nor garbage.
func TestPutFailure(t *testing.T) {
	dir := t.TempDir()
	p := open(t, dir)
	id := identify([]byte("profile"))
	// A directory in the place of the file makes the rename fail.
	place := filepath.Join(dir, string(id[:2]), string(id))
	if err := os.MkdirAll(place, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Put(context.Background(), []byte("profile")); err == nil {
		t.Fatal("no error")
	}
	entries, err := os.ReadDir(filepath.Dir(place))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Errorf("%s was left behind", e.Name())
		}
	}
}

// A link planted in the directory cannot be used to read outside it.
func TestLinkOutside(t *testing.T) {
	outside := t.TempDir()
	data := []byte("outside")
	id := identify(data)
	if err := os.WriteFile(filepath.Join(outside, string(id)), data, 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, string(id[:2]))); err != nil {
		t.Fatal(err)
	}
	if _, err := open(t, dir).Get(context.Background(), id); err == nil || errors.Is(err, store.ErrNotFound) {
		t.Fatalf("got error %v, want a refusal", err)
	}
}
