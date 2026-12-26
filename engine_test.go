package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fake func(*http.Request) (*http.Response, error)

func (f fake) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func data(x any) string                                          { b, _ := json.Marshal(x); return string(b) }
func response(name, p, v string) *http.Response {
	args := M{"path": p}
	if v != "" {
		args["content"] = v
	}
	return toolResponse(name, data(args))
}
func toolResponse(name, raw string) *http.Response {
	var stream strings.Builder
	send := func(delta M, finish string) {
		fmt.Fprintf(&stream, "data: %s\n\n", data(M{"choices": []any{M{"delta": delta, "finish_reason": finish}}}))
	}
	if name != "" {
		send(M{"tool_calls": []any{M{"index": 0, "id": "a", "type": "function", "function": M{"name": name, "arguments": raw[:3]}}}}, "")
		send(M{"tool_calls": []any{M{"index": 0, "function": M{"arguments": raw[3:]}}}}, "tool_calls")
	} else {
		send(M{"content": "done"}, "stop")
	}
	stream.WriteString("data: " + data(M{"choices": []any{}, "usage": M{"prompt_tokens": 100, "completion_tokens": 20, "prompt_cache_hit_tokens": 40}}) + "\n\ndata: [DONE]\n\n")
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(stream.String()))}
}
func fixture(t *testing.T) (*Service, Task) {
	old, prev := home, client
	home = t.TempDir()
	t.Cleanup(func() { home = old; client = prev })
	w := t.TempDir()
	s := &Service{jobs: map[string]*Job{}, cfg: Config{Workspace: w, Model: "deepseek-flash", USD: &Price{.003, .15, .6}}, ask: func(string) bool { return true }, key: func() (string, error) { return "offline", nil }}
	t.Cleanup(func() {
		for _, j := range s.jobs {
			j.cancel()
		}
		s.wg.Wait()
	})
	return s, Task{ID: "demo", Workspace: w, Task: "settings", Read: []string{"Settings.cjs", "test.cjs"}, Write: []string{"Settings.cjs", "test.cjs"}, Acceptance: []string{"render"}, Timeout: 30, Tests: []string{"node-test"}}
}
func read(t *testing.T, p string) string {
	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}
