package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type Edit struct {
	Path string  `json:"path"`
	Old  string  `json:"old_text"`
	New  *string `json:"new_text"`
}

var signature = regexp.MustCompile(`^\s*(export\b|default\s+|async\s+|class\s+|interface\s+|type\s+|func\s+|function\s+|def\s+|const\s+|(?:public |private |protected )?\w+\([^)]*\)\s*[:{])`)
var fixedConfig = regexp.MustCompile(`(?i)(^|/)(vite|vitest|jest|tsconfig|package|go\.mod|go\.sum)(\.|$)`)
var testingFile = regexp.MustCompile(`(?i)(^|/)(tests?|__tests__)/|(^|[./_-])(test|spec)([./_-]|$)|(^|/)(vite|vitest|jest|tsconfig|package|go\.mod|go\.sum)(\.|$)`)

func outline(p, src string) string {
	var b strings.Builder
	ls := strings.Split(src, "\n")
	add := func(n int) {
		if n > 0 && n <= len(ls) && b.Len() < 4096 {
			fmt.Fprintf(&b, "%d %s\n", n, clip(strings.TrimSpace(ls[n-1]), 180))
		}
	}
	if strings.HasSuffix(p, ".go") {
		fs := token.NewFileSet()
		f, _ := parser.ParseFile(fs, p, src, parser.SkipObjectResolution)
		if f != nil {
			for _, d := range f.Decls {
				switch d.(type) {
				case *ast.FuncDecl, *ast.GenDecl:
					add(fs.Position(d.Pos()).Line)
				}
			}
			return b.String()
		}
	}
	for i, l := range ls {
		if signature.MatchString(l) {
			add(i + 1)
		}
	}
	return b.String()
}
func eol(text, ref string) string {
	if strings.Contains(ref, "\r\n") && !strings.Contains(strings.ReplaceAll(ref, "\r\n", ""), "\n") {
		return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
	}
	return text
}
func preserve(text string, f file) string {
	if !f.Exists {
		return text
	}
	text = eol(strings.TrimPrefix(text, "\ufeff"), f.Text)
	if strings.HasPrefix(f.Text, "\ufeff") {
		text = "\ufeff" + text
	}
	if strings.HasSuffix(f.Text, "\n") && !strings.HasSuffix(text, "\n") {
		text += eol("\n", f.Text)
	}
	if !strings.HasSuffix(f.Text, "\n") {
		text = strings.TrimRight(text, "\r\n")
	}
	return text
}
func (j *Job) saveEdits(w string, next snapshot) (string, error) {
	paths := changes(j.after, next)
	if len(paths) == 0 {
		return "unchanged", nil
	}
	r, e := os.OpenRoot(w)
	if e != nil {
		return "", denied
	}
	defer r.Close()
	for _, p := range paths {
		old := j.after[p]
		f := next[p]
		actual, e := loadFile(r, p)
		if !slices.Contains(j.t.Write, p) || e != nil || actual != old || !clean(f.Text) || f.Text == "" {
			return "", denied
		}
		if fixedConfig.MatchString(p) {
			return "", errors.New("config_protected")
		}
		if testingFile.MatchString(p) {
			// The immutable user snapshot is the boundary, not the previous tool call.
			base, ok := j.before[p]
			if !ok {
				return "", denied
			}
			if j.repairing {
				return "", mistake("tests_frozen_after_failure: repair implementation only")
			}
			if base.Exists && !preservesTests(base.Text, f.Text) {
				return "", mistake("original_test_protected: keep the original tests intact and append new tests only")
			}
		}
	}
	for i, p := range paths {
		if e := replace(r, p, j.after[p], next[p]); e != nil {
			for k := i - 1; k >= 0; k-- {
				q := paths[k]
				if replace(r, q, next[q], j.after[q]) != nil {
					return "", errors.New("discard_isolation")
				}
			}
			return "", denied
		}
		delete(j.outlines, p)
	}
	// A validation result belongs only to the draft that was executed.
	if j.repairing {
		j.mu.Lock()
		j.report.Test = "pending"
		if len(j.report.OriginalPresets) > 0 {
			j.report.Baseline = "pending"
		}
		j.report.FailedPreset = ""
		j.feedback = ""
		j.mu.Unlock()
	}
	j.after = next
	return "saved", nil
}
func (j *Job) patch(w string, edits []Edit) (string, error) {
	if len(edits) == 0 || len(edits) > 32 {
		return "", denied
	}
	if e := j.checkTargets(edits); e != nil {
		return "", e
	}
	type change struct {
		start, end int
		v          string
	}
	by := map[string][]change{}
	for _, x := range edits {
		f := j.after[x.Path]
		if !f.Exists {
			return "", mistake("missing_file: use create_file first")
		}
		if x.Old == "" || x.New == nil {
			return "", mistake("invalid_patch: supply nonempty old_text and new_text")
		}
		old := eol(x.Old, f.Text)
		i := strings.Index(f.Text, old)
		if i < 0 || strings.LastIndex(f.Text, old) != i {
			return "", mistake("missing_or_ambiguous_match: reread and use a unique exact snippet")
		}
		by[x.Path] = append(by[x.Path], change{i, i + len(old), eol(*x.New, f.Text)})
	}
	next := maps.Clone(j.after)
	for p, a := range by {
		slices.SortFunc(a, func(x, y change) int { return y.start - x.start })
		text := next[p].Text
		last := len(text)
		for _, x := range a {
			if x.end > last {
				return "", mistake("overlapping_edits: merge overlapping edits or submit separately")
			}
			text = text[:x.start] + x.v + text[x.end:]
			last = x.start
		}
		next[p] = file{preserve(text, next[p]), true}
	}
	return j.saveEdits(w, next)
}
func (j *Job) local(w string, c call) (string, error) {
	arg := c.Function.Args
	switch c.Function.Name {
	case "read_range":
		var a struct {
			Path       string
			Start, End int
		}
		if strict(arg, &a) != nil || !slices.Contains(j.modelRead(), a.Path) {
			return "", denied
		}
		if a.Start < 1 || a.End < a.Start {
			return "", mistake("invalid_range: use 1-based start and inclusive end")
		}
		a.End = a.Start + min(a.End-a.Start, 300)
		ls := strings.Split(j.after[a.Path].Text, "\n")
		if a.Start > len(ls) {
			return "EOF", nil
		}
		return clip(strings.Join(ls[a.Start-1:min(len(ls), a.End)], "\n"), 8192), nil
	case "search_text":
		const hint = mistake("invalid_search: supply a nonempty literal query and optional files array of exact read_files paths")
		var a struct {
			Files      json.RawMessage
			Query      string
			Path, File json.RawMessage
		}
		if strict(arg, &a) != nil {
			return "", hint
		}
		var paths []string
		if a.Files != nil {
			if json.Unmarshal(a.Files, &paths) != nil || paths == nil {
				var one string
				if json.Unmarshal(a.Files, &one) != nil || one == "" {
					return "", hint
				}
				paths = []string{one}
			}
		}
		for _, raw := range []json.RawMessage{a.Path, a.File} {
			if raw != nil {
				var p string
				if json.Unmarshal(raw, &p) != nil || p == "" {
					return "", hint
				}
				paths = append(paths, p)
			}
		}
		visible := j.modelRead()
		for _, p := range paths {
			if !slices.Contains(visible, p) {
				return "", denied
			}
		}
		if a.Query == "" || len(paths) > 32 || a.Path != nil && a.File != nil || a.Files != nil && (a.Path != nil || a.File != nil) {
			return "", hint
		}
		if len(paths) == 0 {
			paths = visible
		}
		var out strings.Builder
		for _, p := range paths {
			for i, l := range strings.Split(j.after[p].Text, "\n") {
				if strings.Contains(l, a.Query) {
					fmt.Fprintf(&out, "%s:%d %s\n", p, i+1, clip(l, 400))
					if out.Len() > 4096 {
						return clip(out.String(), 4096), nil
					}
				}
			}
		}
		return out.String(), nil
	case "replace_text", "apply_patch", "replace_many":
		edits, e := decodeEdits(arg, batchTool(c.Function.Name))
		if e != nil {
			return "", e
		}
		return j.patch(w, edits)
	case "get_file_outline":
		var a struct{ Path string }
		if strict(arg, &a) != nil || !slices.Contains(j.modelRead(), a.Path) {
			return "", denied
		}
		if j.outlines == nil {
			j.outlines = map[string]string{}
		}
		if _, ok := j.outlines[a.Path]; !ok {
			j.outlines[a.Path] = outline(filepath.ToSlash(a.Path), j.after[a.Path].Text)
		}
		return j.outlines[a.Path], nil
	}
	return "", denied
}
func compact(msgs []any) {
	for i := 2; i < len(msgs)-5; i++ {
		if t, ok := msgs[i].(M); ok && t["role"] == "tool" {
			if s, ok := t["content"].(string); ok && len(s) > 512 {
				t["content"] = clip(s, 380) + " [older output clipped; reread if required]"
			}
		}
	}
}

// Only fixed, non-sensitive guidance can be sent back for a local retry.
type mistake string

func (m mistake) Error() string { return string(m) }

func preservesTests(base, next string) bool {
	if base == "" || base == next {
		return true
	}
	if !strings.HasPrefix(next, base) {
		return false
	}
	return strings.HasSuffix(base, "\n") || strings.HasPrefix(next[len(base):], "\n") || strings.HasPrefix(next[len(base):], "\r\n")
}
