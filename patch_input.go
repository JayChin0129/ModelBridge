package main

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

const patchFormat = mistake("invalid_patch_format: use replace_text with path, old_text and new_text, one exact match at a time. Never send a diff or patch string")

func batchTool(name string) bool { return name == "replace_many" || name == "apply_patch" }
func mutationTool(name string) bool {
	return batchTool(name) || name == "create_file" || name == "edit_file" || name == "replace_text"
}

// Accept only structural variants of an exact replacement. Never execute text patches.
func decodeEdits(raw string, batch bool) ([]Edit, error) {
	var one Edit
	if strict(raw, &one) == nil && one.Path != "" {
		return []Edit{one}, nil
	}
	if !batch {
		return nil, patchFormat
	}
	var wrapper struct {
		Edits json.RawMessage `json:"edits"`
	}
	if strict(raw, &wrapper) == nil && len(wrapper.Edits) > 0 {
		raw = string(wrapper.Edits)
	}
	if strings.HasPrefix(strings.TrimSpace(raw), "\"") {
		var decoded string
		if strict(raw, &decoded) != nil {
			return nil, patchFormat
		}
		raw = decoded
	}
	var list []Edit
	if strict(raw, &list) != nil || len(list) == 0 || len(list) > 32 {
		return nil, patchFormat
	}
	return list, nil
}

// Check every path before returning any retryable matching error.
func (j *Job) checkTargets(edits []Edit) error {
	missing := false
	for _, x := range edits {
		if x.Path == "" {
			missing = true
			continue
		}
		if !valid(x.Path) || !slices.Contains(j.t.Read, x.Path) || !slices.Contains(j.t.Write, x.Path) {
			return errors.New("patch_target_not_authorized")
		}
	}
	if missing {
		return patchFormat
	}
	return nil
}

func mutationTargets(c call) []string {
	if batchTool(c.Function.Name) || c.Function.Name == "replace_text" {
		edits, e := decodeEdits(c.Function.Args, batchTool(c.Function.Name))
		if e != nil {
			return []string{""}
		}
		paths := make([]string, 0, len(edits))
		for _, x := range edits {
			paths = append(paths, x.Path)
		}
		return paths
	}
	var v struct{ Path string }
	_ = json.Unmarshal([]byte(c.Function.Args), &v)
	return []string{v.Path}
}
