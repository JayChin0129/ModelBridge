package main

import (
	"context"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAskNoProject(t *testing.T) {
	s, _ := fixture(t)
	s.cfg, _ = readConfig()
	client = &http.Client{Transport: fake(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), `"tools"`) || strings.Contains(string(b), "workspace") {
			t.Error("ask context leaked")
		}
		return response("", "", ""), nil
	})}
	ctx := context.Background()
	a, b := mcp.NewInMemoryTransports()
	server, e := s.server().Connect(ctx, a, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer server.Close()
	cli, e := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, b, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer cli.Close()
	r, e := cli.CallTool(ctx, &mcp.CallToolParams{Name: "deepseek_ask", Arguments: M{"question": "summarize", "context": "demo"}})
	if e != nil || r.IsError || !strings.Contains(r.Content[0].(*mcp.TextContent).Text, "done") {
		t.Fatal(e, r)
	}
	for _, j := range s.jobs {
		if strings.Contains(read(t, j.record), "summarize") {
			t.Fatal("prompt logged")
		}
	}
}
func TestDiscoverResume(t *testing.T) {
	s, a := fixture(t)
	w := a.Workspace
	dir := filepath.Join(w, "src")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"sum.js", "secret.js", "private.js"} {
		os.WriteFile(filepath.Join(dir, name), []byte("function sum(){}"), 0600)
	}
	c, _ := readConfig()
	p, e := newProject(w, c.Model)
	if e != nil {
		t.Fatal(e)
	}
	p.Deny = append(p.Deny, "src/private.js")
	c.Projects = []Project{p}
	if e = persist(c); e != nil {
		t.Fatal(e)
	}
	s.cfg = c
	d := Delegate{Project: p.ID, Task: "change sum", Scope: "src", Find: []string{"sum"}}
	if _, e = s.delegate(d); e == nil {
		t.Fatal("unapproved discovery")
	}
	if e = projectCLI(c, []string{"discover", p.Name, "src"}); e != nil {
		t.Fatal(e)
	}
	d.Preview = true
	candidates, err := s.delegate(d)
	if err != nil || candidates.State != "local_candidates" || len(candidates.Files) != 1 || candidates.Files[0] != "src/sum.js" || len(s.jobs) != 0 {
		t.Fatal(candidates, err)
	}
	d.Preview = false
	if _, err = s.delegate(d); err == nil {
		t.Fatal("implicit write")
	}
	d.Files = []string{"src/sum.js"}
	n := 0
	client = &http.Client{Transport: fake(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), "private.js") || strings.Contains(string(b), "secret.js") {
			t.Error("unauthorized filename")
		}
		n++
		switch n {
		case 1:
			return response("edit_file", "src/sum.js", "function sum(){return 1}"), nil
		case 2:
			return nil, denied
		case 3:
			return response("read_file", "src/sum.js", ""), nil
		case 4:
			if !strings.Contains(string(b), "return 1") {
				t.Error("lost edits")
			}
			return response("edit_file", "src/sum.js", "function sum(){return 2}"), nil
		}
		return response("", "", ""), nil
	})}
	r, e := s.delegate(d)
	if e != nil {
		t.Fatal(e)
	}
	s.wg.Wait()
	if v := s.lookup(r.ID).status(); v.State != "handoff" || v.Changed != 1 {
		t.Fatal(v)
	}
	r2, e := s.revise(Revision{ID: r.ID, Guidance: "return 2"})
	if e != nil {
		t.Fatal(e)
	}
	s.wg.Wait()
	j := s.lookup(r2.ID)
	if j.status().State != "generated" || !strings.Contains(j.after["src/sum.js"].Text, "return 2") {
		t.Fatal(j.status())
	}
	path := filepath.Join(dir, "sum.js")
	if read(t, path) != "function sum(){}" {
		t.Fatal("original changed")
	}
	os.WriteFile(path, []byte("user"), 0600)
	if _, e = s.revise(Revision{ID: r2.ID, Guidance: "change"}); e == nil {
		t.Fatal("conflict")
	}
}
