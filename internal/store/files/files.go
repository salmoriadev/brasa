// Package files keeps profiles in a directory.
package files

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/salmoriadev/brasa/internal/store"
)

// Profiles stores each profile in a file named after its content. The name is
// always computed or validated here, and os.Root keeps every access inside the
// directory, symbolic links included.
type Profiles struct {
	root *os.Root
}

var _ store.Profiles = (*Profiles)(nil)

// Open uses a directory, creating it when needed.
func Open(dir string) (*Profiles, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create the profile directory: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open the profile directory: %w", err)
	}
	return &Profiles{root: root}, nil
}

// Close releases the directory.
func (p *Profiles) Close() error { return p.root.Close() }

// Put implements store.Profiles.
func (p *Profiles) Put(ctx context.Context, data []byte) (store.ProfileID, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	id := identify(data)
	dir, name := location(id)
	// A damaged copy does not match and is written again.
	if stored, err := p.root.ReadFile(name); err == nil && bytes.Equal(stored, data) {
		return id, nil
	}
	if err := p.root.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("store profile: %w", err)
	}
	if err := p.write(dir, name, data); err != nil {
		return "", fmt.Errorf("store profile %s: %w", id, err)
	}
	return id, nil
}

// Get implements store.Profiles.
func (p *Profiles) Get(ctx context.Context, id store.ProfileID) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !valid(id) {
		return nil, fmt.Errorf("%w: %q is not a profile identifier", store.ErrNotFound, id)
	}
	_, name := location(id)
	data, err := p.root.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: profile %s", store.ErrNotFound, id)
	}
	if err != nil {
		return nil, fmt.Errorf("read profile %s: %w", id, err)
	}
	if identify(data) != id {
		return nil, fmt.Errorf("profile %s is damaged: the content does not match", id)
	}
	return data, nil
}

// write fills a temporary file and renames it, so that a reader never sees half
// a profile. A crash can leave the temporary file behind, which is harmless.
func (p *Profiles) write(dir, name string, data []byte) error {
	temporary := dir + "/.tmp-" + rand.Text()
	f, err := p.root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err == nil {
		err = p.root.Rename(temporary, name)
	}
	if err != nil {
		return errors.Join(err, p.root.Remove(temporary))
	}
	// The rename only survives a power cut after the directories are synced.
	return errors.Join(p.sync(dir), p.sync("."))
}

func (p *Profiles) sync(dir string) error {
	d, err := p.root.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

func identify(data []byte) store.ProfileID {
	sum := sha256.Sum256(data)
	return store.ProfileID(hex.EncodeToString(sum[:]))
}

// location spreads the files over 256 directories.
func location(id store.ProfileID) (dir, name string) {
	dir = string(id[:2])
	return dir, dir + "/" + string(id)
}

func valid(id store.ProfileID) bool {
	if len(id) != 2*sha256.Size {
		return false
	}
	for _, c := range []byte(id) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
