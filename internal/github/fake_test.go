package github

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeCommit struct {
	Tree    string
	Parents []string
	Message string
}

type fakeFile struct{ Mode, SHA string }

type fakePull struct {
	Number                             int
	State, Title, Body, Head, Base, In string
}

// fakeGitHub keeps real git objects in memory and answers like the REST API for
// the calls the publisher makes. Any other call fails the test.
type fakeGitHub struct {
	t      *testing.T
	server *httptest.Server
	key    *rsa.PublicKey

	// intercept runs before a request and may answer it instead.
	intercept func(w http.ResponseWriter, r *http.Request) bool
	// lose runs after a request took effect; true cuts the connection instead of
	// answering.
	lose func(r *http.Request) bool

	mu      sync.Mutex
	blobs   map[string]string
	trees   map[string][]treeEntry
	commits map[string]fakeCommit
	refs    map[string]string
	pulls   []fakePull
	tokens  map[string]time.Time
	issued  []string
	jwts    []string
	calls   []string
	life    time.Duration
}

func newFake(t *testing.T, key *rsa.PublicKey) *fakeGitHub {
	f := &fakeGitHub{
		t: t, key: key,
		blobs: map[string]string{}, trees: map[string][]treeEntry{}, commits: map[string]fakeCommit{},
		refs: map[string]string{}, tokens: map[string]time.Time{}, life: time.Hour,
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

func hash(kind, content string) string {
	sum := sha1.Sum([]byte(kind + "\x00" + content))
	return hex.EncodeToString(sum[:])
}

func (f *fakeGitHub) blob(content string) string {
	sha := hash("blob", content)
	f.blobs[sha] = content
	return sha
}

// tree stores a flat list of files as nested trees.
func (f *fakeGitHub) tree(files map[string]fakeFile) string {
	dirs := map[string]map[string]fakeFile{}
	var entries []treeEntry
	for name, file := range files {
		dir, rest, nested := strings.Cut(name, "/")
		if !nested {
			kind := "blob"
			if file.Mode == "160000" {
				kind = "commit"
			}
			entries = append(entries, treeEntry{name, file.Mode, kind, file.SHA})
			continue
		}
		if dirs[dir] == nil {
			dirs[dir] = map[string]fakeFile{}
		}
		dirs[dir][rest] = file
	}
	for dir, inside := range dirs {
		entries = append(entries, treeEntry{dir, "040000", "tree", f.tree(inside)})
	}
	slices.SortFunc(entries, func(a, b treeEntry) int { return strings.Compare(a.Path, b.Path) })
	sha := hash("tree", fmt.Sprint(entries))
	f.trees[sha] = entries
	return sha
}

func (f *fakeGitHub) flat(tree string) map[string]fakeFile {
	files := map[string]fakeFile{}
	for _, e := range f.trees[tree] {
		if e.Type != "tree" {
			files[e.Path] = fakeFile{e.Mode, e.SHA}
			continue
		}
		for name, file := range f.flat(e.SHA) {
			files[e.Path+"/"+name] = file
		}
	}
	return files
}

func (f *fakeGitHub) commit(c fakeCommit) string {
	sha := hash("commit", fmt.Sprint(c, len(f.commits)))
	f.commits[sha] = c
	return sha
}

// push adds a commit to a branch that changes some files; an empty content
// deletes the file.
func (f *fakeGitHub) push(branch string, changes map[string]string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := fakeCommit{Message: "a change"}
	files := map[string]fakeFile{}
	if tip, ok := f.refs[branch]; ok {
		c.Parents = []string{tip}
		files = f.flat(f.commits[tip].Tree)
	}
	for name, content := range changes {
		if content == "" {
			delete(files, name)
			continue
		}
		files[name] = fakeFile{"100644", f.blob(content)}
	}
	c.Tree = f.tree(files)
	f.refs[branch] = f.commit(c)
	return f.refs[branch]
}

// read returns the files at the tip of a branch.
func (f *fakeGitHub) read(branch string) map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	files := map[string]string{}
	for name, file := range f.flat(f.commits[f.refs[branch]].Tree) {
		files[name] = f.blobs[file.SHA]
	}
	return files
}

func (f *fakeGitHub) count(call string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, call) {
			n++
		}
	}
	return n
}

func (f *fakeGitHub) ancestor(old, tip string) bool {
	return old == tip || slices.ContainsFunc(f.commits[tip].Parents, func(p string) bool { return f.ancestor(old, p) })
}

