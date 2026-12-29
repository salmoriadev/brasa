package rules

import (
	"math"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"testing/fstest"

	pprof "github.com/google/pprof/profile"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/profile/profiletest"
)

var testLimits = Thresholds{MinSamples: 100, RegexShare: 0.05, ConcatShare: 0.05, GCShare: 0.25}

const module = "example.com/shop"

// cpu completes a profile with idle work, so that it has 1000 samples.
func cpu(samples ...profiletest.Sample) *pprof.Profile {
	rest := int64(1000)
	for _, s := range samples {
		rest -= s.Count
	}
	return profiletest.CPU(append(samples, profiletest.S(rest, "main.work", "main.main"))...)
}

func expect(t *testing.T, got Outcome, status Status, functions ...string) {
	t.Helper()
	var names []string
	for _, f := range got.Findings {
		names = append(names, f.Function)
		if f.Fingerprint != finding.Fingerprint(f) {
			t.Errorf("fingerprint of %s does not match its fields", f.Function)
		}
	}
	if got.Status != status || !slices.Equal(names, functions) {
		t.Fatalf("status = %s, functions = %v (%s); want %s, %v", got.Status, names, got.Detail, status, functions)
	}
}

func TestAll(t *testing.T) {
	var ids []finding.RuleID
	for _, r := range All() {
		ids = append(ids, r.ID())
		if out := r.Evaluate(Input{}, DefaultThresholds()); out.Rule != r.ID() || out.Status != StatusInsufficientData || out.Detail == "" {
			t.Errorf("%s without profiles: %+v", r.ID(), out)
		}
	}
	if want := []finding.RuleID{finding.RuleRegexHot, finding.RuleConcatLoop, finding.RuleGCPressure}; !slices.Equal(ids, want) {
		t.Errorf("rules = %v, want %v", ids, want)
	}
	d := DefaultThresholds()
	if d.MinSamples <= 0 || d.RegexShare <= 0 || d.ConcatShare <= 0 || d.GCShare <= 0 {
		t.Errorf("a default is missing: %+v", d)
	}
}

// Every rule must refuse the same unusable profiles.
func TestUnusableProfiles(t *testing.T) {
	source := fstest.MapFS{}
	for name, p := range map[string]*pprof.Profile{
		"nil":             nil,
		"empty":           profiletest.CPU(),
		"no sample type":  {},
		"99 samples":      profiletest.CPU(profiletest.S(99, "regexp.Compile", "main.f")),
		"99 of collector": profiletest.CPU(profiletest.S(99, "runtime.gcBgMarkWorker")),
	} {
		for _, r := range All() {
			out := r.Evaluate(Input{Service: "s", CPU: p, Heap: p, Source: source}, testLimits)
			if out.Status != StatusInsufficientData || len(out.Findings) != 0 {
				t.Errorf("%s, %s: %+v", name, r.ID(), out)
			}
		}
	}
}

func TestRegexHot(t *testing.T) {
	compile := func(count int64, callers ...string) *pprof.Profile {
		return cpu(profiletest.S(count, append([]string{"regexp/syntax.Parse", "regexp.compile", "regexp.Compile"}, callers...)...))
	}
	tests := []struct {
		name    string
		profile *pprof.Profile
		status  Status
		want    []string
	}{
		{"positive", compile(200, "regexp.MustCompile", "main.handler", "net/http.HandlerFunc.ServeHTTP"), StatusFound, []string{"main.handler"}},
		{"through the standard library", compile(200, "regexp.MatchString", "main.handler"), StatusFound, []string{"main.handler"}},
		{"POSIX", cpu(profiletest.S(200, "regexp.CompilePOSIX", "regexp.MustCompilePOSIX", "main.handler")), StatusFound, []string{"main.handler"}},
		{"at the threshold", compile(50, "main.handler"), StatusFound, []string{"main.handler"}},
		{"just below", compile(49, "main.handler"), StatusClean, nil},
		{"only matching", cpu(profiletest.S(500, "regexp.(*Regexp).MatchString", "main.handler")), StatusClean, nil},
		{"init function", compile(200, "main.init.0", "runtime.doInit1", "runtime.main"), StatusClean, nil},
		{"package variable", compile(200, "regexp.MustCompile", "example.com/shop/cart.init", "runtime.doInit1"), StatusClean, nil},
		{"helper called by init", compile(200, "main.build", "main.init.1"), StatusClean, nil},
		{"closure in a package variable", compile(200, "main.init.func1", "net/http.HandlerFunc.ServeHTTP"), StatusFound, []string{"main.init"}},
		{"sync.Once", compile(200, "main.load.func1", "sync.(*Once).doSlow", "sync.(*Once).Do", "main.load"), StatusClean, nil},
		{"sync.OnceValue", compile(200, "main.init.func1", "sync.OnceValue[...].func1", "main.handler"), StatusClean, nil},
		{"sync.OnceFunc", compile(200, "main.init.func1", "sync.OnceFunc.func1", "main.handler"), StatusClean, nil},
		{"sync.Pool is not once", compile(200, "main.init.func1", "sync.(*Pool).Get", "main.handler"), StatusFound, []string{"main.init"}},
		{"no user code", compile(200, "testing.tRunner"), StatusClean, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := RegexHot{}.Evaluate(Input{Service: "shop", Module: module, CPU: tt.profile}, testLimits)
			expect(t, out, tt.status, tt.want...)
		})
	}
}

