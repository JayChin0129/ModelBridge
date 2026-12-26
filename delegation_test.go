package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSearchCorrectionAndScope(t *testing.T) {
	j := Job{t: Task{Read: []string{"a.js", "test.cjs"}, Tests: []string{"node-test"}}, after: snapshot{"a.js": file{strings.Repeat("hi\n", 2000), true}}}
	search := func(args string) (string, error) {
		var c call
		c.Function.Name = "search_text"
		c.Function.Args = args
		return j.tool("", c)
	}
	for _, key := range []string{"path", "file", "files"} {
		s, e := search(data(M{key: "a.js", "query": "hi"}))
		if e != nil || !strings.HasPrefix(s, "a.js:1 hi") {
			t.Fatal(key, e)
		}
	}
	for _, args := range []M{{"query": "hi", "files": []string{"a.js", "../x"}}, {"query": "hi", "path": "test.cjs"}, {"file": "outside"}} {
		if s, e := search(data(args)); e != denied || s != "" {
			t.Fatal(args, e)
		}
	}
	for _, args := range []M{{"query": ""}, {"q": "hi"}, {"query": "hi", "path": nil}, {"file": "a.js", "files": []string{}, "query": "hi"}} {
		var m mistake
		if s, e := search(data(args)); !errors.As(e, &m) || s != "" {
			t.Fatal(args, e)
		}
	}
}
func TestReuseGuard(t *testing.T) {
	for _, retry := range []bool{false, true} {
		t.Run(fmt.Sprint(retry), func(t *testing.T) {
			s, a := fixture(t)
			a.Read = []string{"Settings.cjs", "price.js"}
			a.Write = a.Read[:1]
			a.Tests = nil
			a.RequiredCalls = []string{"price"}
			if e := os.WriteFile(filepath.Join(a.Workspace, "price.js"), []byte("function price(x){return x+1}"), 0600); e != nil {
				t.Fatal(e)
			}
			seq := []*http.Response{toolResponse("search_text", data(M{"q": "price"})), toolResponse("search_text", data(M{"path": "price.js", "query": "price"})), response("create_file", "Settings.cjs", "/*price()*/ const note='price(1)'; function price(x){return x}; price(3)"), response("", "", "")}
			if retry {
				seq = append(seq, response("edit_file", "Settings.cjs", "function book(x){ return price(x) }"))
			}
			seq = append(seq, response("", "", ""))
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
			r := s.lookup(a.ID).status()
			if r.Corrections != 2 || retry && r.State != "generated" || !retry && (r.State != "handoff" || r.Error != "required_calls_missing_or_redefined") {
				t.Fatal(r)
			}
		})
	}
}
func TestHelperBoundary(t *testing.T) {
	j := Job{t: Task{Read: []string{"demo.js", "test.cjs"}, Write: []string{"demo.js"}, RequiredCalls: []string{"price"}, Tests: []string{"node-test"}}, after: snapshot{"test.cjs": file{"function price(){}", true}}}
	if j.t.validateHelpers(j.after) == nil {
		t.Fatal("test leaked")
	}
	for _, s := range []string{"//price()", "/*price()*/", "'price(3)'", "const price=x=>x; price(2)", "function price(x){}"} {
		j.after["demo.js"] = file{s, true}
		if len(j.missingHelpers()) != 1 {
			t.Fatal(s)
		}
	}
}
func TestProgressLimits(t *testing.T) {
	for _, mode := range []string{"advance", "idle", "hard", "cycle"} {
		t.Run(mode, func(t *testing.T) {
			s, a := fixture(t)
			a.Tests = nil
			i := 0
			client = &http.Client{Transport: fake(func(*http.Request) (*http.Response, error) {
				i++
				if mode == "idle" {
					return toolResponse("search_text", data(M{"query": fmt.Sprint(i)})), nil
				}
				if mode == "advance" && i == 22 {
					return response("", "", ""), nil
				}
				if i == 1 {
					return response("create_file", "Settings.cjs", "first"), nil
				}
				if mode == "cycle" {
					return response("edit_file", "Settings.cjs", fmt.Sprint(i%2)), nil
				}
				return response("edit_file", "Settings.cjs", fmt.Sprint(i)), nil
			})}
			if _, e := s.start("code", a); e != nil {
				t.Fatal(e)
			}
			s.wg.Wait()
			r := s.lookup(a.ID).status()
			switch mode {
			case "advance":
				if r.State != "generated" || i != 22 {
					t.Fatal(r)
				}
			case "cycle":
				if r.Error != "repeated_tool_without_progress" || i > 9 {
					t.Fatal(r)
				}
			case "idle":
				if r.Error != "round_limit" || i != 20 {
					t.Fatal(r)
				}
			case "hard":
				if r.Error != "round_limit" || i != 26 {
					t.Fatal(r)
				}
			}
		})
	}
}
