package main

import (
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDraftRecovery(t *testing.T) {
	s, a := fixture(t)
	src := "module.exports = n => n*2"
	test := "require('node:assert/strict').equal(require('./Settings.cjs')(3),6)"
	seq := []*http.Response{
		response("create_file", "Settings.cjs", src),
		response("create_file", "test.cjs", "throw Error('draft')"),
		response("create_file", "test.cjs", test),
		response("edit_file", "test.cjs", test),
		response("", "", ""),
	}
	calls := 0
	client = &http.Client{Transport: fake(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		calls++
		if calls == 4 && !strings.Contains(string(body), "file_exists") {
			t.Error("missing correction message")
		}
		if len(seq) == 0 {
			return nil, denied
		}
		res := seq[0]
		seq = seq[1:]
		return res, nil
	})}
	if _, e := s.start("code", a); e != nil {
		t.Fatal(e)
	}
	s.wg.Wait()
	j := s.lookup(a.ID)
	r := j.status()
	if r.State != "success" || r.Test != "passed" || r.Corrections != 1 || r.Calls != 5 {
		t.Fatal(r)
	}
	if _, e := os.Stat(filepath.Join(a.Workspace, "test.cjs")); !os.IsNotExist(e) {
		t.Fatal("main changed")
	}
	seq = []*http.Response{response("edit_file", "test.cjs", test+";\nrequire('node:assert/strict').equal(require('./Settings.cjs')(4),8)"), response("", "", "")}
	next, e := s.revise(Revision{ID: a.ID, Guidance: "add a test"})
	if e != nil {
		t.Fatal(e)
	}
	s.wg.Wait()
	if v := s.lookup(next.ID).status(); v.Test != "passed" || v.State != "success" {
		t.Fatal(v)
	}
}
func TestOriginalAssertionsAndRepairFrozen(t *testing.T) {
	_, a := fixture(t)
	base := "assert.equal(2+3,5)\n"
	p := "test.cjs"
	if e := os.WriteFile(filepath.Join(a.Workspace, p), []byte(base), 0600); e != nil {
		t.Fatal(e)
	}
	before := snapshot{p: {base, true}}
	j := Job{t: a, before: before, after: maps.Clone(before)}
	change := func(text string) error { _, e := j.saveEdits(a.Workspace, snapshot{p: {text, true}}); return e }
	if change(base+"draft\n") != nil || change(base+"corrected\n") != nil {
		t.Fatal("cannot revise own draft")
	}
	if change("assert.ok(true)\n") == nil {
		t.Fatal("original assertion removed")
	}
	j.repairing = true
	if change(base+"other\n") == nil {
		t.Fatal("test changed after failure")
	}
	if read(t, filepath.Join(a.Workspace, p)) != base+"corrected\n" {
		t.Fatal("disk mismatch")
	}
}
func TestNoFalseSuccess(t *testing.T) {
	s, a := fixture(t)
	a.Tests = nil
	seq := []*http.Response{response("create_file", "Settings.cjs", "one"), response("create_file", "Settings.cjs", "two"), response("", "", "")}
	client = &http.Client{Transport: fake(func(*http.Request) (*http.Response, error) {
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
	if r := s.lookup(a.ID).status(); r.State != "handoff" || r.Changed != 1 {
		t.Fatal(r)
	}
}
