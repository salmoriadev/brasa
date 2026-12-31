package github

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/salmoriadev/brasa/internal/verify/scope/diff"
)

// ErrBranchTaken means the branch of the fingerprint exists with other content
// and no pull request: a publication of another patch stopped halfway, or
// somebody pushed to it. It is never overwritten; a person must delete it.
var ErrBranchTaken = errors.New("the branch of this fingerprint has other content")

const (
	branchPrefix = "brasa/"
	pageSize     = 100
	// maxPages bounds the search for a fingerprint among open pull requests.
	maxPages = 10
	// lookups is how often a pull request that GitHub says exists is searched
	// for, because a list can be a little behind.
	lookups = 3
)

// Publish opens the pull request of an accepted patch, or returns the one that
// the fingerprint already has.
//
// The name of the branch comes from the fingerprint alone, and GitHub accepts
// one branch with a name and one open pull request per branch. That is what
// makes concurrent and interrupted publications end in a single pull request.
// Every step looks for what an earlier attempt left and continues from there.
//
// A closed pull request also counts: a person refused or merged the patch, and
// Brasa does not insist. Reopening it is up to a person.
//
// Created is false when the answer to the creation was lost and the pull request
// was then found.
func (c *Client) Publish(ctx context.Context, p Publication) (PullRequest, error) {
	pr, err := c.publish(ctx, p)
	if err != nil {
		return PullRequest{}, fmt.Errorf("github: %w", err)
	}
	return pr, nil
}

func (c *Client) publish(ctx context.Context, p Publication) (PullRequest, error) {
	files, err := check(p)
	err = checkTestPackages(p.Result.Packages, err)
	if err != nil {
		return PullRequest{}, err
	}
	text, err := body(p)
	if err != nil {
		return PullRequest{}, err
	}
	r := repository{client: c, owner: p.Owner, name: p.Repo}
	fingerprint := p.Result.Patch.Finding.Fingerprint
	branch := branchPrefix + fingerprint

	pr, found, err := r.existing(ctx, branch, fingerprint)
	if err != nil || found {
		return pr, err
	}
	tree, err := r.patchedTree(ctx, p, files)
	if err != nil {
		return PullRequest{}, err
	}
	if err := r.ensureBranch(ctx, branch, p.Result.Environment.Commit, tree, commitMessage(p)); err != nil {
		if errors.Is(err, ErrBranchTaken) {
			// Another process may have finished with another patch meanwhile.
			if pr, found, lookErr := r.existing(ctx, branch, fingerprint); lookErr == nil && found {
				return pr, nil
			}
		}
		return PullRequest{}, err
	}
	return r.open(ctx, p.Base, branch, fingerprint, title(p), text)
}

// repository is one repository seen through a Client.
type repository struct {
	client      *Client
	owner, name string
}

func (r repository) call(ctx context.Context, method, path string, in, out any) error {
	return r.client.call(ctx, r.name, method, "/repos/"+r.owner+"/"+r.name+path, in, out)
}

func (r repository) get(ctx context.Context, path string, out any) error {
	return r.call(ctx, http.MethodGet, path, nil, out)
}

func (r repository) post(ctx context.Context, path string, in, out any) error {
	return r.call(ctx, http.MethodPost, path, in, out)
}

