package verify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"strings"
)

// -test includes internal and external test variants and their dependencies.
// Request only the fields we need to stay within the sandbox output limit.
const listFields = "-json=Dir,ImportPath,Match,ForTest,Imports,GoFiles,CgoFiles,EmbedFiles,TestEmbedFiles,XTestEmbedFiles,Incomplete"

type listedPackage struct {
	Dir, ImportPath, ForTest                    string
	Match, Imports, GoFiles, CgoFiles           []string
	EmbedFiles, TestEmbedFiles, XTestEmbedFiles []string
	Incomplete                                  bool
}

// affected maps each package matched by ./... to whether its code or tests
// depend on a changed file. Dependencies outside ./... can connect two matches.
func affected(data []byte, changed map[string][]int) (map[string]bool, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	packages := map[string]bool{}
	// "C" is a pseudo-package and has no go list record of its own.
	depends := map[string]bool{"C": false}
	tests := map[string]bool{}
	found := map[string]bool{}
	all := len(changed) == 0
	for {
		var p listedPackage
		err := dec.Decode(&p)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if p.Incomplete || p.ImportPath == "" || p.Dir == "" {
			return nil, errors.New("incomplete package information")
		}
		// go list -deps emits dependencies before their importers.
		hit := false
		for _, name := range p.Imports {
			dep, ok := depends[name]
			if !ok {
				return nil, fmt.Errorf("missing dependency %q of %q", name, p.ImportPath)
			}
			hit = hit || dep
		}
		if p.Dir == SourceMount || strings.HasPrefix(p.Dir, SourceMount+"/") {
			dir := strings.TrimPrefix(p.Dir, SourceMount)
			dir = strings.TrimPrefix(dir, "/")
			for _, file := range p.GoFiles {
				name := path.Join(dir, file)
				if _, ok := changed[name]; ok {
					found[name] = true
					hit = true
				}
			}
			// Native includes can bypass Go imports. Embedded sources may also be
			// consumed as data in a different package, including in tests.
			all = all || len(p.CgoFiles) > 0
			for _, files := range [][]string{p.EmbedFiles, p.TestEmbedFiles, p.XTestEmbedFiles} {
				for _, file := range files {
					if _, ok := changed[path.Join(dir, file)]; ok {
						all = true
					}
				}
			}
		}
		depends[p.ImportPath] = hit
		if p.ForTest != "" {
			tests[p.ForTest] = tests[p.ForTest] || hit
		} else if slices.Contains(p.Match, "./...") {
			// Names are positional go test arguments, never options or patterns.
			name := p.ImportPath
			if strings.HasPrefix(name, "-") || strings.Contains(name, "...") || strings.HasSuffix(name, ".go") || name == "all" || name == "std" || name == "cmd" {
				return nil, fmt.Errorf("ambiguous package argument %q", name)
			}
			packages[name] = hit
		}
	}
	if len(packages) == 0 {
		return nil, errors.New("go list matched no packages")
	}
	for name, hit := range packages {
		packages[name] = all || len(found) != len(changed) || hit || tests[name]
	}
	return packages, nil
}

func (g *gate) inventory(ctx context.Context, ws Workspace) (map[string]bool, error) {
	cmd := Command{Args: []string{"go", "list", "-race", "-deps", "-test", listFields, "./..."}, Timeout: orDefault(g.Config.BuildTimeout), WritableOut: true}
	exec, err := g.Sandbox.Run(ctx, ws, cmd)
	if err != nil {
		return nil, err
	}
	if err := limits(exec); err != nil {
		return nil, err
	}
	if exec.ExitCode != 0 {
		return nil, reject(ReasonBuildFailed, "go list: %s", tail(exec))
	}
	if exec.Truncated {
		return nil, reject(ReasonTestsMissing, "go list output was truncated")
	}
	pkgs, err := affected(exec.Stdout, g.changed)
	if err != nil {
		return nil, reject(ReasonTestsMissing, "go list: %v", err)
	}
	return pkgs, nil
}

func (g *gate) selectTests(ctx context.Context) error {
	before, err := g.inventory(ctx, g.base)
	if err != nil {
		return baseline(err)
	}
	if err := seedCache(g.base, g.patched); err != nil {
		return fmt.Errorf("copying the build cache: %w", err)
	}
	after, err := g.inventory(ctx, g.patched)
	if err != nil {
		return err
	}
	// Scope permits edits to existing production files only.
	if !maps.EqualFunc(before, after, func(bool, bool) bool { return true }) {
		return reject(ReasonTestsMissing, "the package inventory changed")
	}
	scope := &TestPackages{Tested: []string{}, Excluded: []string{}}
	for _, name := range slices.Sorted(maps.Keys(before)) {
		if before[name] || after[name] {
			scope.Tested = append(scope.Tested, name)
		} else {
			scope.Excluded = append(scope.Excluded, name)
		}
	}
	if len(scope.Tested) == 0 {
		return reject(ReasonTestsMissing, "no affected package")
	}
	scope.ExcludedCount = len(scope.Excluded)
	g.result.Packages = scope
	return nil
}
