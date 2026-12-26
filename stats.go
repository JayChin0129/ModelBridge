package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func history() []Report {
	rows := []Report{}
	entries, _ := os.ReadDir(home)
	for _, v := range entries {
		if v.IsDir() || !strings.HasSuffix(v.Name(), ".usage") {
			continue
		}
		p := filepath.Join(home, v.Name())
		if attr(p) != nil {
			continue
		}
		b, e := os.ReadFile(p)
		var r Report
		if e != nil || json.Unmarshal(b, &r) != nil {
			continue
		}
		if active(r.State) && time.Since(r.Started) > 15*time.Minute {
			r.State = "interrupted"
		}
		rows = append(rows, r)
	}
	slices.SortFunc(rows, func(a, b Report) int { return b.Started.Compare(a.Started) })
	return rows
}
func stats() M { c, _ := readConfig(); return totals(c, time.Time{}, "") }
func statsCLI(c Config, args []string) error {
	var start time.Time
	project := ""
	n := time.Now()
	mid := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, n.Location())
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--today":
			start = mid
		case "--week":
			start = mid.AddDate(0, 0, -(int(n.Weekday())+6)%7)
		case "--month":
			start = mid.AddDate(0, 0, 1-n.Day())
		case "--project":
			i++
			if i >= len(args) {
				return denied
			}
			project = args[i]
		default:
			return denied
		}
	}
	res := totals(c, start, project)
	delete(res, "latest")
	printJSON(res)
	return nil
}
func ratio(a, b int) any {
	if b == 0 {
		return nil
	}
	return float64(a) / float64(b)
}
func totals(c Config, start time.Time, project string) M {
	rows := []Report{}
	by := map[string]int{}
	var in, out, hits, calls, miss, unknown, cache, repairs, completed, failed, duration, generated, applied, tested, verified, untested int
	var low, high float64
	for _, r := range history() {
		if r.Started.Before(start) || project != "" && !strings.EqualFold(project, r.Project) && project != r.ProjectID {
			continue
		}
		rows = append(rows, r)
		by[r.Project]++
		in += r.Input
		out += r.Output
		hits += r.Hits
		calls += r.Calls
		unknown += r.Unknown
		cache += r.UnknownCache
		repairs += r.Repairs
		if !active(r.State) {
			duration += int(r.DurationMS)
			if r.Test == "passed" || r.Test == "failed" {
				tested++
			}
			if r.Test == "passed" {
				verified++
			}
			if ready(r.State) || r.State == "applied" {
				completed++
				if r.State == "generated" {
					generated++
				}
				if r.State == "applied" {
					applied++
				}
				if r.Test == "not_requested" && r.Changed > 0 {
					untested++
				}
			} else {
				failed++
			}
		}
		if v, ok := r.EstimatedUSD.([]any); ok && len(v) == 2 {
			a, _ := v[0].(float64)
			b, _ := v[1].(float64)
			low += a
			high += b
		} else {
			miss++
		}
	}
	var usd, cny, hit any
	if unknown+cache == 0 {
		hit = ratio(hits, in)
	}
	if len(rows) > miss {
		usd = []float64{low, high}
		if c.CNYPerUSD > 0 {
			cny = []float64{low * c.CNYPerUSD, high * c.CNYPerUSD}
		}
	}
	return M{"tasks": len(rows), "per_project": by, "completed": completed, "failed": failed, "generated_only": generated, "untested_changes": untested, "applied": applied, "tested": tested, "test_passed": verified, "test_pass_rate": ratio(verified, tested), "average_ms": ratio(duration, completed+failed), "repairs": repairs, "calls": calls, "known_input": in, "known_output": out, "known_cache_hits": hits, "cache_hit_rate": hit, "unknown_usage_calls": unknown, "unknown_cache_calls": cache, "known_estimated_usd_range": usd, "known_estimated_cny_range": cny, "unpriced_tasks": miss, "latest": rows[:min(len(rows), 20)]}
}
