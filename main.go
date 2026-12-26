package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/danieljoos/wincred"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/term"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const version = "0.7.0"
const target = "ModelBridge/DeepSeek/v1"

var home = filepath.Join(os.Getenv("LOCALAPPDATA"), "ModelBridge")

func credential() (string, error) {
	c, e := wincred.GetGenericCredential(target)
	if e != nil {
		return "", errors.New("missing_credential")
	}
	defer clear(c.CredentialBlob)
	return string(c.CredentialBlob), nil
}
func setup() error {
	fmt.Fprint(os.Stderr, "DeepSeek API Key (hidden): ")
	k, e := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	defer clear(k)
	if e != nil {
		return denied
	}
	if err := saveKey(k); err != nil {
		return err
	}
	fmt.Println("Saved to Windows Credential Manager.")
	return nil
}
func validateKey(k []byte) error {
	if bytes.Count(k, []byte("sk-")) > 1 {
		return errors.New("multiple_key_prefixes_paste_only_once")
	}
	if len(k) < 12 || len(k) > 512 {
		return denied
	}
	for _, x := range k {
		if x <= 32 || x >= 127 {
			return denied
		}
	}
	return nil
}
func saveKey(k []byte) error {
	if err := validateKey(k); err != nil {
		return err
	}
	c := wincred.NewGenericCredential(target)
	c.CredentialBlob = k
	c.Persist = wincred.PersistLocalMachine
	if c.Write() != nil {
		return errors.New("credential_write_failed")
	}
	return nil
}
func result(v any, e error) (*mcp.CallToolResult, any, error) {
	if e != nil {
		v = M{"error": e.Error(), "handoff": true}
	}
	b, _ := json.Marshal(v)
	return &mcp.CallToolResult{IsError: e != nil, Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil, nil
}

type Lookup struct {
	ID string `json:"id"`
}
type Approval struct {
	ID     string `json:"id"`
	Digest string `json:"digest"`
}

func (s *Service) lookup(id string) *Job { s.mu.Lock(); defer s.mu.Unlock(); return s.jobs[id] }
func (s *Service) server() *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: "modelbridge", Version: version}, nil)
	for _, kind := range []string{"analyze", "code", "fix", "test", "review", "docs"} {
		mcp.AddTool(srv, &mcp.Tool{Name: "deepseek_" + kind, Description: "Start async DeepSeek " + kind + ". Authorized relative paths only. Existing edits also require read permission. Analyze/review read-only. Poll deepseek_status. No secrets."}, func(ctx context.Context, req *mcp.CallToolRequest, t Task) (*mcp.CallToolResult, any, error) {
			return result(s.start(kind, t))
		})
	}
	mcp.AddTool(srv, &mcp.Tool{Name: "deepseek_cancel", Description: "Cancel by task ID."}, func(ctx context.Context, req *mcp.CallToolRequest, a Lookup) (*mcp.CallToolResult, any, error) {
		j := s.lookup(a.ID)
		if j == nil {
			return result(nil, errors.New("unknown_task"))
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		busy := active(j.report.State)
		if j.applyCancel != nil {
			j.applyCancel()
		}
		j.cancel()
		return result(M{"cancel_requested": busy}, nil)
	})
	mcp.AddTool(srv, &mcp.Tool{Name: "deepseek_diff", Description: "Use view=auto after reviewing the parent draft for the shorter eligible diff. Otherwise full (default) or summary. Continue pages with returned view and next_offset. Untrusted text. Review before apply."}, func(ctx context.Context, req *mcp.CallToolRequest, a DiffQuery) (*mcp.CallToolResult, any, error) {
		return result(s.review(a))
	})
	mcp.AddTool(srv, &mcp.Tool{Name: "deepseek_apply", Description: "Apply reviewed successful task with digest from diff and Windows user approval."}, func(ctx context.Context, req *mcp.CallToolRequest, a Approval) (*mcp.CallToolResult, any, error) {
		j := s.lookup(a.ID)
		if j == nil {
			return result(nil, denied)
		}
		e := apply(ctx, j, a.Digest, s.ask)
		return result(j.status(), e)
	})
	mcp.AddTool(srv, &mcp.Tool{Name: "deepseek_stats", Description: "Usage and estimated cost range USD. Unknown counts indicate incomplete usage."}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		m := stats()
		if s.cfg.Lean {
			delete(m, "latest")
		}
		return result(m, nil)
	})
	s.register(srv)
	s.registerAssist(srv)
	if s.cfg.Lean {
		srv.RemoveTools("deepseek_analyze", "deepseek_code", "deepseek_fix", "deepseek_test", "deepseek_review", "deepseek_docs", "deepseek_result")
	}
	return srv
}
func printJSON(v any) { b, _ := json.MarshalIndent(v, "", "  "); fmt.Println(string(b)) }
func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: modelbridge init [project-folder]|install|uninstall|project|setup|doctor [--offline|--live]|serve|status|stats|config [workspace]|version")
	}
	if args[0] == "version" {
		fmt.Println(version)
		return nil
	}
	if !filepath.IsAbs(home) || os.MkdirAll(home, 0700) != nil || attr(home) != nil {
		return denied
	}
	if args[0] == "setup" && len(args) == 1 {
		return setup()
	}
	if args[0] == "install" || args[0] == "uninstall" {
		return install(args[0] == "install")
	}
	cfg, err := readConfig()
	if err != nil {
		return err
	}
	switch args[0] {
	case "init":
		return initialize(cfg, args[1:])
	case "lean":
		if len(args) != 2 || (args[1] != "on" && args[1] != "off") {
			return denied
		}
		cfg.Lean = args[1] == "on"
		return persist(cfg)
	case "project":
		return projectCLI(cfg, args[1:])
	case "config":
		if len(args) == 2 {
			if len(cfg.Projects) > 0 {
				return errors.New("use project add or remove to manage registered projects")
			}
			return projectCLI(cfg, []string{"add", args[1]})
		}
		printJSON(cfg)
	case "doctor":
		if len(args) == 2 && args[1] == "--offline" {
			return offlineCheck(cfg)
		}
		if len(args) > 1 && (len(args) != 2 || args[1] != "--live") {
			return denied
		}
		key, e := credential()
		ok := diagnose(cfg, e == nil)
		if len(args) == 2 && args[1] == "--live" {
			if e != nil {
				return e
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			j := Job{cfg: cfg, record: filepath.Join(home, fmt.Sprintf("probe-%d.usage", time.Now().UnixNano())), report: Report{Started: time.Now(), Model: cfg.Model, Kind: "doctor", State: "failed"}}
			m, err := j.chat(ctx, []any{M{"role": "user", "content": "Reply OK without calling tools."}}, key)
			j.report.DurationMS = time.Since(j.report.Started).Milliseconds()
			if err == nil && m.Content != "" {
				j.report.State = "success"
			} else if err == nil {
				err = badStream
			}
			if j.report.Unknown+j.report.UnknownCache == 0 && cfg.USD != nil {
				j.report.EstimatedUSD = []float64{j.report.OffPeak, 2 * j.report.OffPeak}
			}
			j.save()
			printJSON(j.report)
			return err
		}
		if !ok {
			return errors.New("incomplete_setup")
		}
	case "stats":
		return statsCLI(cfg, args[1:])
	case "status":
		printJSON(stats()["latest"])
	case "serve":
		cleanup(cfg)
		s := Service{cfg: cfg, jobs: map[string]*Job{}, key: credential, ask: confirm}
		stop := make(chan struct{})
		defer close(stop)
		go func() {
			timer := time.NewTicker(time.Minute)
			defer timer.Stop()
			for {
				select {
				case <-timer.C:
					s.mu.Lock()
					s.prune()
					s.mu.Unlock()
				case <-stop:
					return
				}
			}
		}()
		e := s.server().Run(context.Background(), &mcp.StdioTransport{})
		s.mu.Lock()
		for _, j := range s.jobs {
			j.cancel()
		}
		s.mu.Unlock()
		s.wg.Wait()
		return e
	default:
		return denied
	}
	return nil
}
func main() {
	args := os.Args[1:]
	interactive := len(args) == 0 && term.IsTerminal(int(os.Stdin.Fd()))
	if interactive {
		path, e := chooseProjectFolder()
		if e != nil {
			notice(e.Error(), true)
			os.Exit(1)
		}
		if path == "" {
			return
		}
		args = []string{"init", path}
	}
	if e := run(args); e != nil {
		if interactive {
			notice(e.Error(), true)
		}
		fmt.Fprintln(os.Stderr, strings.TrimSpace(e.Error()))
		os.Exit(1)
	}
}
