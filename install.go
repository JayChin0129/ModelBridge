package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func codexPath() string {
	if p, e := exec.LookPath("codex.exe"); e == nil && filepath.IsAbs(p) {
		return p
	}
	p, e := exec.LookPath("codex.cmd")
	if e != nil || !filepath.IsAbs(p) {
		return ""
	}
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(p), "node_modules", "@openai", "codex", "node_modules", "@openai", "codex-win32-*", "vendor", "*", "bin", "codex.exe"))
	if len(files) == 1 {
		return files[0]
	}
	return ""
}
func codexHome() string {
	if h := os.Getenv("CODEX_HOME"); h != "" {
		return h
	}
	d, _ := os.UserHomeDir()
	return filepath.Join(d, ".codex")
}

type registration struct {
	Name      string
	Enabled   bool
	Transport struct {
		Command string
		Args    []string
		Type    string
	}
}

func registrationState(bin, exe string) string {
	if bin == "" {
		return "cli_missing"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "mcp", "list", "--json")
	cmd.Dir = home
	b, e := cmd.Output()
	var a []registration
	if e != nil || json.Unmarshal(b, &a) != nil {
		return "invalid_config_or_cli"
	}
	state := "absent"
	for _, r := range a {
		path := r.Transport.Command
		if !strings.EqualFold(r.Name, "modelbridge") && !strings.EqualFold(filepath.Base(path), "modelbridge.exe") && !strings.EqualFold(path, exe) {
			continue
		}
		if state != "absent" {
			return "duplicate"
		}
		state = "different_or_invalid"
		if r.Name == "modelbridge" && r.Transport.Type == "stdio" && strings.EqualFold(path, exe) && slices.Equal(r.Transport.Args, []string{"serve"}) {
			if r.Enabled {
				state = "registered"
			} else {
				state = "disabled"
			}
		}
	}
	return state
}
func probe(exe string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	c := mcp.NewClient(&mcp.Implementation{Name: "doctor", Version: version}, nil)
	s, e := c.Connect(ctx, &mcp.CommandTransport{Command: exec.CommandContext(ctx, exe, "serve")}, nil)
	if e != nil {
		return false
	}
	defer s.Close()
	tools, e := s.ListTools(ctx, nil)
	if e != nil {
		return false
	}
	for _, t := range tools.Tools {
		if t.Name == "deepseek_delegate" {
			return true
		}
	}
	return false
}
func install(add bool) error {
	return registerCodex(add, func(op, exe, file string) bool {
		fmt.Printf("%s modelbridge %s\n%s\nType YES to confirm: ", op, exe, file)
		var answer string
		_, e := fmt.Scanln(&answer)
		return e == nil && answer == "YES"
	})
}
func registerCodex(add bool, approveChange func(string, string, string) bool) error {
	bin := codexPath()
	exe, _ := os.Executable()
	state := registrationState(bin, exe)
	if add && state == "registered" || !add && state == "absent" {
		fmt.Println(state)
		return nil
	}
	if add && state != "absent" || !add && state != "registered" && state != "disabled" {
		return errors.New("refusing conflicting registration: " + state)
	}
	if add && !probe(exe) {
		return errors.New("stdio_probe_failed")
	}
	dir := codexHome()
	if !filepath.IsAbs(dir) || attr(dir) != nil {
		return errors.New("invalid CODEX_HOME")
	}
	file := filepath.Join(dir, "config.toml")
	b, e := os.ReadFile(file)
	if e != nil && !os.IsNotExist(e) || e == nil && attr(file) != nil {
		return denied
	}
	op := "install"
	if !add {
		op = "uninstall"
	}
	if !approveChange(op, exe, file) {
		return errors.New("cancelled")
	}
	now, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) || !bytes.Equal(now, b) {
		return errors.New("config_changed")
	}
	if b != nil {
		backup := file + fmt.Sprintf(".modelbridge-%d.bak", time.Now().UnixNano())
		if os.WriteFile(backup, b, 0600) != nil {
			return errors.New("backup_failed")
		}
		fmt.Println("Backup", backup)
	}
	args := []string{"mcp", "remove", "modelbridge"}
	want := "absent"
	if add {
		args = []string{"mcp", "add", "modelbridge", "--", exe, "serve"}
		want = "registered"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = home
	if cmd.Run() != nil || registrationState(bin, exe) != want {
		return errors.New("change_not_verified_check_backup")
	}
	fmt.Println(want)
	return nil
}
func diagnose(cfg Config, has bool) bool {
	exe, _ := os.Executable()
	bin := codexPath()
	state := registrationState(bin, exe)
	ok := probe(exe)
	deps := map[string]string{}
	for _, n := range []string{"git", "node", "go", "gofmt"} {
		deps[n] = program(n)
	}
	enabled := 0
	available := map[string][]string{}
	tips := []string{}
	for _, p := range cfg.Projects {
		if p.Enabled {
			if !currentRoot(p) {
				tips = append(tips, p.Name+": check project identity")
				continue
			}
			enabled++
			for _, x := range p.Tests {
				if capable(x, p.Root) {
					available[p.Name] = append(available[p.Name], x)
				}
			}
		}
	}
	if enabled == 0 {
		tips = append(tips, "project add <absolute path>")
	}
	if !has {
		tips = append(tips, "run setup")
	}
	if state == "absent" {
		tips = append(tips, "run install")
	} else if state != "registered" {
		tips = append(tips, "check Codex CLI and mcp list")
	}
	if !ok {
		tips = append(tips, "check EXE path and config.json")
	}
	if deps["git"] == "" {
		tips = append(tips, "Git with worktree --orphan required")
	}
	printJSON(M{"version": version, "codex_cli": bin, "registration": state, "local_stdio": ok, "credential": has, "model": cfg.Model, "authorized_projects": enabled, "dependencies": deps, "available_tests": available, "tips": tips})
	return state == "registered" && ok && has && enabled > 0 && deps["git"] != ""
}
