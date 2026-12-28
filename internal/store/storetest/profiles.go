package storetest

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/salmoriadev/brasa/internal/store"
)

// ProfilesEnv is an empty store of profiles and what the tests need around it.
type ProfilesEnv struct {
	Profiles store.Profiles
	// Damage changes the stored bytes of a profile behind the store's back.
	Damage func(id store.ProfileID)
}

// TestProfiles runs the tests of store.Profiles. Each one calls setup.
func TestProfiles(t *testing.T, setup func(t *testing.T) ProfilesEnv) {
	ctx := context.Background()
	// sha256("abc"), from FIPS 180-2.
	const abc = store.ProfileID("ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")

	t.Run("stores by content", func(t *testing.T) {
		p := setup(t).Profiles
		for range 2 {
			id, err := p.Put(ctx, []byte("abc"))
			noError(t, err)
			equal(t, id, abc)
		}
		other, err := p.Put(ctx, []byte{0, 1, 2, 255})
		noError(t, err)
		got, err := p.Get(ctx, abc)
		noError(t, err)
		equal(t, string(got), "abc")
		got, err = p.Get(ctx, other)
		noError(t, err)
		equal(t, got, []byte{0, 1, 2, 255})
	})

	t.Run("unknown or invalid identifier", func(t *testing.T) {
		p := setup(t).Profiles
		_, err := p.Put(ctx, []byte("abc"))
		noError(t, err)
		for _, id := range []store.ProfileID{
			"", "ba", "../../etc/passwd", "/etc/passwd", abc[:63], abc + "0", abc[:63] + "/",
			store.ProfileID(strings.ToUpper(string(abc))),
			store.ProfileID(strings.Repeat("0", 64)),
			"../" + abc[:61],
		} {
			if _, err := p.Get(ctx, id); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("Get(%q) gave %v, want ErrNotFound", id, err)
			}
		}
	})

	t.Run("damaged content", func(t *testing.T) {
		env := setup(t)
		id, err := env.Profiles.Put(ctx, []byte("abc"))
		noError(t, err)
		env.Damage(id)
		if data, err := env.Profiles.Get(ctx, id); err == nil || errors.Is(err, store.ErrNotFound) {
			t.Fatalf("got %q and error %v, want an error about the content", data, err)
		}
		_, err = env.Profiles.Put(ctx, []byte("abc"))
		noError(t, err)
		got, err := env.Profiles.Get(ctx, id)
		noError(t, err)
		equal(t, string(got), "abc")
	})

	t.Run("concurrent writers and readers", func(t *testing.T) {
		p := setup(t).Profiles
		data := bytes.Repeat([]byte("profile"), 50_000)
		for _, err := range race(16, func(int) error {
			id, err := p.Put(ctx, data)
			if err != nil {
				return err
			}
			got, err := p.Get(ctx, id)
			if err == nil && !bytes.Equal(got, data) {
				err = errors.New("read something else")
			}
			return err
		}) {
			noError(t, err)
		}
	})

	t.Run("canceled context", func(t *testing.T) {
		p := setup(t).Profiles
		_, err := p.Put(canceled(), []byte("abc"))
		wantError(t, err, context.Canceled)
		_, err = p.Get(canceled(), abc)
		wantError(t, err, context.Canceled)
	})
}
