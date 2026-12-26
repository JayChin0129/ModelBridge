package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type Delegate struct {
	Preview bool    `json:"preview_only,omitempty" jsonschema:"Local scope/find candidates only. No inference, writes or test execution."`
	MaxUSD  float64 `json:"max_usd,omitempty" jsonschema:"Optional estimated USD stop threshold for this task and all continuations. Checked between requests."`

	Scope         string   `json:"scope,omitempty" jsonschema:"User-enabled subdirectory for local discovery"`
	Find          []string `json:"find,omitempty" jsonschema:"Literal terms for discovering files in scope"`
	Wait          int      `json:"wait_seconds,omitempty"`
	Project       string   `json:"project,omitempty" jsonschema:"Registered project name or ID. Omit only when server cwd matches."`
	Kind          string   `json:"type,omitempty" jsonschema:"code (default), docs, test, fix, review or analyze"`
	Task          string   `json:"task"`
	Files         []string `json:"files,omitempty" jsonschema:"Exact relative paths to edit, read-only for review and analyze"`
	Read          []string `json:"read_only,omitempty"`
	RequiredCalls []string `json:"required_calls,omitempty" jsonschema:"For one JS/TS file only. Up to 8 named function declarations from read_only to call directly. Lexical check only."`
	Requirements  []string `json:"requirements,omitempty"`
	Acceptance    []string `json:"acceptance,omitempty"`
	Tests         []string `json:"tests,omitempty"`
	Timeout       int      `json:"timeout_seconds,omitempty"`
}
type Query struct {
	Wait    int      `json:"wait_seconds,omitempty"`
	ID      string   `json:"id,omitempty"`
	IDs     []string `json:"ids,omitempty"`
	Project string   `json:"project,omitempty"`
}