func TestRegexHotFinding(t *testing.T) {
	out := RegexHot{}.Evaluate(Input{Service: "shop", Module: module, CPU: cpu(
		profiletest.S(60, "regexp.Compile", "regexp.MustCompile", "main.handler.func1@/src/shop/cmd/api/main.go:12", "router/a.Serve"),
		profiletest.S(140, "regexp/syntax.Parse", "regexp.Compile", "regexp.MustCompile", "main.handler.func2@/src/shop/cmd/api/main.go:20", "router/b.Serve"),
	), Source: fstest.MapFS{"cmd/api/main.go": {Data: []byte("package main")}, "main.go": {Data: []byte("package main")}}}, testLimits)
	expect(t, out, StatusFound, "main.handler")
	want := finding.Finding{
		Rule: finding.RuleRegexHot, Service: "shop", Module: module, Function: "main.handler",
		File: "cmd/api/main.go", Line: 20, Stack: []string{"regexp.MustCompile", "main.handler"},
		Fingerprint: out.Findings[0].Fingerprint, Resource: finding.ResourceCPU, Share: 0.2, Samples: 200,
	}
	if !reflect.DeepEqual(out.Findings[0], want) {
		t.Errorf("finding = %+v\nwant %+v", out.Findings[0], want)
	}
}

func TestRecursionDoesNotInflateRegexShare(t *testing.T) {
	out := RegexHot{}.Evaluate(Input{Service: "shop", CPU: cpu(
		profiletest.S(100, "regexp.Compile", "main.walk", "main.walk", "regexp.Compile", "main.walk"),
	)}, testLimits)
	expect(t, out, StatusFound, "main.walk")
	if got := out.Findings[0].Share; got != 0.1 {
		t.Errorf("share = %v, want 0.1", got)
	}
}

func TestFingerprintAcrossServices(t *testing.T) {
	fingerprint := func(service, module, function string) string {
		out := RegexHot{}.Evaluate(Input{Service: service, Module: module, CPU: cpu(
			profiletest.S(200, "regexp.Compile", function, service+"/router.Serve"),
		)}, testLimits)
		if len(out.Findings) != 1 {
			t.Fatalf("%s: %+v", service, out)
		}
		return out.Findings[0].Fingerprint
	}
	if fingerprint("cart", "", "main.handler@/a/main.go:1") == fingerprint("checkout", "", "main.handler@/a/main.go:1") {
		t.Error("main.handler of two services with unknown modules got the same fingerprint")
	}
	if fingerprint("cart", "", "main.handler@/a/main.go:1") != fingerprint("cart", "", "main.handler.func3@/b/main.go:9") {
		t.Error("the fingerprint changed with the line, the path or the closure number")
	}
	library := "example.com/lib/text.Clean@"
	if fingerprint("cart", "example.com/cart", library+"/go/pkg/mod/example.com/lib@v1.2.0/text/c.go:5") !=
		fingerprint("checkout", "", library+"example.com/lib@v1.3.0/text/c.go:8") {
		t.Error("the same library function got different fingerprints")
	}
}