type pullRequest struct {
	Number int    `json:"number"`
	URL    string `json:"html_url"`
	State  string `json:"state"`
	Body   string `json:"body"`
	Head   struct {
		Ref  string `json:"ref"`
		Repo *struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
}

// ours says the branch is in the repository itself. A fork can use any name and
// any text, and must not be able to block a publication.
func (r repository) ours(pr pullRequest) bool {
	return pr.Head.Repo != nil && strings.EqualFold(pr.Head.Repo.FullName, r.owner+"/"+r.name)
}

// existing finds the pull request of a fingerprint. The branch identifies it,
// open or not. The marker in the body also finds an open one whose branch was
// renamed.
func (r repository) existing(ctx context.Context, branch, fingerprint string) (PullRequest, bool, error) {
	var newest *pullRequest
	query := url.Values{"state": {"all"}, "head": {r.owner + ":" + branch}, "per_page": {fmt.Sprint(pageSize)}}
	prs, err := r.pulls(ctx, query)
	if err != nil {
		return PullRequest{}, false, err
	}
	for _, pr := range prs {
		if pr.Head.Ref != branch || !r.ours(pr) {
			continue
		}
		if newest == nil || (pr.State == "open" && newest.State != "open") {
			newest = &pr
		}
	}
	if newest != nil {
		return PullRequest{Number: newest.Number, URL: newest.URL}, true, nil
	}

	for page := 1; page <= maxPages; page++ {
		query := url.Values{"state": {"open"}, "per_page": {fmt.Sprint(pageSize)}, "page": {fmt.Sprint(page)}}
		prs, err := r.pulls(ctx, query)
		if err != nil {
			return PullRequest{}, false, err
		}
		for _, pr := range prs {
			// Only at the start: other bots quote text from strangers further down.
			if strings.HasPrefix(pr.Body, marker(fingerprint)) && r.ours(pr) {
				return PullRequest{Number: pr.Number, URL: pr.URL}, true, nil
			}
		}
		if len(prs) < pageSize {
			break
		}
	}
	return PullRequest{}, false, nil
}

func (r repository) pulls(ctx context.Context, query url.Values) ([]pullRequest, error) {
	var prs []pullRequest
	if err := r.get(ctx, "/pulls?"+query.Encode(), &prs); err != nil {
		return nil, fmt.Errorf("looking for an earlier pull request: %w", err)
	}
	return prs, nil
}

func (r repository) open(ctx context.Context, base, branch, fingerprint, title, body string) (PullRequest, error) {
	request := map[string]any{"title": title, "head": branch, "base": base, "body": body}
	var created pullRequest
	err := r.post(ctx, "/pulls", request, &created)
	if err == nil {
		if created.Number <= 0 {
			return PullRequest{}, errors.New("opening the pull request: the answer has no number")
		}
		return PullRequest{Number: created.Number, URL: created.URL, Created: true}, nil
	}
	err = fmt.Errorf("opening the pull request: %w", err)
	if !hasStatus(err, http.StatusUnprocessableEntity) {
		return PullRequest{}, err
	}
	// Most likely it exists: another process, or an attempt whose answer was lost.
	for i := range lookups {
		if i > 0 {
			if sleepErr := r.client.sleep(ctx, time.Second); sleepErr != nil {
				return PullRequest{}, errors.Join(sleepErr, err)
			}
		}
		pr, found, lookErr := r.existing(ctx, branch, fingerprint)
		if lookErr != nil {
			return PullRequest{}, errors.Join(err, lookErr)
		}
		if found {
			return pr, nil
		}
	}
	return PullRequest{}, err
}

type object struct {
	SHA string `json:"sha"`
}

type commit struct {
	Tree    object   `json:"tree"`
	Parents []object `json:"parents"`
}

// branchTip returns the commit of a branch.
func (r repository) branchTip(ctx context.Context, branch string) (sha string, found bool, err error) {
	parts := strings.Split(branch, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	var ref struct {
		Ref    string `json:"ref"`
		Object object `json:"object"`
	}
	err = r.get(ctx, "/git/ref/heads/"+strings.Join(parts, "/"), &ref)
	if hasStatus(err, http.StatusNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if ref.Ref != "refs/heads/"+branch || !commitPattern.MatchString(ref.Object.SHA) {
		return "", false, errors.New("GitHub answered with another reference")
	}
	return ref.Object.SHA, true, nil
}

func (r repository) commit(ctx context.Context, sha string) (commit, error) {
	var c commit
	err := r.get(ctx, "/git/commits/"+sha, &c)
	return c, err
}

// ensureBranch makes the branch point to a commit with exactly this tree and
// this single parent. An existing branch is accepted only if it already does.
func (r repository) ensureBranch(ctx context.Context, branch, parent, tree, message string) error {
	tip, found, err := r.branchTip(ctx, branch)
	if err != nil {
		return fmt.Errorf("reading the branch: %w", err)
	}
	if !found {
		var created object
		err := r.post(ctx, "/git/commits", map[string]any{
			"message": message, "tree": tree, "parents": []string{parent},
		}, &created)
		if err != nil {
			return fmt.Errorf("creating the commit: %w", err)
		}
		err = r.post(ctx, "/git/refs", map[string]any{"ref": "refs/heads/" + branch, "sha": created.SHA}, &struct{}{})
		if err == nil {
			return nil
		}
		err = fmt.Errorf("creating the branch: %w", err)
		if !hasStatus(err, http.StatusConflict, http.StatusUnprocessableEntity) {
			return err
		}
		// Somebody else created it first, or the answer to an attempt was lost.
		var readErr error
		if tip, found, readErr = r.branchTip(ctx, branch); readErr != nil || !found {
			return errors.Join(err, readErr)
		}
	}
	existing, err := r.commit(ctx, tip)
	if err != nil {
		return fmt.Errorf("reading the commit of the branch: %w", err)
	}
	if existing.Tree.SHA != tree || len(existing.Parents) != 1 || existing.Parents[0].SHA != parent {
		return fmt.Errorf("%w: delete %s to publish again", ErrBranchTaken, branch)
	}
	return nil
}

// patchedTree applies the patch to the files of the measured commit, creates the
// resulting tree and returns its hash. It fails with ErrStale when the base
// branch no longer has the files that were measured.
func (r repository) patchedTree(ctx context.Context, p Publication, files []diff.File) (string, error) {
	measured := p.Result.Environment.Commit
	head, found, err := r.branchTip(ctx, p.Base)
	if err != nil {
		return "", fmt.Errorf("reading the base branch: %w", err)
	}
	if !found {
		return "", fmt.Errorf("the base branch %q does not exist", p.Base)
	}
	if err := r.contains(ctx, head, measured); err != nil {
		return "", err
	}
	before, err := r.commit(ctx, measured)
	if err != nil {
		return "", fmt.Errorf("reading the measured commit: %w", err)
	}
	now, err := r.commit(ctx, head)
	if err != nil {
		return "", fmt.Errorf("reading the base branch: %w", err)
	}

	type change struct {
		entry treeEntry
		file  diff.File
	}
	trees := treeReader{repository: r, read: map[string][]treeEntry{}}
	var changes []change
	for _, f := range files {
		name := path.Join(p.ModuleDir, f.Path)
		old, found, err := trees.find(ctx, before.Tree.SHA, name)
		if err != nil {
			return "", err
		}
		if !found || old.Type != "blob" || (old.Mode != "100644" && old.Mode != "100755") {
			return "", fmt.Errorf("%w: %.200q is not a regular file of the measured commit", ErrNotAccepted, name)
		}
		current, found, err := trees.find(ctx, now.Tree.SHA, name)
		if err != nil {
			return "", err
		}
		if !found || current != old {
			return "", fmt.Errorf("%w: %.200q", ErrStale, name)
		}
		old.Path = name
		changes = append(changes, change{old, f})
	}

	// Nothing is written before every file has been checked.
	var entries []treeEntry
	for _, ch := range changes {
		sha, err := r.patchedBlob(ctx, ch.entry.SHA, ch.file)
		if err != nil {
			return "", fmt.Errorf("%.200q: %w", ch.entry.Path, err)
		}
		ch.entry.SHA = sha
		entries = append(entries, ch.entry)
	}
	var tree object
	if err := r.post(ctx, "/git/trees", map[string]any{"base_tree": before.Tree.SHA, "tree": entries}, &tree); err != nil {
		return "", fmt.Errorf("creating the tree: %w", err)
	}
	return tree.SHA, nil
}

// contains checks that the measured commit is part of the base branch. If it is
// not, the pull request would also bring the commits that are missing there.
func (r repository) contains(ctx context.Context, head, measured string) error {
	var comparison struct {
		Status string `json:"status"`
	}
	// The second page leaves out the list of files, which can be large.
	if err := r.get(ctx, "/compare/"+measured+"..."+head+"?per_page=1&page=2", &comparison); err != nil {
		return fmt.Errorf("comparing the measured commit with the base branch: %w", err)
	}
	if comparison.Status != "ahead" && comparison.Status != "identical" {
		return fmt.Errorf("%w: the measured commit is not in it", ErrStale)
	}
	return nil
}

func (r repository) patchedBlob(ctx context.Context, sha string, f diff.File) (string, error) {
	type blob struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	var original blob
	if err := r.get(ctx, "/git/blobs/"+sha, &original); err != nil {
		return "", fmt.Errorf("reading the file: %w", err)
	}
	if original.Encoding != "base64" {
		return "", fmt.Errorf("reading the file: unexpected encoding %.20q", original.Encoding)
	}
	content, err := base64.StdEncoding.DecodeString(original.Content) // ignores line breaks
	if err != nil {
		return "", fmt.Errorf("reading the file: %w", err)
	}
	patched, _, err := f.Apply(content)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNotAccepted, err)
	}
	var created object
	err = r.post(ctx, "/git/blobs", blob{base64.StdEncoding.EncodeToString(patched), "base64"}, &created)
	if err != nil {
		return "", fmt.Errorf("creating the file: %w", err)
	}
	return created.SHA, nil
}

type treeEntry struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Type string `json:"type"`
	SHA  string `json:"sha"`
}

// treeReader finds files one directory at a time, reading each tree once. The
// recursive listing would be cut in a large repository.
type treeReader struct {
	repository
	read map[string][]treeEntry
}

func (t treeReader) find(ctx context.Context, root, name string) (treeEntry, bool, error) {
	entry := treeEntry{Type: "tree", SHA: root}
	for part := range strings.SplitSeq(name, "/") {
		if entry.Type != "tree" {
			return treeEntry{}, false, nil
		}
		entries, ok := t.read[entry.SHA]
		if !ok {
			var tree struct {
				Truncated bool        `json:"truncated"`
				Tree      []treeEntry `json:"tree"`
			}
			if err := t.get(ctx, "/git/trees/"+entry.SHA, &tree); err != nil {
				return treeEntry{}, false, fmt.Errorf("reading a directory: %w", err)
			}
			if tree.Truncated {
				return treeEntry{}, false, errors.New("reading a directory: it is too large and GitHub cut it")
			}
			entries = tree.Tree
			t.read[entry.SHA] = entries
		}
		found := false
		for _, e := range entries {
			if e.Path == part {
				entry, found = e, true
				break
			}
		}
		if !found {
			return treeEntry{}, false, nil
		}
	}
	return entry, true, nil
}
