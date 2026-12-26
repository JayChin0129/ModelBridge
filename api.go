package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type M = map[string]any
type call struct {
	Index    int    `json:"index,omitempty"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name string `json:"name"`
		Args string `json:"arguments"`
	} `json:"function"`
}
type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	Calls   []call `json:"tool_calls,omitempty"`
}
type usage struct {
	In  *int `json:"prompt_tokens"`
	Out *int `json:"completion_tokens"`
	Hit *int `json:"prompt_cache_hit_tokens"`
}
type stream struct {
	Choices []struct {
		Delta  message
		Finish string `json:"finish_reason"`
	}
	Usage *usage
	Error json.RawMessage
}

var client = &http.Client{Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
var badStream = errors.New("invalid_or_incomplete_stream")

func parse(r io.Reader) (message, *usage, error) {
	m := message{Role: "assistant"}
	var u *usage
	finish := ""
	sc := bufio.NewScanner(io.LimitReader(r, 2<<20))
	sc.Buffer(make([]byte, 4096), 512<<10)
	var content strings.Builder
	var args [8]strings.Builder
	for sc.Scan() {
		l := sc.Text()
		if !strings.HasPrefix(l, "data:") {
			continue
		}
		l = strings.TrimSpace(l[5:])
		if l == "[DONE]" {
			if finish != "stop" && finish != "tool_calls" {
				return m, u, badStream
			}
			m.Content = content.String()
			for i := range m.Calls {
				c := &m.Calls[i]
				if c.ID == "" || c.Function.Name == "" {
					return m, u, badStream
				}
				c.Index = 0
				c.Type = "function"
				c.Function.Args = args[i].String()
			}
			return m, u, nil
		}
		var d stream
		if json.Unmarshal([]byte(l), &d) != nil || len(d.Error) > 0 {
			return m, u, badStream
		}
		if d.Usage != nil {
			u = d.Usage
		}
		for _, v := range d.Choices {
			if v.Finish != "" {
				finish = v.Finish
			}
			content.WriteString(v.Delta.Content)
			for _, c := range v.Delta.Calls {
				i := c.Index
				if i < 0 || i >= len(args) || i > len(m.Calls) {
					return m, u, badStream
				}
				if i == len(m.Calls) {
					m.Calls = append(m.Calls, call{})
				}
				a := &m.Calls[i]
				a.ID += c.ID
				a.Function.Name += c.Function.Name
				args[i].WriteString(c.Function.Args)
				if len(a.ID)+len(a.Function.Name) > 256 || args[i].Len() > 131072 {
					return m, u, badStream
				}
			}
		}
	}
	return m, u, badStream
}
func (j *Job) chat(ctx context.Context, msg []any, key string) (message, error) {
	payload := M{"model": j.cfg.Model, "messages": msg, "thinking": M{"type": "disabled"}, "stream": true, "stream_options": M{"include_usage": true}, "max_tokens": 8192}
	if j.report.Kind == "ask" {
		payload["max_tokens"] = 1500
	} else {
		payload["tools"] = toolset(j.t, j.singleEdits)
	}
	b, _ := json.Marshal(payload)
	if len(b) > 384*1024 {
		return message{}, errors.New("context_limit")
	}
	for {
		req, _ := http.NewRequestWithContext(ctx, "POST", "https://api.deepseek.com/chat/completions", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+key)
		j.mu.Lock()
		if err := j.budget.start(j.cfg.USD); err != nil {
			j.mu.Unlock()
			return message{}, err
		}
		j.report.Calls++
		if j.record != "" {
			j.save()
		}
		j.mu.Unlock()
		res, e := client.Do(req)
		if e != nil {
			j.account(nil)
			return message{}, errors.New("network_failure_usage_unknown")
		}
		if res.StatusCode != 200 {
			res.Body.Close()
			j.account(nil)
			if (res.StatusCode == 429 || res.StatusCode == 503) && !j.retried {
				j.retried = true
				n, e := strconv.Atoi(res.Header.Get("Retry-After"))
				if e != nil || n < 1 {
					n = 2
				}
				if n > 30 {
					return message{}, errors.New("backoff_required")
				}
				select {
				case <-ctx.Done():
					return message{}, ctx.Err()
				case <-time.After(time.Duration(n) * time.Second):
					continue
				}
			}
			return message{}, fmt.Errorf("api_http_%d", res.StatusCode)
		}
		m, u, e := parse(res.Body)
		res.Body.Close()
		j.account(u)
		return m, e
	}
}
func (j *Job) account(u *usage) {
	j.mu.Lock()
	defer j.mu.Unlock()
	r := &j.report
	defer j.budget.finish(r.OffPeak, r)
	if j.record != "" {
		defer j.save()
	}
	if u == nil || u.In == nil || u.Out == nil || *u.In < 0 || *u.Out < 0 {
		r.Unknown++
		return
	}
	r.Input += *u.In
	r.Output += *u.Out
	if u.Hit == nil || *u.Hit < 0 || *u.Hit > *u.In {
		r.UnknownCache++
		return
	}
	r.Hits += *u.Hit
	p := j.cfg.USD
	if p != nil {
		r.OffPeak += (float64(*u.Hit)*p.Hit + float64(*u.In-*u.Hit)*p.Miss + float64(*u.Out)*p.Output) / 1e6
	}
}