func TestGCPressure(t *testing.T) {
	tests := []struct {
		name    string
		samples []profiletest.Sample
		status  Status
		share   float64
	}{
		{"every kind of work", []profiletest.Sample{
			profiletest.S(100, "runtime.scanobject", "runtime.gcDrain", "runtime.gcBgMarkWorker.func2", "runtime.systemstack", "runtime.gcBgMarkWorker"),
			profiletest.S(100, "runtime.gcDrainN", "runtime.gcAssistAlloc1", "runtime.gcAssistAlloc", "runtime.mallocgc", "main.f"),
			profiletest.S(100, "runtime.(*sweepLocked).sweep", "runtime.sweepone", "runtime.bgsweep"),
		}, StatusFound, 0.3},
		{"assist alone", []profiletest.Sample{profiletest.S(300, "runtime.gcAssistAlloc", "runtime.mallocgc", "main.f")}, StatusFound, 0.3},
		{"write barrier", []profiletest.Sample{profiletest.S(300, "runtime.wbBufFlush1", "runtime.wbBufFlush", "main.f")}, StatusFound, 0.3},
		{"at the threshold", []profiletest.Sample{profiletest.S(250, "runtime.gcBgMarkWorker")}, StatusFound, 0.25},
		{"just below", []profiletest.Sample{profiletest.S(249, "runtime.gcBgMarkWorker")}, StatusClean, 0},
		{"allocation is not collection", []profiletest.Sample{profiletest.S(900, "runtime.mallocgc", "main.f")}, StatusClean, 0},
		{"same name elsewhere", []profiletest.Sample{profiletest.S(900, "main.gcStart")}, StatusClean, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := GCPressure{}.Evaluate(Input{Service: "shop", Module: module, CPU: cpu(tt.samples...)}, testLimits)
			if tt.status == StatusClean {
				expect(t, out, StatusClean)
				return
			}
			expect(t, out, StatusFound, "")
			if got := out.Findings[0].Share; math.Abs(got-tt.share) > 1e-9 {
				t.Errorf("share = %v, want %v", got, tt.share)
			}
		})
	}
}

func TestGCPressureBelongsToTheProcess(t *testing.T) {
	p := cpu(profiletest.S(500, "runtime.gcBgMarkWorker"))
	a := GCPressure{}.Evaluate(Input{Service: "api", Module: module, CPU: p}, testLimits)
	b := GCPressure{}.Evaluate(Input{Service: "worker", Module: module, CPU: p}, testLimits)
	if a.Findings[0].Fingerprint == b.Findings[0].Fingerprint {
		t.Error("two programs of one module share a process-level finding")
	}
}

const concatSource = `package main

import "example.com/dep"

type table[K comparable] struct{ rows []string }

func (t *table[K]) Join() string {
	s := ""
	for _, r := range t.rows {
		s += r
	}
	return s
}

func (t table[K]) Copy() string { return "" }

func outside(a, b string) string {
	s := a + b
	for range 3 {
		_ = s
	}
	return s
}

func constants() string {
	s := ""
	for range 3 {
		s = "a" + "b"
	}
	return s
}

func numbers(n int) int {
	for i := 0; i < 3; i++ {
		n += i
		n = n + 1
	}
	return n
}

func both(a string) string {
	x := a + "once"
	for range 3 {
		x = x + a
	}
	return x
}

func closure(a string) func() string {
	return func() string {
		s := ""
		for range 3 {
			s += a
		}
		return s
	}
}

func literalInLoop(a string) {
	for range 3 {
		defer func() { _ = a + "x" }()
	}
}

func foreign(d dep.T) {
	for range 3 {
		d.A = d.A + d.B
	}
}

func header(a string) {
	for x := a + "1"; len(x) < 9; x += "2" {
	}
	for range a + "3" {
	}
}

func use(any) {}

var handler = func(a string) string {
	for range 3 {
		a += "x"
	}
	return a
}

func init() {
	s := ""
	for range 3 {
		s += s + "i"
	}
}
`

func source() fstest.MapFS {
	return fstest.MapFS{
		"go.mod":       {Data: []byte("module example.com/shop // comment\n")},
		"main.go":      {Data: []byte(concatSource)},
		"broken.go":    {Data: []byte("package main\nfunc {")},
		"main_test.go": {Data: []byte("package main\nfunc onlyInTest() {}\n")},
		"cart/cart.go": {Data: []byte("package cart\n\nfunc Add(xs []string) (s string) {\n\tfor _, x := range xs {\n\t\ts += x\n\t}\n\treturn s\n}\n")},
	}
}

