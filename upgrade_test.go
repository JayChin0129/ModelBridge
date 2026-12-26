package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestExplicitProjectAuthorization(t *testing.T) {
	_, _ = fixture(t)
	old := reservedRoots
	t.Cleanup(func() { reservedRoots = old })
	reservedRoots = append(reservedRoots, "D:\\Restricted")
	if protected(`D:\Projects\SampleApp`) || !protected(`d:\restricted`) || !protected(home) {
		t.Fatal("unexpected reserved path policy")
	}
	dir := filepath.Join(t.TempDir(), "SampleApp")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cfg, err := readConfig()
	if err != nil {
		t.Fatal(err)
	}
	task := Task{Read: []string{"demo.go"}}
	check := func(want bool) {
		t.Helper()
		_, err := cfg.resolve("SampleApp", task)
		if (err == nil) != want {
			t.Fatalf("expected authorized=%t, got %v", want, err)
		}
	}
	check(false)
	for _, step := range []struct {
		op, arg string
		want    bool
	}{{"add", dir, true}, {"disable", "SampleApp", false}, {"enable", "SampleApp", true}, {"remove", "SampleApp", false}} {
		if err := projectCLI(cfg, []string{step.op, step.arg}); err != nil {
			t.Fatal(err)
		}
		cfg, err = readConfig()
		if err != nil {
			t.Fatal(err)
		}
		check(step.want)
	}
}

