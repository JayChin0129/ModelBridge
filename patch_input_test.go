package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"
)

func TestPatchRetry(t *testing.T) {
	for i, bad := range []string{`{"patch":"*** Begin Patch"}`, `{"edits":[]}`, `{"edits":[`, `{"edits":[{"path":"Settings.cjs","old_text":"miss","new_text":"x"}]}`} {
		t.Run([]string{"text", "empty", "truncated", "missing"}[i], func(t *testing.T) {
			s, a := fixture(t)
			a.Tests = nil
			calls := 0
			client = &http.Client{Transport: fake(func(r *http.Request) (*http.Response, error) {
				calls++
				var payload struct {
					Tools    []M
					Messages []M
				}
				if e := json.NewDecoder(r.Body).Decode(&payload); e != nil {
					t.Error(e)
				}
				switch calls {
				case 1:
					return response("create_file", "Settings.cjs", "exports.n=1"), nil
				case 2:
					return toolResponse("replace_many", bad), nil
				case 3:
					if strings.Contains(data(payload.Tools), "replace_many") || !strings.Contains(data(payload.Messages), "Batch editing is disabled") {
						t.Error("fallback not advertised")
					}
					return toolResponse("replace_text", `{"path":"Settings.cjs","old_text":"n=1","new_text":"n=2"}`), nil
				default:
					return response("", "", ""), nil
				}
			})}
			if _, e := s.start("code", a); e != nil {
				t.Fatal(e)
			}
			s.wg.Wait()
			j := s.lookup(a.ID)
			if r := j.status(); r.State != "generated" || r.Corrections != 1 || j.after["Settings.cjs"].Text != "exports.n=2" {
				t.Fatal(r)
			}
			client = &http.Client{Transport: fake(func(r *http.Request) (*http.Response, error) {
				b, _ := io.ReadAll(r.Body)
				if strings.Contains(string(b), "replace_many takes") && strings.Contains(string(b), `"name":"replace_many"`) {
					t.Error("lost fallback on resume")
				}
				return response("", "", ""), nil
			})}
			if _, e := s.revise(Revision{ID: a.ID, Guidance: "review"}); e != nil {
				t.Fatal(e)
			}
			s.wg.Wait()
		})
	}
}
func TestBatchInputVariants(t *testing.T) {
	_, a := fixture(t)
	x := M{"path": "Settings.cjs", "old_text": "old", "new_text": "new"}
	for _, v := range []any{x, []M{x}, M{"edits": []M{x}}, M{"edits": data([]M{x})}} {
		b := snapshot{"Settings.cjs": {"old", true}}
		w, done, e := isolate(context.Background(), b)
		if e != nil {
			t.Fatal(e)
		}
		defer done()
		j := Job{t: a, before: b, after: maps.Clone(b)}
		var c call
		c.Function.Name = "apply_patch"
		c.Function.Args = data(v)
		if _, e = j.tool(w, c); e != nil || j.after["Settings.cjs"].Text != "new" {
			t.Fatal(v, e)
		}
	}
}
func TestMixedPatchDenied(t *testing.T) {
	_, a := fixture(t)
	b := snapshot{"Settings.cjs": {"old", true}}
	j := Job{t: a, before: b, after: maps.Clone(b)}
	v := "new"
	for _, p := range []string{"../x", "unlisted.js", ".env"} {
		_, e := j.patch(a.Workspace, []Edit{{"Settings.cjs", "missing", &v}, {p, "a", &v}})
		var fix mistake
		if e == nil || errors.As(e, &fix) || !maps.Equal(j.after, b) {
			t.Fatal("expected hard denial", e)
		}
	}
}