func TestConcatLoopWithCPU(t *testing.T) {
	const file = "@/src/shop/main.go:"
	tests := []struct {
		name   string
		frame  string
		status Status
		want   string
	}{
		{"generic method with a pointer", "main.(*table[...]).Join" + file + "10", StatusFound, "main.(*table).Join"},
		{"another receiver", "main.table[...].Join" + file + "10", StatusInsufficientData, ""},
		{"line of another version", "main.(*table[...]).Join" + file + "400", StatusFound, "main.(*table).Join"},
		{"outside the loop", "main.outside" + file + "18", StatusClean, ""},
		{"outside the loop, no line", "main.outside" + file + "0", StatusClean, ""},
		{"constants", "main.constants" + file + "28", StatusClean, ""},
		{"numbers", "main.numbers" + file + "35", StatusClean, ""},
		{"both, line in the loop", "main.both" + file + "44", StatusFound, "main.both"},
		{"both, line before the loop", "main.both" + file + "42", StatusClean, ""},
		{"closure", "main.closure.func1" + file + "53", StatusFound, "main.closure"},
		{"function around the closure", "main.closure" + file + "53", StatusClean, ""},
		{"literal created in a loop", "main.literalInLoop.func1" + file + "61", StatusClean, ""},
		{"unknown types, on the line", "main.foreign" + file + "67", StatusFound, "main.foreign"},
		{"unknown types, another line", "main.foreign" + file + "400", StatusClean, ""},
		{"loop header, init", "main.header" + file + "72", StatusFound, "main.header"},
		{"loop header, range", "main.header" + file + "74", StatusClean, ""},
		{"package variable", "main.init.func1" + file + "82", StatusFound, "main.init"},
		{"init function", "main.init.0" + file + "90", StatusFound, "main.init.0"},
		{"range over function", "main.both-range1" + file + "44", StatusFound, "main.both"},
		{"package of the module", "example.com/shop/cart.Add@/src/shop/cart/cart.go:5", StatusFound, "example.com/shop/cart.Add"},
		{"trimpath", "main.both@example.com/shop/main.go:44", StatusFound, "main.both"},
		{"function not in the source", "main.gone" + file + "3", StatusInsufficientData, ""},
		{"file not in the source", "main.both@/src/shop/other.go:44", StatusInsufficientData, ""},
		{"test file", "main.onlyInTest@/src/shop/main_test.go:2", StatusInsufficientData, ""},
		{"dependency with the same file name", "example.com/dep.Add@/go/pkg/mod/example.com/dep@v1.0.0/main.go:10", StatusInsufficientData, ""},
		{"standard library", "net/url.(*URL).String@/go/src/net/url/url.go:9", StatusClean, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := cpu(profiletest.S(200, "runtime.mallocgc", "runtime.concatstrings", "runtime.concatstring2", tt.frame, "main.main"))
			var want []string
			if tt.want != "" {
				want = []string{tt.want}
			}
			out := ConcatLoop{}.Evaluate(Input{Service: "shop", CPU: p, Source: source()}, testLimits)
			expect(t, out, tt.status, want...)
		})
	}
}

func TestConcatLoopChoosesTheRightCode(t *testing.T) {
	files := fstest.MapFS{
		"go.mod": {Data: []byte("module example.com/shop\n")},
		"main.go": {Data: []byte(`package main

func forInit(a string) {
	for x := a + "1"; len(x) < 9; {
	}
}

func literal(a string) func() {
	return func() {
		for range 3 {
			a = a + first(func() bool {
				_ = 1
				return true
			},
				func() string {
					t := a + "y"
					return t
				})
		}
	}
}
`)},
		"cart/cart.go":  {Data: []byte("package cart\n\nfunc Add(xs []string) (s string) {\n\tfor _, x := range xs {\n\t\ts += x\n\t}\n\treturn s\n}\n")},
		"cart/gen.go":   {Data: []byte("//go:build ignore\n\npackage main\n\nfunc Total(a string) (s string) {\n\tfor range 3 {\n\t\ts += a\n\t}\n\treturn s\n}\n")},
		"os_linux.go":   {Data: []byte("package main\n\nfunc platform(a string) (s string) {\n\tfor range 3 {\n\t\ts += a\n\t}\n\treturn s\n}\n")},
		"os_windows.go": {Data: []byte("package main\n\nfunc platform(a string) string { return a + a }\n")},
	}
	tests := []struct {
		name, frame string
		status      Status
		want        []string
	}{
		{"loop initialization runs once", "main.forInit@/src/main.go:4", StatusClean, nil},
		{"smallest expression on the line", "main.literal.func1.2@/src/main.go:16", StatusClean, nil},
		{"larger expression around it", "main.literal.func1@/src/main.go:13", StatusFound, []string{"main.literal"}},
		{"file of the platform", "main.platform@/src/os_linux.go:5", StatusFound, []string{"main.platform"}},
		{"file of another platform", "main.platform@/src/os_windows.go:3", StatusClean, nil},
		{"file of another platform, old line", "main.platform@/src/os_windows.go:90", StatusClean, nil},
		{"another package in the directory", "example.com/shop/cart.Total@/src/cart/cart.go:7", StatusInsufficientData, nil},
		{"nested module in the module cache", "example.com/shop/cart.Add@/go/pkg/mod/example.com/shop/cart@v1.0.0/cart.go:5", StatusInsufficientData, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := cpu(profiletest.S(200, "runtime.concatstring2", tt.frame))
			expect(t, ConcatLoop{}.Evaluate(Input{Service: "shop", CPU: p, Source: files}, testLimits), tt.status, tt.want...)
		})
	}
}

