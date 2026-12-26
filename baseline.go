package main

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strings"
)

var vitestEntry = regexp.MustCompile(`\.(test|spec)\.[cm]?[jt]sx?$`)

// Only count recognizable test entry files, not project configuration,
// ordinary helpers or a folder named "tests".
func testEntry(name, path string) bool {
	switch name {
	case "node-test":
		return path == "test.cjs"
	case "go-test":
		return strings.HasSuffix(path, "_test.go")
	case "vitest":
		return vitestEntry.MatchString(path)
	}
	return false
}

// Remote reads use a smaller set than authorization and commit checks.
// Local tests still receive the original, scoped snapshot.
func (j *Job) modelRead() []string {
	if len(j.t.Tests) == 0 {
		return j.t.Read
	}
	visible := make([]string, 0, len(j.t.Read))
	for _, p := range j.t.Read {
		if !slices.Contains(j.t.Write, p) && slices.ContainsFunc(j.t.Tests, func(name string) bool { return testEntry(name, p) }) {
			continue
		}
		visible = append(visible, p)
	}
	return visible
}

func baselinePresets(t Task, before snapshot) []string {
	var names []string
	for _, name := range t.Tests {
		for p, f := range before {
			if f.Exists && strings.TrimSpace(f.Text) != "" && testEntry(name, p) {
				names = append(names, name)
				break
			}
		}
	}
	return names
}

// Rebuild from the latest implementation on every attempt. Never reuse a
// successful baseline from an earlier implementation or parent draft.
func originalTests(before, after snapshot) (snapshot, bool) {
	var base snapshot
	for p, f := range after {
		if f == before[p] || !testingFile.MatchString(p) || fixedConfig.MatchString(p) {
			continue
		}
		if base == nil {
			base = maps.Clone(after)
		}
		base[p] = before[p]
	}
	if base == nil {
		return after, false
	}
	return base, true
}

func (j *Job) canRepairImplementation() bool {
	return slices.ContainsFunc(j.t.Write, func(path string) bool { return !testingFile.MatchString(path) && !fixedConfig.MatchString(path) })
}

func (j *Job) failureStage() string {
	if j.report.Baseline == "failed" {
		return "original tests"
	}
	return "draft checks"
}

func runTest(ctx context.Context, j *Job, ask func(string) bool) string {
	names := j.report.OriginalPresets
	separate := false
	j.mu.Lock()
	j.report.Test = "pending"
	if len(names) > 0 {
		j.report.Baseline = "pending"
	}
	j.report.FailedPreset = ""
	j.feedback = ""
	j.mu.Unlock()
	if len(names) > 0 {
		base, different := originalTests(j.before, j.after)
		separate = different
		for _, name := range names {
			result := runSnapshot(ctx, j, ask, name, base, true)
			if result != "passed" {
				j.mu.Lock()
				j.report.Baseline = result
				j.report.FailedPreset = name
				j.mu.Unlock()
				return result
			}
		}
		j.mu.Lock()
		j.report.Baseline = "passed"
		j.mu.Unlock()
	}
	for _, name := range j.t.Tests {
		if !separate && slices.Contains(names, name) {
			continue
		}
		result := oneTest(ctx, j, ask, name)
		if result != "passed" {
			j.mu.Lock()
			j.report.FailedPreset = name
			j.mu.Unlock()
			return result
		}
	}
	return "passed"
}
