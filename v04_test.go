package main

import (
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInitScopeAndSkill(t *testing.T) {
	_, a := fixture(t)
	c, err := readConfig()
	if err != nil {
		t.Fatal(err)
	}
	i, err := planInit(c, a.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	if i.commitProject(c) == nil {
		t.Fatal("missing consent")
	}
	for _, v := range []string{"", "./,src/", "../x", ".env", "secrets/", "src/*.js", "D:/other/"} {
		if i.setScope(v, false) == nil {
			t.Fatal(v)
		}
	}
	if i.setScope("src/", true) == nil {
		t.Fatal("missing test entry")
	}
	if i.setScope("src/, tests/", false) != nil || i.commitProject(c) != nil {
		t.Fatal("setup")
	}
	if i.commitProject(c) == nil {
		t.Fatal("stale config")
	}
	c, _ = readConfig()
	if !c.Lean || len(c.Projects) != 1 || len(c.Projects[0].Tests) != 0 || allowed("index.js", c.Projects[0].Read) {
		t.Fatal(c)
	}
	again, err := planInit(c, a.Workspace)
	if err != nil || !again.existing || again.setScope("./", false) == nil || again.commitProject(c) != nil {
		t.Fatal(err)
	}
	if _, err := installSkill(i.project); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(a.Workspace, ".agents", "skills", "modelbridge", "SKILL.md")
	if !strings.Contains(read(t, path), "deepseek_delegate") {
		t.Fatal("missing Skill")
	}
	if os.WriteFile(path, []byte("mine"), 0600) != nil {
		t.Fatal("fixture")
	}
	if _, err := installSkill(i.project); err != nil || read(t, path) != "mine" {
		t.Fatal("overwrote Skill")
	}
	c.Projects[0].Enabled = false
	if _, err := planInit(c, a.Workspace); err == nil {
		t.Fatal("disabled project")
	}
}

func TestNativeDialogsOffline(t *testing.T) {
	// Operate only on the in-memory test plan, before either window becomes visible.
	i := initPlan{scope: "src/", project: Project{Root: "D:\\Demo"}}
	saw := false
	err := openWizard(&i, func(h uintptr) {
		saw = true
		defer endDialog.Call(h, 2)
		if windows.UTF16ToString(readField(h, idScope)) != "src/" {
			t.Error("scope")
		}
		v, _, _ := itemMsg.Call(h, idAllow, 0xf0, 0, 0)
		if v != 0 {
			t.Error("preauthorized")
		}
		mask, _, _ := itemMsg.Call(h, idKey, 0xd2, 0, 0)
		if mask == 0 {
			t.Error("unmasked")
		}
	})
	if err == nil || !saw || i.key != nil {
		t.Fatal("cancel failed", err)
	}
	saw = false
	ok := showApproval(approvalContent{"approval\ncheck", "+ 中文\n- A", func(h uintptr) {
		defer endDialog.Call(h, 2)
		saw = strings.Contains(windows.UTF16ToString(readField(h, 102)), "中文")
	}})
	if !saw || ok {
		t.Fatal("preview or refusal failed")
	}
}
func TestDiffPagesAndDelta(t *testing.T) {
	s, _ := fixture(t)
	a := snapshot{"a.go": {"hello\n", true}}
	b := snapshot{"a.go": {"hello 世界\n", true}}
	c := snapshot{"a.go": {"hello 世界!\n", true}}
	j := &Job{cancel: func() {}, before: a, after: b, report: Report{ID: "a", State: "generated"}}
	k := &Job{cancel: func() {}, before: a, after: c, report: Report{ID: "b", ParentID: "a", State: "generated"}}
	s.jobs["a"] = j
	s.jobs["b"] = k
	if _, e := s.review(DiffQuery{ID: "b", View: "delta"}); e == nil {
		t.Fatal("unreviewed parent")
	}
	for _, q := range []DiffQuery{{ID: "a", View: "summary"}, {ID: "a", File: "a.go"}, {ID: "a", Offset: 3}} {
		x, e := s.review(q)
		if e != nil || x["digest"] != nil || j.reviewed {
			t.Fatal(q, x, e)
		}
	}
	j.report.State = "awaiting_approval"
	j.approvalPreview = true
	if x, e := s.review(DiffQuery{ID: "a"}); e != nil || x["digest"] != nil || j.reviewed {
		t.Fatal("unsafe preview", e)
	}
	j.report.State = "generated"
	j.approvalPreview = false
	var patch string
	for offset := 0; ; {
		r, e := s.review(DiffQuery{ID: "a", Limit: 5, Offset: offset})
		if e != nil {
			t.Fatal(e)
		}
		patch += r["diff"].(string)
		next, more := r["next_offset"].(int)
		if !more {
			if r["digest"] != digest(a, b) {
				t.Fatal("missing digest")
			}
			break
		}
		if next <= offset || r["digest"] != nil {
			t.Fatal("page")
		}
		offset = next
	}
	if patch != diff(a, b) {
		t.Fatal("diff corrupted")
	}
	x, e := s.review(DiffQuery{ID: "b", View: "delta"})
	if e != nil || x["diff"] != diff(b, c) || x["digest"] != digest(a, c) {
		t.Fatal(x, e)
	}
}
func TestChainBudgetAndMetrics(t *testing.T) {
	fixture(t)
	b := &chainBudget{limit: .1}
	p := &Price{1, 2, 3}
	if b.start(p) != nil || b.start(p) == nil {
		t.Fatal("parallel paid request")
	}
	b.finish(0, &Report{OffPeak: .06})
	if b.start(p) == nil {
		t.Fatal("over budget")
	}
	for _, r := range []Report{{ID: "a", State: "generated", Changed: 1, Test: "not_requested"}, {ID: "b", State: "applied", Test: "passed"}, {ID: "c", State: "handoff", Test: "failed"}} {
		r.Started = time.Now()
		j := Job{report: r, record: filepath.Join(home, r.ID+".usage")}
		if !j.save() {
			t.Fatal("save")
		}
	}
	x := totals(Config{}, time.Time{}, "")
	if x["test_pass_rate"] != .5 || x["generated_only"] != 1 || x["applied"] != 1 || x["success_rate"] != nil {
		t.Fatal(x)
	}
}