func TestConcatLoopThresholdAndSource(t *testing.T) {
	const join = "main.(*table[...]).Join@/src/shop/main.go:10"
	in := Input{Service: "shop", Module: module, Source: source()}
	in.CPU = cpu(profiletest.S(50, "runtime.concatstring3", join))
	expect(t, ConcatLoop{}.Evaluate(in, testLimits), StatusFound, "main.(*table).Join")
	in.CPU = cpu(profiletest.S(49, "runtime.concatstring3", join))
	expect(t, ConcatLoop{}.Evaluate(in, testLimits), StatusClean)
	in.CPU = cpu(profiletest.S(500, join)) // CPU of the line, but not of concatenating
	expect(t, ConcatLoop{}.Evaluate(in, testLimits), StatusClean)
	in.CPU, in.Source = cpu(profiletest.S(500, "runtime.concatstring3", join)), nil
	expect(t, ConcatLoop{}.Evaluate(in, testLimits), StatusInsufficientData)
}

func TestConcatLoopWithHeap(t *testing.T) {
	heap := func(bytes int64, stack ...string) *pprof.Profile {
		return profiletest.Heap(
			profiletest.Sample{Count: 100, Bytes: bytes, Stack: stack},
			profiletest.Sample{Count: 100, Bytes: 1000 - bytes, Stack: []string{"main.work@/src/shop/work.go:1"}},
		)
	}
	const file = "@/src/shop/main.go:"
	tests := []struct {
		name    string
		profile *pprof.Profile
		status  Status
		want    []string
	}{
		{"runtime frames hidden", heap(200, "main.(*table[...]).Join"+file+"10"), StatusFound, []string{"main.(*table).Join"}},
		{"runtime frames shown", heap(200, "runtime.concatstring2", "main.(*table[...]).Join"+file+"10"), StatusFound, []string{"main.(*table).Join"}},
		{"just below", heap(49, "main.(*table[...]).Join"+file+"10"), StatusClean, nil},
		{"another line of the function", heap(200, "main.(*table[...]).Join"+file+"8"), StatusClean, nil},
		{"unknown types prove nothing", heap(200, "main.foreign"+file+"67"), StatusClean, nil},
		{"outside the loop", heap(200, "main.outside"+file+"18"), StatusClean, nil},
		{"allocation in the standard library", heap(200, "strings.Clone", "main.(*table[...]).Join"+file+"10"), StatusClean, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := ConcatLoop{}.Evaluate(Input{Service: "shop", Heap: tt.profile, Source: source()}, testLimits)
			expect(t, out, tt.status, tt.want...)
		})
	}
}

func TestConcatLoopReportsCodeOnce(t *testing.T) {
	const join = "main.(*table[...]).Join@/src/shop/main.go:10"
	in := Input{
		Service: "shop", Source: source(),
		CPU:  cpu(profiletest.S(200, "runtime.concatstring2", join)),
		Heap: profiletest.Heap(profiletest.Sample{Count: 200, Bytes: 200, Stack: []string{join}}),
	}
	out := ConcatLoop{}.Evaluate(in, testLimits)
	expect(t, out, StatusFound, "main.(*table).Join")
	if f := out.Findings[0]; f.Resource != finding.ResourceCPU || f.Module != module || f.File != "main.go" || f.Line != 10 {
		t.Errorf("unexpected finding: %+v", f)
	}
	in.CPU = nil
	alone := ConcatLoop{}.Evaluate(in, testLimits)
	expect(t, alone, StatusFound, "main.(*table).Join")
	if alone.Findings[0].Fingerprint != out.Findings[0].Fingerprint {
		t.Error("CPU and heap give different fingerprints to the same code")
	}
}