func TestReactMCP(t *testing.T) {
	s, a := fixture(t)
	if e := os.CopyFS(filepath.Join(a.Workspace, "node_modules"), os.DirFS("example/node_modules")); e != nil {
		t.Fatal(e)
	}
	good := read(t, "example/Settings.cjs")
	bad := strings.Replace(good, "用户设置", "bug", 1)
	test := read(t, "example/test.cjs")
	seq := []*http.Response{response("create_file", "Settings.cjs", bad), response("create_file", "test.cjs", test), response("", "", ""), response("read_file", "Settings.cjs", ""), response("edit_file", "Settings.cjs", good), response("", "", "")}
	client = &http.Client{Transport: fake(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), "offline") || !strings.Contains(string(b), "include_usage") {
			t.Error("bad request")
		}
		if len(seq) == 0 {
			return nil, denied
		}
		res := seq[0]
		seq = seq[1:]
		return res, nil
	})}
	ctx := context.Background()
	x, y := mcp.NewInMemoryTransports()
	server, e := s.server().Connect(ctx, x, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer server.Close()
	cli, e := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, y, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer cli.Close()
	rpc := func(name string, args any, fail bool) string {
		r, e := cli.CallTool(ctx, &mcp.CallToolParams{Name: "deepseek_" + name, Arguments: args})
		if e != nil {
			t.Fatal(e)
		}
		v := r.Content[0].(*mcp.TextContent).Text
		if r.IsError != fail {
			t.Fatal(v)
		}
		return v
	}
	rpc("code", a, false)
	s.wg.Wait()
	j := s.lookup(a.ID)
	r := j.status()
	t.Log(data(r))
	if r.State != "success" || r.Test != "passed" || r.Input != 600 || r.Output != 120 || r.Hits != 240 || r.Calls != 6 || r.Changed != 2 || r.EstimatedUSD == nil {
		t.Fatal(r)
	}
	p := filepath.Join(a.Workspace, "Settings.cjs")
	if _, e := os.Stat(p); !os.IsNotExist(e) {
		t.Fatal("main changed")
	}
	if !strings.Contains(rpc("diff", Lookup{a.ID}, false), "用户设置") {
		t.Fatal("diff absent")
	}
	req := Approval{a.ID, digest(j.before, j.after)}
	s.ask = func(string) bool { return false }
	rpc("apply", req, true)
	if _, e := os.Stat(p); !os.IsNotExist(e) || j.status().ApplyResult != "rejected" {
		t.Fatal("approval rejection")
	}
	s.ask = func(string) bool { return true }
	rpc("apply", req, false)
	if read(t, p) != good || stats()["calls"] != 6 {
		t.Fatal("failed apply or stats")
	}
	if strings.Contains(read(t, j.record), "Settings.cjs") {
		t.Fatal("log leak")
	}
}
func TestConflict(t *testing.T) {
	s, a := fixture(t)
	p := filepath.Join(a.Workspace, "Settings.cjs")
	os.WriteFile(p, []byte("v1"), 0600)
	b, e := capture(a, "code", s.cfg)
	if e != nil {
		t.Fatal(e)
	}
	j := &Job{before: b, after: snapshot{"Settings.cjs": {"v2", true}}, reviewed: true, report: Report{State: "success", Files: []string{"Settings.cjs"}}, cfg: s.cfg}
	os.WriteFile(p, []byte("user"), 0600)
	if apply(context.Background(), j, digest(b, j.after), s.ask) == nil || read(t, p) != "user" {
		t.Fatal("overwrite")
	}
}
func TestGuard(t *testing.T) {
	s, a := fixture(t)
	for _, p := range []string{"../x", "/x", "C:/x", "x:y", "CON.txt", "a/.env.local", "a/.git/config", "node_modules/x", "id_rsa", "log.key", "credentials.json", "foo./a", "a\\b", "dir~1/file", "a//b"} {
		if valid(p) {
			t.Error(p)
		}
	}
	a.Deny = []string{"SETTINGS.cjs"}
	if _, e := capture(a, "code", s.cfg); e == nil {
		t.Fatal("deny")
	}
	a.Deny = nil
	if _, e := capture(a, "review", s.cfg); e == nil {
		t.Fatal("read only")
	}
	p := filepath.Join(a.Workspace, "test.cjs")
	os.WriteFile(p, []byte("password=exampleonly"), 0600)
	if _, e := capture(a, "code", s.cfg); e == nil {
		t.Fatal("sensitive")
	}
	os.WriteFile(p, []byte("hi"), 0600)
	if e := os.Link(p, filepath.Join(a.Workspace, "extra")); e != nil {
		t.Fatal(e)
	}
	if _, e := capture(a, "code", s.cfg); e == nil {
		t.Fatal("hardlink")
	}
	if _, e := (&Job{t: a}).tool("", call{}); e == nil {
		t.Fatal("unsupported")
	}
}
func TestCancel(t *testing.T) {
	s, a := fixture(t)
	ready := make(chan struct{})
	client = &http.Client{Transport: fake(func(r *http.Request) (*http.Response, error) {
		close(ready)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	if _, e := s.start("test", a); e != nil {
		t.Fatal(e)
	}
	select {
	case <-ready:
	case <-time.After(8 * time.Second):
		t.Fatal(s.lookup(a.ID).status())
	}
	j := s.lookup(a.ID)
	j.cancel()
	s.wg.Wait()
	if j.status().State != "cancelled" || j.status().Unknown != 1 {
		t.Fatal(j.status())
	}
}
func TestRejectToolAndRepeat(t *testing.T) {
	for _, mode := range []string{"outside", "repeat", "truncated", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			s, a := fixture(t)
			client = &http.Client{Transport: fake(func(r *http.Request) (*http.Response, error) {
				switch mode {
				case "repeat":
					return response("read_file", "Settings.cjs", ""), nil
				case "truncated":
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("data: {}\n"))}, nil
				case "unknown":
					return response("shell", "cmd", ""), nil
				}
				return response("create_file", "outside.cjs", "bad"), nil
			})}
			if _, e := s.start("code", a); e != nil {
				t.Fatal(e)
			}
			s.wg.Wait()
			r := s.lookup(a.ID).status()
			if r.State != "handoff" || r.Changed != 0 || r.Calls > 3 || mode == "repeat" && r.Calls != 3 {
				t.Fatal(r)
			}
		})
	}
}
func TestRetryBudget(t *testing.T) {
	s, a := fixture(t)
	client = &http.Client{Transport: fake(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"1"}}, Body: http.NoBody}, nil
	})}
	if _, e := s.start("docs", a); e != nil {
		t.Fatal(e)
	}
	s.wg.Wait()
	r := s.lookup(a.ID).status()
	if r.State != "handoff" || r.Calls != 2 || r.EstimatedUSD != nil || r.Unknown != 2 {
		t.Fatal(r)
	}
}
func TestTimeout(t *testing.T) {
	s, a := fixture(t)
	a.Timeout = 5
	client = &http.Client{Transport: fake(func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() })}
	if _, e := s.start("fix", a); e != nil {
		t.Fatal(e)
	}
	s.wg.Wait()
	r := s.lookup(a.ID).status()
	if r.State != "timeout" || r.Calls != 1 {
		t.Fatal(r)
	}
}
func TestExistingFile(t *testing.T) {
	s, a := fixture(t)
	p := filepath.Join(a.Workspace, "Settings.cjs")
	os.WriteFile(p, []byte("old"), 0600)
	a.Tests = nil
	seq := []*http.Response{response("edit_file", "Settings.cjs", "new"), response("", "", "")}
	client = &http.Client{Transport: fake(func(r *http.Request) (*http.Response, error) { x := seq[0]; seq = seq[1:]; return x, nil })}
	if _, e := s.start("fix", a); e != nil {
		t.Fatal(e)
	}
	s.wg.Wait()
	j := s.lookup(a.ID)
	j.reviewed = true
	if apply(context.Background(), j, "wrong", s.ask) == nil {
		t.Fatal("wrong digest")
	}
	if e := apply(context.Background(), j, digest(j.before, j.after), s.ask); e != nil || read(t, p) != "new" {
		t.Fatal(e)
	}
}
