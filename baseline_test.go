package main

import (
	"context"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestOriginalTestRepair(t *testing.T) {
	s, a := fixture(t)
	a.Write = []string{"Settings.cjs"}
	original := "// LOCAL_CASE_ONLY\nconst double=require('./Settings.cjs'); if(double(3)!==6)throw Error('expected 6 for three');\n"
	path := filepath.Join(a.Workspace, "test.cjs")
	if e := os.WriteFile(path, []byte(original), 0600); e != nil {
		t.Fatal(e)
	}
	prompts := 0
	s.ask = func(msg string) bool {
		prompts++
		if !strings.Contains(msg, "原有测试验收") {
			t.Error("wrong stage")
		}
		preview, err := s.review(DiffQuery{ID: a.ID})
		if err != nil || preview["stage"] != "original_tests" || preview["digest"] != nil {
			t.Error("incorrect preview", err)
		}
		return true
	}
	seq := []*http.Response{response("create_file", "Settings.cjs", "module.exports=n=>n+2"), response("", "", ""), response("edit_file", "Settings.cjs", "module.exports=n=>n*2"), response("", "", "")}
	sawFailure := false
	client = &http.Client{Transport: fake(func(req *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(req.Body)
		if strings.Contains(string(raw), "LOCAL_CASE_ONLY") {
			t.Error("local fixture disclosed")
		}
		if strings.Contains(string(raw), "Failure stage: original tests") && strings.Contains(string(raw), "expected 6") {
			sawFailure = true
		}
		if len(seq) == 0 {
			return nil, denied
		}
		r := seq[0]
		seq = seq[1:]
		return r, nil
	})}
	if _, e := s.start("code", a); e != nil {
		t.Fatal(e)
	}
	s.wg.Wait()
	j := s.lookup(a.ID)
	r := j.status()
	if !sawFailure || prompts != 2 || r.Repairs != 1 || r.State != "success" || r.Baseline != "passed" || r.Test != "passed" || r.FailedPreset != "" {
		t.Fatal(r, prompts, sawFailure)
	}
	if read(t, path) != original || !isMissing(filepath.Join(a.Workspace, "Settings.cjs")) {
		t.Fatal("original workspace changed")
	}
	for _, k := range []string{"read_file", "read_range", "search_text", "get_file_outline", "list_directory", "get_diff", "search_code"} {
		var c call
		c.Function.Name = k
		args := M{"path": "test.cjs"}
		if k == "read_range" {
			args["start"] = 1
			args["end"] = 2
		}
		if k == "search_text" || k == "search_code" {
			args = M{"query": "LOCAL_CASE_ONLY"}
		}
		if k == "list_directory" || k == "get_diff" {
			args = M{}
		}
		c.Function.Args = data(args)
		got, _ := j.tool("", c)
		if strings.Contains(got, "LOCAL_CASE_ONLY") || strings.Contains(got, "test.cjs") {
			t.Fatal(k, got)
		}
	}
	if _, e := s.review(DiffQuery{ID: a.ID}); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, []byte(original+"// user change\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := apply(context.Background(), j, digest(j.before, j.after), func(string) bool { return true }); e == nil || e.Error() != "source_changed" || !isMissing(filepath.Join(a.Workspace, "Settings.cjs")) {
		t.Fatal("stale validation", e)
	}
}

func TestIndependentGate(t *testing.T) {
	s, a := fixture(t)
	original := "const f=require('./Settings.cjs'); require('node:assert/strict').equal(f(2),4);\n"
	extra := "require('node:assert/strict').equal(f(3),6);\n"
	before := snapshot{"test.cjs": {original, true}, "Settings.cjs": {}}
	j := &Job{cfg: s.cfg, t: a, before: before, after: maps.Clone(before), record: filepath.Join(home, "gate.usage"), report: Report{ID: a.ID, OriginalPresets: baselinePresets(a, before)}}
	s.jobs[a.ID] = j
	defer delete(s.jobs, a.ID)
	j.after["Settings.cjs"] = file{"module.exports=n=>n+2", true}
	j.after["test.cjs"] = file{original + extra, true}
	var calls int
	approveTest := func(msg string) bool {
		calls++
		r, err := s.review(DiffQuery{ID: a.ID})
		if err != nil || r["digest"] != nil {
			t.Error("preview", err)
			return false
		}
		_, patch, ok := strings.Cut(msg, patchSeparator)
		if !ok || r["diff"] != patch || strings.Contains(patch, "f(3)") != (calls%2 == 0) {
			t.Error("wrong snapshot")
		}
		return true
	}
	run := func() string { return runTest(context.Background(), j, approveTest) }
	if run() != "failed" || calls != 2 || j.report.Baseline != "passed" || j.report.FailedPreset != "node-test" {
		t.Fatal(calls, j.report)
	}
	// A fix for the second case that breaks the original must fail before draft validation.
	j.after["Settings.cjs"] = file{"module.exports=n=>6", true}
	if run() != "failed" || calls != 3 || j.report.Baseline != "failed" {
		t.Fatal(calls, j.report)
	}
	calls = 0
	j.after["Settings.cjs"] = file{"module.exports=n=>n*2", true}
	if run() != "passed" || calls != 2 || j.report.Baseline != "passed" || j.report.FailedPreset != "" {
		t.Fatal(calls, j.report)
	}
	if runTest(context.Background(), j, func(string) bool { return false }) != "denied" || j.report.Baseline != "denied" {
		t.Fatal("denial ignored")
	}
	if j.after["test.cjs"].Text != original+extra || before["test.cjs"].Text != original {
		t.Fatal("mutated snapshot")
	}
}

func TestBaselineSelection(t *testing.T) {
	a := Task{Tests: []string{"go-test", "go-vet", "node-test", "vitest", "typescript"}, Read: []string{"x_test.go", "src/x.spec.ts", "go.mod", "test.cjs", "index.ts"}}
	before := snapshot{"go.mod": {"module demo", true}, "test.cjs": {}, "src/x.spec.ts": {"test('old')", true}, "x_test.go": {"package x", true}}
	if got := baselinePresets(a, before); !slices.Equal(got, []string{"go-test", "vitest"}) {
		t.Fatal(got)
	}
	if baselinePresets(a, snapshot{"test.cjs": {"  \n", true}, "tests/util.js": {"helper", true}}) != nil {
		t.Fatal("false verification")
	}
	after := maps.Clone(before)
	after["src/x.spec.ts"] = file{"new", true}
	after["x_test.go"] = file{"draft", true}
	after["index.ts"] = file{"code", true}
	after["test.cjs"] = file{"new", true}
	base, separate := originalTests(before, after)
	if !separate || base["test.cjs"].Exists || base["index.ts"] != after["index.ts"] || base["src/x.spec.ts"] != before["src/x.spec.ts"] || base["x_test.go"] != before["x_test.go"] {
		t.Fatal(base)
	}
}
func TestOriginalGoAndVitest(t *testing.T) {
	s, a := fixture(t)
	for _, name := range []string{"go-test", "vitest"} {
		t.Run(name, func(t *testing.T) {
			cfg := s.cfg
			before := snapshot{}
			var path, extra string
			if name == "go-test" {
				path = "calc_test.go"
				before["go.mod"] = file{"module demo\n\ngo 1.25\n", true}
				before["calc.go"] = file{"package demo\nfunc twice(x int)int{return x*2}\n", true}
				before[path] = file{"package demo\nimport \"testing\"\nfunc TestBase(t *testing.T){if twice(2)!=4{t.Fatal(2)}}\n", true}
				extra = "func TestAdded(t *testing.T){if twice(5)!=10{t.Fatal(5)}}\n"
			} else {
				cfg.Workspace, _ = filepath.Abs(".tools/v02")
				if !capable(name, cfg.Workspace) {
					t.Fatal("missing fixture dependencies")
				}
				path = "calc.test.js"
				before["calc.js"] = file{"export const twice=x=>x*2", true}
				before[path] = file{"import {test,expect} from 'vitest';import {twice} from './calc.js';test('base',()=>expect(twice(2)).toBe(4));\n", true}
				extra = "test('added',()=>expect(twice(5)).toBe(10));\n"
			}
			task := a
			task.Tests = []string{name}
			after := maps.Clone(before)
			after[path] = file{before[path].Text + extra, true}
			j := Job{cfg: cfg, t: task, before: before, after: after, record: filepath.Join(home, name+".usage"), report: Report{OriginalPresets: baselinePresets(task, before)}}
			var count int
			check := func(msg string) bool { count++; return strings.Contains(msg, strings.TrimSpace(extra)) == (count == 2) }
			if r := runTest(context.Background(), &j, check); r != "passed" || count != 2 || j.report.Baseline != "passed" {
				t.Fatal(name, r, count, j.feedback)
			}
		})
	}
}
func TestNoTestOnlyRepair(t *testing.T) {
	s, a := fixture(t)
	a.Write = []string{"test.cjs"}
	seq := []*http.Response{response("create_file", "test.cjs", "throw Error('bad assertion')"), response("", "", "")}
	client = &http.Client{Transport: fake(func(req *http.Request) (*http.Response, error) {
		if len(seq) == 0 {
			t.Error("unnecessary model request")
			return nil, denied
		}
		r := seq[0]
		seq = seq[1:]
		return r, nil
	})}
	if _, e := s.start("test", a); e != nil {
		t.Fatal(e)
	}
	s.wg.Wait()
	r := s.lookup(a.ID).status()
	if r.State != "handoff" || r.Baseline != "none" || r.Test != "failed" || r.Repairs != 0 || r.Calls != 2 {
		t.Fatal(r)
	}
}
