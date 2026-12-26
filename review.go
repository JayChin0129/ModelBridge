package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

type DiffQuery struct {
	ID     string `json:"id"`
	View   string `json:"view,omitempty" jsonschema:"full (default), auto, summary or delta"`
	File   string `json:"file,omitempty"`
	Offset int    `json:"offset,omitempty" jsonschema:"Byte position from next_offset"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Page byte limit, 4 to 65536"`
}

func reviewSummary(a, b snapshot) []M {
	out := []M{}
	for _, p := range changes(a, b) {
		add, del := 0, 0
		for n, line := range strings.Split(diff(snapshot{p: a[p]}, snapshot{p: b[p]}), "\n") {
			if n < 2 {
				continue
			}
			if strings.HasPrefix(line, "+") {
				add++
			}
			if strings.HasPrefix(line, "-") {
				del++
			}
		}
		out = append(out, M{"path": p, "added": add, "removed": del, "new": !a[p].Exists, "test_file": testingFile.MatchString(p)})
	}
	return out
}
func changedTests(files []string) int {
	total := 0
	for _, path := range files {
		if testingFile.MatchString(path) {
			total++
		}
	}
	return total
}

// Only local facts may appear above the untrusted diff in the approval window.
func approvalReceipt(r Report) string {
	cost := "费用未知"
	if usd, ok := r.EstimatedUSD.([]float64); ok && len(usd) == 2 && r.Unknown+r.UnknownCache == 0 {
		cost = fmt.Sprintf("预估 $%.6f – $%.6f", usd[0], usd[1])
	}
	evidence := "未运行验证，请先核对结果"
	if r.Test == "passed" && len(r.Presets) > 0 {
		evidence = "通过预设 " + strings.Join(r.Presets, ", ") + "。仍需核对业务结果"
	}
	if r.Baseline == "passed" {
		evidence += "。原有测试预设通过 " + strings.Join(r.OriginalPresets, ", ")
	} else if r.Baseline == "none" {
		evidence += "。本次未使用可识别的原有测试"
	}
	if n := changedTests(r.Files); n > 0 {
		evidence += fmt.Sprintf("。含 %d 个测试文件改动，请独立核对断言", n)
	}
	return fmt.Sprintf("本次草稿  ·  %s  ·  %d 次请求  ·  %s\n%s\n将新建或覆盖 %d 个文件，确认前请检查完整差异。\n", r.Model, r.Calls, cost, evidence, len(r.Files))
}

func encodedSize(view, patch string, meta M) int {
	fields := M{"view": view, "diff": patch, "total_bytes": len(patch)}
	for k, v := range meta {
		fields[k] = v
	}
	data, _ := json.Marshal(fields)
	return len(data)
}

func (s *Service) review(q DiffQuery) (M, error) {
	j := s.lookup(q.ID)
	if j == nil {
		return nil, errors.New("unknown_task")
	}
	if q.Offset < 0 || q.Limit < 0 || q.Limit > 65536 || q.Limit > 0 && q.Limit < 4 {
		return nil, denied
	}
	var parent *Job
	if q.View == "auto" && (q.Offset > 0 || q.File != "") {
		return nil, errors.New("use_full_or_delta_for_pages_or_files")
	}
	if q.View == "delta" || q.View == "auto" {
		if id := j.status().ParentID; id != "" {
			parent = s.lookup(id)
		}
		if parent != nil && parent != j {
			parent.mu.Lock()
			defer parent.mu.Unlock()
		} else if q.View == "delta" {
			return nil, errors.New("parent_unavailable_use_full")
		} else {
			parent = nil
		}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.authorized() {
		return nil, denied
	}
	preview := j.report.State == "awaiting_approval" && j.approvalPreview
	if active(j.report.State) && !preview {
		return nil, errors.New("running")
	}
	a, b := j.before, j.after
	if preview && q.View == "delta" {
		return nil, errors.New("preview_use_full")
	}
	if preview && j.approvalFiles != nil {
		b = j.approvalFiles
	}
	out := M{"state": j.report.State, "test": j.report.Test, "presets": j.report.Presets, "preview": preview}
	if preview && j.baselinePreview {
		out["stage"] = "original_tests"
	}
	if j.report.Baseline != "" {
		out["baseline"] = j.report.Baseline
	}
	cursor := &j.fullCursor
	if q.View == "summary" {
		out["files"] = reviewSummary(a, b)
		out["repairs"] = j.report.Repairs
		out["retrieved"] = j.reviewed
		return out, nil
	}
	if q.View != "" && q.View != "full" && q.View != "auto" && q.View != "delta" {
		return nil, denied
	}
	out["view"] = "full"
	var patch string
	if parent != nil && parent.reviewed && parent.report.ID == j.report.ParentID && parent.authorized() {
		deltaInfo := M{"parent_id": parent.report.ID}
		if q.Offset == 0 {
			deltaInfo["final_files"] = reviewSummary(a, b)
		}
		useDelta := q.View == "delta"
		if q.View == "auto" && !preview {
			patch = diff(a, b)
			delta := diff(parent.after, b)
			// Compare JSON payloads including the mandatory final file inventory.
			// Use full on ties. Once a view is chosen, all pages use its own cursor.
			useDelta = encodedSize("delta", delta, deltaInfo) < encodedSize("full", patch, nil)
			if useDelta {
				patch = delta
			}
		}
		if useDelta {
			out["view"] = "delta"
			for key, value := range deltaInfo {
				out[key] = value
			}
			a = parent.after
			cursor = &j.deltaCursor
		}
	} else if q.View == "delta" {
		return nil, errors.New("retrieve_parent_or_use_full")
	}
	if q.File != "" {
		if _, ok := a[q.File]; !ok || a[q.File] == b[q.File] {
			return nil, denied
		}
		a, b = snapshot{q.File: a[q.File]}, snapshot{q.File: b[q.File]}
	}
	if patch == "" {
		patch = diff(a, b)
	}
	if q.Offset > len(patch) || q.Offset < len(patch) && !utf8.RuneStart(patch[q.Offset]) {
		return nil, denied
	}
	end := len(patch)
	if q.Limit > 0 && end-q.Offset > q.Limit {
		end = q.Offset + q.Limit
		for !utf8.RuneStart(patch[end]) {
			end--
		}
		out["next_offset"] = end
	}
	out["diff"] = patch[q.Offset:end]
	out["total_bytes"] = len(patch)
	// Fetching is a mechanical prerequisite only. Explicit approval still binds
	// the entire original/final snapshot, never a page or a draft delta.
	if !preview && q.File == "" && q.Offset <= *cursor {
		*cursor = max(*cursor, end)
		if end == len(patch) {
			j.reviewed = true
			out["digest"] = digest(j.before, j.after)
		}
	}
	return out, nil
}
