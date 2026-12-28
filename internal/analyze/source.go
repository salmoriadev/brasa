package analyze

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// SourceProvider finds the source code of a module.
//
// The source may not be the version that was deployed: a profile does not say
// which commit it came from. With another version, concat-loop can miss a loop or
// point to the wrong line. The gate measures the real code before any pull
// request, so this can waste an attempt but not approve a bad patch.
type SourceProvider interface {
	// Source returns the module root, read only, or nil when it is not
	// available. The rules then answer "insufficient data".
	Source(module string) fs.FS
}

// LocalSources is a SourceProvider backed by directories of this machine.
type LocalSources struct {
	modules map[string]fs.FS
	roots   []*os.Root
}

// OpenSources opens module roots. Each one says its module path in go.mod.
func OpenSources(dirs []string) (*LocalSources, error) {
	s := &LocalSources{modules: map[string]fs.FS{}}
	for _, dir := range dirs {
		if err := s.open(dir); err != nil {
			return nil, errors.Join(fmt.Errorf("source %q: %w", dir, err), s.Close())
		}
	}
	return s, nil
}

func (s *LocalSources) open(dir string) error {
	// A root, unlike os.DirFS, does not follow links that leave it.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	s.roots = append(s.roots, root)
	module, err := readModule(root.FS())
	if err != nil {
		return err
	}
	if s.modules[module] != nil {
		return fmt.Errorf("module %q was already given", module)
	}
	s.modules[module] = root.FS()
	return nil
}

// Source implements SourceProvider. A service with an unknown module gets nothing:
// guessing would check the profile against the code of someone else.
func (s *LocalSources) Source(module string) fs.FS {
	if s == nil {
		return nil
	}
	return s.modules[module]
}

// Close releases the directories.
func (s *LocalSources) Close() error {
	var errs []error
	for _, root := range s.roots {
		errs = append(errs, root.Close())
	}
	return errors.Join(errs...)
}

// readModule returns the module path declared in go.mod.
func readModule(source fs.FS) (string, error) {
	data, err := fs.ReadFile(source, "go.mod")
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(data)) {
		line, _, _ = strings.Cut(line, "//")
		if fields := strings.Fields(line); len(fields) == 2 && fields[0] == "module" {
			if module := strings.Trim(fields[1], "\"`"); module != "" {
				return module, nil
			}
		}
	}
	return "", errors.New("go.mod has no module line")
}