func TestProjects(t *testing.T) {
	s, a := fixture(t)
	c, e := readConfig()
	if e != nil {
		t.Fatal(e)
	}
	p, _ := newProject(a.Workspace, c.Model)
	p.Name = "demo"
	p.Write = []string{"ui/"}
	p.Deny = []string{"ui/internal/"}
	q, _ := newProject(t.TempDir(), c.Model)
	q.Name = "second"
	c.Projects = []Project{p, q}
	if e = persist(c); e != nil {
		t.Fatal(e)
	}
	if _, e = c.resolve("demo", a); e == nil {
		t.Fatal("write outside")
	}
	if _, e = c.resolve("second", a); e == nil {
		t.Fatal("cross project")
	}
	a.Write = []string{"ui/internal/test.js"}
	if _, e = c.resolve("demo", a); e == nil {
		t.Fatal("deny")
	}
	a.Write = []string{"ui/app.js"}
	t.Chdir(a.Workspace)
	cfg, e := c.resolve("", a)
	if e != nil || cfg.current.ID != p.ID {
		t.Fatal(e)
	}
	if _, e = c.resolve(q.ID, Task{}); e == nil {
		t.Fatal("cwd escape")
	}
	if e = projectCLI(c, []string{"disable", "demo"}); e != nil {
		t.Fatal(e)
	}
	if (&Job{cfg: cfg, t: a}).authorized() {
		t.Fatal("revocation")
	}
	s.cfg = cfg
}
func TestAtomicEdits(t *testing.T) {
	_, a := fixture(t)
	w := a.Workspace
	a.Read = []string{"a.ts", "b.js"}
	a.Write = a.Read
	a.Tests = nil
	src := "\ufeff" + strings.Repeat("// abc\r\n", 12000) + "export function sum(){return 1}\r\n"
	os.WriteFile(filepath.Join(w, "a.ts"), []byte(src), 0600)
	os.WriteFile(filepath.Join(w, "b.js"), []byte("x y"), 0600)
	b, e := capture(a, "code", Config{Workspace: w})
	if e != nil {
		t.Fatal(e)
	}
	j := Job{before: b, after: maps.Clone(b), t: a}
	tool := func(n string, v M) (string, error) {
		var c call
		c.Function.Name = n
		c.Function.Args = data(v)
		return j.tool(w, c)
	}
	if z, e := tool("read_range", M{"path": "a.ts", "start": 12001, "end": 12001}); e != nil || !strings.Contains(z, "sum") {
		t.Fatal(z, e)
	}
	if z, e := tool("get_file_outline", M{"path": "a.ts"}); e != nil || !strings.Contains(z, "12001") {
		t.Fatal(z, e)
	}
	if _, e := tool("replace_text", M{"path": "a.ts", "old_text": "abc", "new_text": "X"}); e == nil {
		t.Fatal("duplicate")
	}
	v := "Z"
	edits := []Edit{{"b.js", "x", &v}, {"b.js", "y", &v}, {"a.ts", "return 1", &v}}
	if _, e := j.patch(w, append(edits, Edit{"c", "z", &v})); e == nil || read(t, filepath.Join(w, "b.js")) != "x y" {
		t.Fatal("partial")
	}
	if _, e := tool("apply_patch", M{"edits": edits}); e != nil || j.after["a.ts"].Text != strings.Replace(src, "return 1", "Z", 1) || j.after["b.js"].Text != "Z Z" {
		t.Fatal(e)
	}
	os.WriteFile(filepath.Join(w, "b.js"), []byte("user"), 0600)
	if _, e := j.patch(w, []Edit{{"b.js", "Z Z", &v}}); e == nil {
		t.Fatal("stale")
	}
	os.WriteFile(filepath.Join(w, "a.ts"), []byte{255, 254, 0}, 0600)
	if _, e = capture(a, "code", Config{Workspace: w}); e == nil {
		t.Fatal("encoding")
	}
}
func TestPresets(t *testing.T) {
	s, a := fixture(t)
	for _, x := range presets {
		if x == "node-test" {
			continue
		}
		t.Run(x, func(t *testing.T) {
			b := snapshot{}
			switch x {
			case "typescript":
				b["tsconfig.json"] = file{`{"compilerOptions":{"strict":true,"target":"ES2022","types":[]},"include":["a.ts"]}`, true}
				b["a.ts"] = file{"const a: number=5", true}
			case "vite":
				b["index.html"] = file{"<html><body>fixture</body></html>", true}
			case "vitest":
				b["a.test.js"] = file{"import { test,expect } from 'vitest';test('a',()=>expect(2+3).toBe(5))", true}
			default:
				b["go.mod"] = file{"module demo\n\ngo 1.25\n", true}
				b["sum_test.go"] = file{"package demo\n\nimport \"testing\"\n\nfunc TestSum(t *testing.T) {\n\tif 1+2 != 3 {\n\t\tt.Fatal(1)\n\t}\n}\n", true}
			}
			cfg := s.cfg
			if jsTool[x] != "" {
				cfg.Workspace, _ = filepath.Abs(".tools/v02")
				if !capable(x, cfg.Workspace) {
					t.Skip("npm ci in .tools/v02 needed")
				}
			}
			j := Job{before: b, after: b, cfg: cfg, t: a, record: filepath.Join(home, "preset.usage")}
			if z := oneTest(context.Background(), &j, s.ask, x); z != "passed" {
				t.Fatal(z, j.feedback)
			}
		})
	}
}
func TestRepairCap(t *testing.T) {
	s, a := fixture(t)
	p := filepath.Join(a.Workspace, "test.cjs")
	os.WriteFile(p, []byte("throw Error('expected 3 actual 4')"), 0600)
	a.Write = []string{"Settings.cjs"}
	n := 0
	feedback := false
	client = &http.Client{Transport: fake(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), "expected 3 actual 4") {
			feedback = true
		}
		n++
		if n == 1 {
			return response("create_file", "Settings.cjs", "module.exports=1"), nil
		}
		return response("", "", ""), nil
	})}
	if _, e := s.start("code", a); e != nil {
		t.Fatal(e)
	}
	s.wg.Wait()
	r := s.lookup(a.ID).status()
	if r.State != "handoff" || r.Repairs != 2 || !feedback || n != 4 {
		t.Fatal(r, n, feedback)
	}
	if strings.Contains(extract("Error password=veryprivate\nError sk-"+"xxxxxxxxxxxxxx", "."), "private") {
		t.Fatal("leak")
	}
}
func TestQueue(t *testing.T) {
	s, a := fixture(t)
	a.Tests = nil
	a.Write = nil
	s.cfg.Concurrency = 2
	var activeCount, peak atomic.Int32
	gate := make(chan struct{}, 2)
	client = &http.Client{Transport: fake(func(r *http.Request) (*http.Response, error) {
		n := activeCount.Add(1)
		defer activeCount.Add(-1)
		for m := peak.Load(); n > m && !peak.CompareAndSwap(m, n); m = peak.Load() {
		}
		if n <= 2 {
			select {
			case gate <- struct{}{}:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		return response("", "", ""), nil
	})}
	for i := range 5 {
		a.ID = fmt.Sprint(i)
		if _, e := s.start("review", a); e != nil {
			t.Fatal(e)
		}
	}
	s.lookup("4").cancel()
	for range 4 {
		select {
		case <-gate:
		case <-time.After(time.Second * 8):
			t.Fatal("timeout")
		}
	}
	s.wg.Wait()
	if peak.Load() > 2 || s.lookup("4").status().State != "cancelled" {
		t.Fatal("cancel or concurrency")
	}
	client = &http.Client{Transport: fake(func(r *http.Request) (*http.Response, error) { return response("", "", ""), nil })}
	for i := 5; i < 70; i++ {
		a.ID = fmt.Sprint(i)
		if _, e := s.start("review", a); e != nil {
			t.Fatal(e)
		}
		s.wg.Wait()
		if s.lookup(a.ID).status().State != "success" {
			t.Fatal(i)
		}
	}
	entries, _ := filepath.Glob(filepath.Join(home, "job-*"))
	if len(entries) > 0 {
		t.Fatal(entries)
	}
}
func TestChildCleanup(t *testing.T) {
	d := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, program("node"), "-e", `require('child_process').spawn(process.execPath,['-e',"require('fs').writeFileSync('ready','ok');setTimeout(()=>require('fs').writeFileSync('orphan','leak'),1800)"],{stdio:'ignore'});setInterval(()=>{},2000)`)
	cmd.Dir = d
	cmd.Env = env()
	if runTree(cmd) == nil || ctx.Err() == nil {
		t.Fatal("timeout")
	}
	if read(t, filepath.Join(d, "ready")) != "ok" {
		t.Fatal("child not started")
	}
	time.Sleep(1200 * time.Millisecond)
	if !isMissing(filepath.Join(d, "orphan")) {
		t.Fatal("child survived")
	}
}
func TestUsageFilter(t *testing.T) {
	fixture(t)
	now := time.Now()
	for i, p := range []string{"A", "B", "A"} {
		r := Report{Project: p, Started: now.Add(-time.Duration(i) * time.Hour), Input: 100, Hits: 50, Calls: 1, EstimatedUSD: []float64{.1, .2}, State: "generated"}
		j := Job{report: r, record: filepath.Join(home, fmt.Sprint(i)+".usage")}
		if !j.save() {
			t.Fatal("save")
		}
	}
	z := totals(Config{CNYPerUSD: 7}, now.Add(-90*time.Minute), "A")
	if z["tasks"] != 1 || z["cache_hit_rate"] != .5 || z["known_estimated_cny_range"].([]float64)[0] < .69 {
		t.Fatal(z)
	}
}
func TestDependencyChangeBlocksOtherTask(t *testing.T) {
	s, a := fixture(t)
	a.Tests = nil
	a.Read = []string{"dep.js", "view.js"}
	a.Write = []string{"dep.js"}
	for _, p := range a.Read {
		if err := os.WriteFile(filepath.Join(a.Workspace, p), []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	create := func(p string) *Job {
		a.Write = []string{p}
		b, e := capture(a, "code", s.cfg)
		if e != nil {
			t.Fatal(e)
		}
		j := &Job{cfg: s.cfg, t: a, before: b, after: maps.Clone(b), reviewed: true, record: filepath.Join(home, p+".usage"), report: Report{State: "generated", Files: []string{p}}}
		j.after[p] = file{"new", true}
		return j
	}
	one, two := create("dep.js"), create("view.js")
	if err := apply(context.Background(), one, digest(one.before, one.after), s.ask); err != nil {
		t.Fatal(err)
	}
	if err := apply(context.Background(), two, digest(two.before, two.after), s.ask); err == nil || err.Error() != "source_changed" || read(t, filepath.Join(a.Workspace, "view.js")) != "original" {
		t.Fatal("dependency conflict", err)
	}
}
func TestUnknownAndUnapproved(t *testing.T) {
	_, a := fixture(t)
	c, _ := readConfig()
	if _, e := c.resolve("unregistered", a); e == nil {
		t.Fatal("unknown project accepted")
	}
	p, e := newProject(a.Workspace, c.Model)
	if e != nil {
		t.Fatal(e)
	}
	a.Tests = []string{"go-test"}
	if policy(p, a) || validTests([]string{"node-test --eval"}) {
		t.Fatal("test policy")
	}
}
