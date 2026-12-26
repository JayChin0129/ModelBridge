package main

import (
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"text/scanner"
)

var helperName = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]{0,63}$")

// This lint catches forgotten calls, not binding, reachability or correctness.
// Only consider simple named functions. No project code executes here.
func helperUsage(src string) (declared, called, local map[string]bool) {
	declared, called, local = map[string]bool{}, map[string]bool{}, map[string]bool{}
	var s scanner.Scanner
	s.Init(strings.NewReader(src))
	s.Mode = scanner.ScanIdents | scanner.ScanStrings | scanner.ScanChars | scanner.ScanRawStrings | scanner.ScanComments | scanner.SkipComments
	s.Error = func(*scanner.Scanner, string) {} // JS strings need not be valid Go literals.
	var prev, name string
	for tok := s.Scan(); tok != scanner.EOF; tok = s.Scan() {
		if name != "" {
			if tok == '(' {
				if prev == "function" {
					declared[name] = true
				} else {
					called[name] = true
				}
			}
			if prev == "const" || prev == "let" || prev == "var" {
				local[name] = true
			}
		}
		prev, name = name, ""
		if tok == scanner.Ident {
			name = s.TokenText()
		}
	}
	return
}
func helperFile(path string) bool {
	return slices.Contains([]string{".js", ".cjs", ".mjs", ".ts"}, filepath.Ext(path))
}
func (t Task) validateHelpers(files snapshot) error {
	if len(t.RequiredCalls) == 0 {
		return nil
	}
	if len(t.RequiredCalls) > 8 || len(t.Write) != 1 || !helperFile(t.Write[0]) {
		return denied
	}
	available := map[string]bool{}
	for _, path := range (&Job{t: t}).modelRead() {
		if path == t.Write[0] || !helperFile(path) {
			continue
		}
		declared, _, _ := helperUsage(files[path].Text)
		for k := range declared {
			available[k] = true
		}
	}
	for i, name := range t.RequiredCalls {
		if !helperName.MatchString(name) || slices.Contains(t.RequiredCalls[:i], name) || !available[name] {
			return errors.New("required_calls_need_visible_read_only_declarations")
		}
	}
	return nil
}
func (j *Job) missingHelpers() []string {
	if len(j.t.RequiredCalls) == 0 {
		return nil
	}
	declared, called, local := helperUsage(j.after[j.t.Write[0]].Text)
	var missing []string
	for _, name := range j.t.RequiredCalls {
		if !called[name] || declared[name] || local[name] {
			missing = append(missing, name)
		}
	}
	return missing
}