func TestRulesArePure(t *testing.T) {
	in := Input{Service: "shop", Source: source(), CPU: cpu(
		profiletest.S(100, "regexp.Compile", "main.a@a.go:1"),
		profiletest.S(100, "regexp.Compile", "main.b@b.go:1"),
		profiletest.S(100, "regexp.Compile", "main.a@a.go:2"),
		profiletest.S(100, "runtime.concatstring2", "main.both@main.go:44"),
	)}
	for _, r := range All() {
		first := r.Evaluate(in, testLimits)
		for range 20 {
			if again := r.Evaluate(in, testLimits); !reflect.DeepEqual(first, again) {
				t.Fatalf("%s changed: %+v, then %+v", r.ID(), first, again)
			}
		}
	}
}

func TestConcatLoopAccumulation(t *testing.T) {
	for _, tc := range []struct {
		statement string
		grows     bool
	}{
		{"x += y", true},
		{"x = (x) + y + y", true},
		{"x = y + x", true},
		{"a.text += y", true},
		{"a.text = a.text + y", true},
		{"a.text = y + a.text", true},
		{"m[k] += y", true},
		{"m[k+y] = m[k+y] + x", true},
		{"global += y", true},
		{"m[k] = m[k] + y", true},
		{"m[k] = y + m[k]", true},
		{"x, y = y, k + x", false},
		{"x, y = y, y + y", true},
		{"x = k + y", false},
		{"_ = m[k + y]", false},
		{"a.text = b.text + y", false},
		{"m[k] = m[y] + y", false},
		{"x := k; x += y", false},
		{"x = x[:1] + y", false},
	} {
		t.Run(tc.statement, func(t *testing.T) {
			code := `package main
type row struct{ text string }
func join(x,y,k string,a,b row,m map[string]string) {
 for range 10 {
  ` + tc.statement + `
 }
}
var global string`
			files := fstest.MapFS{"main.go": {Data: []byte(code)}}
			const frame = "main.join@main.go:5"
			for _, in := range []Input{
				{CPU: cpu(profiletest.S(200, "runtime.concatstring2", frame))},
				{Heap: profiletest.Heap(profiletest.Sample{Count: 200, Bytes: 500, Stack: []string{frame}})},
			} {
				in.Source = files
				got := ConcatLoop{}.Evaluate(in, testLimits)
				if tc.grows {
					expect(t, got, StatusFound, "main.join")
				} else {
					expect(t, got, StatusClean)
				}
			}
		})
	}
}

func TestConcatLoopMultiline(t *testing.T) {
	for _, tc := range []struct {
		name, statement string
		independentLine int
	}{
		{"append", `x = x +
    item +
    "\n"`, 0},
		{"prepend", `x = item +
    "\n" +
    x`, 0},
		{"compound", `x += item +
    item +
    "\n"`, 0},
		{"argument", `x = x + wrap(
    item + "\n",
    ) + item`, 5},
		{"key", `x = x + m[
    item + "\n"] +
    item`, 5},
	} {
		code := `package main
func join(x, item string, m map[string]string, wrap func(string) string) {
 for range 10 {
  ` + tc.statement + `
 }
}`
		files := fstest.MapFS{"main.go": {Data: []byte(code)}}
		for line := 4; line <= 6; line++ {
			frame := "main.join@main.go:" + strconv.Itoa(line)
			for name, in := range map[string]Input{
				"cpu":  {CPU: cpu(profiletest.S(200, "runtime.concatstring3", frame))},
				"heap": {Heap: profiletest.Heap(profiletest.Sample{Count: 200, Bytes: 500, Stack: []string{frame}})},
			} {
				t.Run(tc.name+"/"+name+"/"+strconv.Itoa(line), func(t *testing.T) {
					in.Source = files
					got := ConcatLoop{}.Evaluate(in, testLimits)
					if line == tc.independentLine {
						expect(t, got, StatusClean)
					} else {
						expect(t, got, StatusFound, "main.join")
					}
				})
			}
		}
	}
}