func reply(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func fail(w http.ResponseWriter, status int, message string, details ...string) {
	answer := map[string]any{"message": message, "status": fmt.Sprint(status)}
	var errs []map[string]string
	for _, d := range details {
		errs = append(errs, map[string]string{"message": d, "code": "custom"})
	}
	if errs != nil {
		answer["errors"] = errs
	}
	reply(w, status, answer)
}

func (f *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	intercept, lose := f.intercept, f.lose
	f.mu.Unlock()
	if r.Header.Get("X-GitHub-Api-Version") != apiVersion || r.Header.Get("User-Agent") == "" {
		f.t.Errorf("%s %s: missing headers", r.Method, r.URL.Path)
	}
	if intercept != nil && intercept(w, r) {
		return
	}
	recorder := httptest.NewRecorder()
	f.mu.Lock()
	f.route(recorder, r)
	f.mu.Unlock()
	if lose != nil && lose(r) {
		panic(http.ErrAbortHandler)
	}
	maps.Copy(w.Header(), recorder.Header())
	w.WriteHeader(recorder.Code)
	_, _ = w.Write(recorder.Body.Bytes())
}

func (f *fakeGitHub) route(w http.ResponseWriter, r *http.Request) {
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	content, _ := io.ReadAll(r.Body)
	if r.Method == http.MethodPost && r.URL.Path == "/app/installations/42/access_tokens" {
		f.accessToken(w, bearer, content)
		return
	}
	if expires, ok := f.tokens[bearer]; !ok || !time.Now().Before(expires) {
		fail(w, 401, "Bad credentials")
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/repos/acme/shop")
	if !ok {
		fail(w, 404, "Not Found")
		return
	}
	last := path[strings.LastIndexByte(path, '/')+1:]
	decode := func(v any) {
		if err := json.Unmarshal(content, v); err != nil {
			f.t.Errorf("%s: bad request body: %v", path, err)
		}
	}
	notFound := func() { fail(w, 404, "Not Found") }
	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/git/ref/heads/"):
		branch := strings.TrimPrefix(path, "/git/ref/heads/")
		sha, ok := f.refs[branch]
		if !ok {
			notFound()
			return
		}
		reply(w, 200, map[string]any{"ref": "refs/heads/" + branch, "object": map[string]string{"sha": sha, "type": "commit"}})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/git/commits/"):
		c, ok := f.commits[last]
		if !ok {
			notFound()
			return
		}
		parents := []object{}
		for _, p := range c.Parents {
			parents = append(parents, object{p})
		}
		reply(w, 200, map[string]any{"sha": last, "tree": object{c.Tree}, "parents": parents})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/git/trees/"):
		entries, ok := f.trees[last]
		if !ok {
			notFound()
			return
		}
		reply(w, 200, map[string]any{"sha": last, "tree": entries, "truncated": false})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/git/blobs/"):
		blob, ok := f.blobs[last]
		if !ok {
			notFound()
			return
		}
		// GitHub breaks base64 in lines.
		var lines strings.Builder
		for chunk := range slices.Chunk([]byte(base64.StdEncoding.EncodeToString([]byte(blob))), 60) {
			lines.Write(chunk)
			lines.WriteByte('\n')
		}
		reply(w, 200, map[string]any{"content": lines.String(), "encoding": "base64", "sha": last})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/compare/"):
		base, head, _ := strings.Cut(last, "...")
		status := "diverged"
		switch {
		case f.commits[base].Tree == "" || f.commits[head].Tree == "":
			notFound()
			return
		case base == head:
			status = "identical"
		case f.ancestor(base, head):
			status = "ahead"
		case f.ancestor(head, base):
			status = "behind"
		}
		reply(w, 200, map[string]any{"status": status})
	case r.Method == http.MethodPost && path == "/git/blobs":
		var in struct{ Content, Encoding string }
		decode(&in)
		text, err := base64.StdEncoding.DecodeString(in.Content)
		if in.Encoding != "base64" || err != nil {
			fail(w, 422, "Validation Failed")
			return
		}
		reply(w, 201, object{f.blob(string(text))})
	case r.Method == http.MethodPost && path == "/git/trees":
		var in struct {
			BaseTree string `json:"base_tree"`
			Tree     []treeEntry
		}
		decode(&in)
		if f.trees[in.BaseTree] == nil {
			fail(w, 422, "base_tree is not a tree")
			return
		}
		files := f.flat(in.BaseTree)
		for _, e := range in.Tree {
			if _, ok := f.blobs[e.SHA]; !ok || e.Type != "blob" {
				fail(w, 422, "tree.sha is not a blob")
				return
			}
			files[e.Path] = fakeFile{e.Mode, e.SHA}
		}
		reply(w, 201, map[string]any{"sha": f.tree(files)})
	case r.Method == http.MethodPost && path == "/git/commits":
		var in struct {
			Message, Tree string
			Parents       []string
		}
		decode(&in)
		reply(w, 201, object{f.commit(fakeCommit{in.Tree, in.Parents, in.Message})})
	case r.Method == http.MethodPost && path == "/git/refs":
		var in struct{ Ref, SHA string }
		decode(&in)
		branch, ok := strings.CutPrefix(in.Ref, "refs/heads/")
		if _, exists := f.commits[in.SHA]; !ok || !exists {
			fail(w, 422, "Object does not exist")
			return
		}
		if _, exists := f.refs[branch]; exists {
			fail(w, 422, "Reference already exists")
			return
		}
		f.refs[branch] = in.SHA
		reply(w, 201, map[string]any{"ref": in.Ref, "object": object{in.SHA}})
	case r.Method == http.MethodGet && path == "/pulls":
		f.listPulls(w, r)
	case r.Method == http.MethodPost && path == "/pulls":
		var in struct{ Title, Head, Base, Body string }
		decode(&in)
		if f.refs[in.Head] == "" || f.refs[in.Base] == "" || len(in.Body) > 65536 {
			fail(w, 422, "Validation Failed", "invalid head, base or body")
			return
		}
		for _, pr := range f.pulls {
			if pr.State == "open" && pr.Head == in.Head && pr.Base == in.Base && pr.In == "acme/shop" {
				fail(w, 422, "Validation Failed", "A pull request already exists for acme:"+in.Head+".")
				return
			}
		}
		pr := fakePull{len(f.pulls) + 1, "open", in.Title, in.Body, in.Head, in.Base, "acme/shop"}
		f.pulls = append(f.pulls, pr)
		reply(w, 201, show(pr))
	default:
		f.t.Errorf("unexpected call: %s %s", r.Method, path)
		notFound()
	}
}

func show(pr fakePull) map[string]any {
	return map[string]any{
		"number": pr.Number, "state": pr.State, "title": pr.Title, "body": pr.Body,
		"html_url": fmt.Sprintf("https://github.example/acme/shop/pull/%d", pr.Number),
		"head":     map[string]any{"ref": pr.Head, "repo": map[string]string{"full_name": pr.In}},
	}
}

func (f *fakeGitHub) listPulls(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	size, page := 30, 1
	_, _ = fmt.Sscan(q.Get("per_page"), &size)
	_, _ = fmt.Sscan(q.Get("page"), &page)
	matches := []map[string]any{}
	for _, pr := range slices.Backward(f.pulls) { // newest first
		owner, _, _ := strings.Cut(pr.In, "/")
		if (q.Get("state") == "all" || pr.State == q.Get("state")) && (q.Get("head") == "" || q.Get("head") == owner+":"+pr.Head) {
			matches = append(matches, show(pr))
		}
	}
	start := min((page-1)*size, len(matches))
	reply(w, 200, matches[start:min(start+size, len(matches))])
}

func (f *fakeGitHub) accessToken(w http.ResponseWriter, jwt string, content []byte) {
	f.jwts = append(f.jwts, jwt)
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		fail(w, 401, "A JSON web token could not be decoded")
		return
	}
	signature, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	header, _ := base64.RawURLEncoding.DecodeString(parts[0])
	payload, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Iss      string
		Iat, Exp int64
	}
	_ = json.Unmarshal(payload, &claims)
	now := time.Now().Unix()
	if rsa.VerifyPKCS1v15(f.key, crypto.SHA256, sum[:], signature) != nil || !strings.Contains(string(header), `"RS256"`) ||
		claims.Iss != "client-id" || claims.Iat > now || claims.Exp <= now || claims.Exp > now+600 {
		fail(w, 401, "A JSON web token could not be decoded")
		return
	}
	var in map[string]any
	_ = json.Unmarshal(content, &in)
	want := map[string]any{
		"repositories": []any{"shop"},
		"permissions":  map[string]any{"contents": "write", "pull_requests": "write"},
	}
	if fmt.Sprint(in) != fmt.Sprint(want) {
		f.t.Errorf("token request = %v, want %v", in, want)
	}
	token := fmt.Sprintf("ghs_secret-%d", len(f.issued)+1)
	f.issued = append(f.issued, token)
	f.tokens[token] = time.Now().Add(f.life)
	reply(w, 201, map[string]any{"token": token, "expires_at": f.tokens[token].UTC().Format(time.RFC3339)})
}
