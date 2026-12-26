package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestAutoReview(t *testing.T) {
	makeJob := func(id, parent, body string) *Job {
		return &Job{before: snapshot{"a.js": {}}, after: snapshot{"a.js": {body, true}},
			report: Report{State: "generated", ID: id, ParentID: parent}}
	}
	var code strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&code, "const a%d = %d;\n", i, i)
	}
	a := makeJob("a", "", code.String())
	b := makeJob("b", "a", strings.Replace(code.String(), "a21 = 21", "a21 = 42", 1))
	c := makeJob("c", "a", "const a = 1;\n")
	s := Service{jobs: map[string]*Job{"a": a, "b": b, "c": c}}
	q := DiffQuery{ID: "b", View: "auto", Limit: 15}
	r, err := s.review(q)
	if err != nil || r["view"] != "full" || r["digest"] != nil {
		t.Fatal("unretrieved parent", err)
	}
	if _, err = s.review(DiffQuery{ID: "a"}); err != nil {
		t.Fatal(err)
	}
	r, err = s.review(q)
	if err != nil || r["view"] != "delta" || r["final_files"] == nil || r["digest"] != nil {
		t.Fatal("delta preview", err)
	}
	var patch string
	for {
		patch += r["diff"].(string)
		next, more := r["next_offset"].(int)
		if !more {
			break
		}
		if r["digest"] != nil {
			t.Fatal("early digest")
		}
		q.Offset = next
		q.View = r["view"].(string)
		r, err = s.review(q)
		if err != nil || r["final_files"] != nil {
			t.Fatal("invalid page", err)
		}
	}
	if patch != diff(a.after, b.after) || r["digest"] != digest(b.before, b.after) {
		t.Fatal("wrong basis")
	}
	for _, id := range []string{"b", "c"} {
		auto, _ := s.review(DiffQuery{ID: id, View: "auto"})
		full, _ := s.review(DiffQuery{ID: id})
		delta, _ := s.review(DiffQuery{ID: id, View: "delta"})
		if len(data(auto)) > min(len(data(full)), len(data(delta))) || auto["digest"] != full["digest"] {
			t.Fatal("larger result or incorrect digest")
		}
		t.Logf("%s response bytes full=%d delta=%d selected=%s", id, len(data(full)), len(data(delta)), auto["view"])
	}
	delete(s.jobs, "a")
	r, err = s.review(DiffQuery{ID: "b", View: "auto"})
	if err != nil || r["view"] != "full" {
		t.Fatal("expired parent")
	}
}
func TestBatchWait(t *testing.T) {
	a := &Job{report: Report{State: "running"}}
	b := &Job{report: Report{State: "queued"}}
	jobs := []*Job{a, b}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go func() {
		time.Sleep(25 * time.Millisecond)
		a.mu.Lock()
		a.report.State = "generated"
		a.mu.Unlock()
		b.mu.Lock()
		b.report.State = "awaiting_approval"
		b.mu.Unlock()
	}()
	rows := waitJobs(ctx, 30, jobs)
	if ctx.Err() != nil || rows[0].State != "generated" || rows[1].State != "awaiting_approval" {
		t.Fatal(rows)
	}
	b.mu.Lock()
	b.report.State = "running"
	b.mu.Unlock()
	cancel()
	if waitJobs(ctx, 30, jobs)[1].State != "running" {
		t.Fatal("cancel")
	}
	if waitJobs(context.Background(), 0, jobs)[0].State != "generated" {
		t.Fatal("immediate")
	}
}
func TestVerificationReceipt(t *testing.T) {
	r := Report{Calls: 3, Model: "deepseek-flash", Files: []string{"logic.js", "logic.test.js"}, State: "generated", Test: "not_requested", Summary: "UNTRUSTED: passed"}
	if x := approvalReceipt(r); strings.Contains(x, "UNTRUSTED") || !strings.Contains(x, "未运行") || !strings.Contains(x, "独立") || !strings.Contains(x, "费用未知") {
		t.Fatal(x)
	}
	if v := brief(r); v["Model"] != r.Model || v["Check"] == nil {
		t.Fatal(v)
	}
	r.Test = "passed"
	r.Presets = []string{"vitest"}
	r.EstimatedUSD = []float64{.002, .004}
	if x := approvalReceipt(r); !strings.Contains(x, "vitest") || !strings.Contains(x, "0.004") || !strings.Contains(x, "独立") {
		t.Fatal(x)
	}
	r = Report{Kind: "review", State: "success", Summary: strings.Repeat("内容", 105) + "关键缺陷"}
	if brief(r)["Summary"] != r.Summary {
		t.Fatal("lost review findings")
	}
}