func active(state string) bool {
	return slices.Contains([]string{"running", "queued", "testing", "awaiting_approval"}, state)
}
func ready(state string) bool     { return state == "generated" || state == "success" }
func (j *Job) phase(state string) { j.mu.Lock(); defer j.mu.Unlock(); j.report.State = state; j.save() }
func (s *Service) prune() {
	for id, j := range s.jobs {
		r := j.status()
		if active(r.State) {
			continue
		}
		ttl := 30 * time.Minute
		if r.Changed > 0 && r.State != "applied" {
			ttl = 24 * time.Hour
		}
		if time.Since(r.Started) > ttl {
			delete(s.jobs, id)
		}
	}
}
func (s *Service) delegate(d Delegate) (Report, error) {
	if d.Kind == "" {
		d.Kind = "code"
	}
	if !slices.Contains([]string{"code", "docs", "test", "fix", "review", "analyze"}, d.Kind) {
		return Report{}, denied
	}
	if d.Timeout == 0 {
		d.Timeout = 240
	}
	if len(d.Acceptance) == 0 {
		d.Acceptance = []string{"Meet task and constraints; preserve unrelated behavior."}
	}
	t := Task{ID: rand.Text(), Task: d.Task, RequiredCalls: d.RequiredCalls, Tests: d.Tests, Timeout: d.Timeout, Requirements: d.Requirements, Acceptance: d.Acceptance, Read: append(slices.Clone(d.Files), d.Read...)}
	if d.Kind != "review" && d.Kind != "analyze" {
		t.Write = d.Files
	}
	for _, x := range d.Read {
		if slices.Contains(d.Files, x) {
			return Report{}, denied
		}
	}
	if d.MaxUSD < 0 || d.MaxUSD > 1000 {
		return Report{}, denied
	}
	t.maxUSD = d.MaxUSD
	if d.Preview && (d.Scope == "" || len(d.Files)+len(d.Read)+len(d.Tests)+len(d.RequiredCalls) > 0) {
		return Report{}, denied
	}
	if d.Scope != "" {
		cfg, e := s.cfg.resolve(d.Project, t)
		if e != nil {
			return Report{}, e
		}
		if e = discover(cfg, d, &t); e != nil {
			return Report{}, e
		}
		if d.Preview {
			if _, err := s.cfg.resolve(cfg.current.ID, t); err != nil {
				return Report{}, denied
			}
			return Report{Kind: "preview", State: "local_candidates", Files: t.Read, Test: "not_requested"}, nil
		}
		if len(t.Write) == 0 && d.Kind != "review" && d.Kind != "analyze" {
			return Report{}, errors.New("explicit_files_required")
		}
		d.Project = cfg.current.ID
	} else if len(d.Find) > 0 {
		return Report{}, denied
	}
	return s.enqueue(d.Kind, t, d.Project)
}
func (s *Service) register(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "deepseek_delegate", Description: "Prefer for routine UI, i18n, tests, docs and scoped implementation in approved projects. Keep architecture, security and final review with Codex. Use explicit files for edits. Prefer required_calls when reusing named JS helpers. Prefer authorized existing tests in read_only with approved tests presets for baseline checks. preview_only with authorized scope/find is local. Otherwise sends selected content to DeepSeek. No secrets. Prefer wait_seconds=30."}, func(ctx context.Context, _ *mcp.CallToolRequest, d Delegate) (*mcp.CallToolResult, any, error) {
		r, e := s.delegate(d)
		return s.waitResult(ctx, d.Wait, r, e)
	})
	for _, name := range []string{"status", "result"} {
		mcp.AddTool(srv, &mcp.Tool{Name: "deepseek_" + name, Description: "Use ids and wait_seconds=30 for parallel work. Returns at approval, completion or deadline. Generated is untested. Only applied means written."}, func(ctx context.Context, _ *mcp.CallToolRequest, q Query) (*mcp.CallToolResult, any, error) {
			if q.ID != "" {
				if j := s.lookup(q.ID); j != nil {
					return s.waitResult(ctx, q.Wait, j.status(), nil)
				}
				return result(nil, errors.New("unknown_task"))
			}
			if len(q.IDs) > 64 || len(q.IDs) == 0 && q.Project == "" {
				return result(nil, denied)
			}
			s.mu.Lock()
			var jobs []*Job
			for id, j := range s.jobs {
				if (len(q.IDs) == 0 || slices.Contains(q.IDs, id)) && (q.Project == "" || matches(j.cfg.current, q.Project)) {
					jobs = append(jobs, j)
				}
			}
			s.mu.Unlock()
			if len(q.IDs) == 0 {
				q.Wait = 0
			}
			rows := waitJobs(ctx, q.Wait, jobs)
			slices.SortFunc(rows, func(a, b Report) int { return b.Started.Compare(a.Started) })
			rows = rows[:min(len(rows), 64)]
			if s.cfg.Lean {
				out := []M{}
				for _, r := range rows {
					row := brief(r)
					if summary, ok := row["Summary"].(string); ok && len(summary) > 480 {
						row["Summary"] = clip(summary, 480)
						row["MoreSummary"] = true
					}
					out = append(out, row)
				}
				return result(out, nil)
			}
			return result(rows, nil)
		})
	}
}
func (s *Service) start(kind string, t Task) (Report, error) { return s.enqueue(kind, t, t.Workspace) }
func (s *Service) execute(ctx context.Context, j *Job, key string) (string, error) {
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if !j.authorized() {
		return "", denied
	}
	j.phase("running")
	if j.report.Kind == "ask" {
		return j.answer(ctx, key)
	}
	return j.run(ctx, key, s.ask)
}
func cleanup(cfg Config) {
	entries, _ := os.ReadDir(home)
	for _, v := range entries {
		p := filepath.Join(home, v.Name())
		if attr(p) != nil {
			continue
		}
		info, e := v.Info()
		if e != nil {
			continue
		}
		age := time.Since(info.ModTime())
		if v.IsDir() && strings.HasPrefix(v.Name(), "job-") && age > 24*time.Hour {
			var n uint64
			if _, e = fmt.Sscanf(v.Name(), "job-%d", &n); e == nil && fmt.Sprintf("job-%d", n) == v.Name() && attr(filepath.Join(p, "repo.git", "HEAD")) == nil {
				os.RemoveAll(p)
			}
		}
		if !v.IsDir() && cfg.RetentionDays > 0 && strings.HasSuffix(v.Name(), ".usage") && age.Hours() > 24*float64(cfg.RetentionDays) {
			os.Remove(p)
		}
	}
}
