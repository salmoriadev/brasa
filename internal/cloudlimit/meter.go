// Package cloudlimit enforces one storage lab budget per run on a local host.
package cloudlimit

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"syscall"
	"time"

	"github.com/salmoriadev/brasa/internal/cloudlab"
)

// Meter shares persistent counters with all processes of this user and run.
type Meter struct {
	path    string
	cleanup bool
	opened  time.Time
	limits  cloudlab.Limits
}

type ledger struct {
	Version int
	Work    time.Time
	Usage   []cloudlab.Usage
}

// Open uses the OS account's home, independent of the working directory,
// HOME overrides, emulator ports and SDK configuration.
func Open(t cloudlab.Target, cleanup bool) (*Meter, error) {
	if err := t.Validate(); err != nil {
		return nil, err
	}
	u, err := user.Current()
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(u.HomeDir) {
		return nil, errors.New("no persistent home for lab quotas")
	}
	dir := filepath.Join(u.HomeDir, ".brasa", "runs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	m := &Meter{path: filepath.Join(dir, t.Run), cleanup: cleanup, opened: time.Now(), limits: cloudlab.Budget(cleanup)}
	_, err = m.Usage()
	return m, err
}

// Usage includes the cleanup reserve and outstanding attempts. A process
// killed before settlement leaves the entire reservation charged.
func (m *Meter) Usage() ([]cloudlab.Usage, error) {
	var rows []cloudlab.Usage
	err := m.withLedger(func(l *ledger) (bool, error) { rows = l.Usage; return false, nil })
	return rows, err
}

// Lock a stable inode across the read-modify-rename. The OS releases the lock
// on process exit. A process crash leaves either complete snapshot in place.
func (m *Meter) withLedger(fn func(*ledger) (bool, error)) error {
	lock, err := os.OpenFile(m.path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	var l ledger
	data, err := os.ReadFile(m.path)
	if errors.Is(err, os.ErrNotExist) {
		l.Version = 1
	} else if err != nil {
		return err
	} else if json.Unmarshal(data, &l) != nil || l.Version != 1 {
		return errors.New("invalid lab ledger")
	}
	write, err := fn(&l)
	if err != nil || !write {
		return err
	}
	data, err = json.Marshal(l)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(m.path), ".ledger-*")
	if err != nil {
		return err
	}
	_, writeErr := tmp.Write(data)
	if err = errors.Join(writeErr, tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), m.path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

func (m *Meter) reserve(u cloudlab.Usage) (time.Time, error) {
	var deadline time.Time
	err := m.withLedger(func(l *ledger) (bool, error) {
		start := &l.Work
		maxNano := int64(cloudlab.MaxUSD * 900_000_000)
		if m.cleanup {
			start = &m.opened
			maxNano = cloudlab.MaxUSD * 100_000_000
		}
		now := time.Now()
		if start.IsZero() {
			*start = now
		}
		deadline = start.Add(m.limits.Duration)
		if now.Before(*start) || !now.Before(deadline) {
			return false, errors.New("lab time limit reached")
		}
		row := l.row(u)
		row.Attempts++
		row.SentBytes += u.SentBytes
		row.ReceivedBytes += u.ReceivedBytes
		var requests, payload, nano int64
		for _, r := range l.Usage {
			if r.Cleanup != m.cleanup {
				continue
			}
			if r.Service == u.Service {
				requests += r.Attempts
			}
			payload += r.SentBytes + r.ReceivedBytes
			nano += cost(r)
		}
		switch {
		case requests > m.limits.Requests[u.Service]:
			return false, fmt.Errorf("lab %s request limit reached", u.Service)
		case payload > m.limits.Bytes:
			return false, errors.New("lab payload limit reached")
		case nano > maxNano:
			return false, errors.New("lab estimated cost limit reached")
		}
		return true, nil
	})
	return deadline, err
}

func (l *ledger) row(u cloudlab.Usage) *cloudlab.Usage {
	for i, r := range l.Usage {
		if r.Service == u.Service && r.Operation == u.Operation && r.Cleanup == u.Cleanup {
			return &l.Usage[i]
		}
	}
	l.Usage = append(l.Usage, cloudlab.Usage{Service: u.Service, Operation: u.Operation, Cleanup: u.Cleanup})
	return &l.Usage[len(l.Usage)-1]
}
