package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type Project struct {
	Discover                        []string `json:",omitempty"`
	ID, Name, Root, Identity, Model string
	Enabled                         bool
	Read, Write, Deny, Tests        []string
}
type Config struct {
	Lean             bool `json:",omitempty"`
	Workspace, Model string
	USD              *Price
	Projects         []Project
	Concurrency      int
	CNYPerUSD        float64
	RetentionDays    int
	current          Project
	managed          bool
}

func identity(root string) (string, error) {
	f, e := os.Open(root)
	if e != nil {
		return "", denied
	}
	defer f.Close()
	var v windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &v) != nil {
		return "", denied
	}
	return fmt.Sprintf("%x-%x-%x", v.VolumeSerialNumber, v.FileIndexHigh, v.FileIndexLow), nil
}
func newProject(p, model string) (Project, error) {
	w, e := workspace(strings.TrimRight(filepath.FromSlash(p), "\\"))
	if e != nil {
		return Project{}, denied
	}
	id, e := identity(w)
	if e != nil {
		return Project{}, e
	}
	return Project{ID: rand.Text(), Name: filepath.Base(w), Root: w, Identity: id, Model: model, Enabled: true, Read: []string{"./"}, Write: []string{"./"}, Deny: []string{"credentials/", "secrets/"}, Tests: []string{"node-test"}}, nil
}
func inside(p, root string) bool {
	return strings.EqualFold(p, root) || strings.HasPrefix(strings.ToLower(p), strings.ToLower(root)+"\\")
}
func matches(p Project, q string) bool {
	return q != "" && (strings.EqualFold(p.Name, q) || strings.EqualFold(p.ID, q) || strings.EqualFold(p.Root, filepath.FromSlash(q)))
}
func validate(c Config) error {
	if c.Concurrency < 1 || c.Concurrency > 8 || c.RetentionDays < 0 || c.CNYPerUSD < 0 || c.CNYPerUSD > 10000 || !modelOK(c.Model) || c.USD != nil && (c.USD.Hit <= 0 || c.USD.Miss <= 0 || c.USD.Output <= 0) {
		return errors.New("invalid_config")
	}
	for i, p := range c.Projects {
		if !modelOK(p.Model) || !component.MatchString(p.Name) || !nameRE.MatchString(p.ID) || p.Identity == "" || !filepath.IsAbs(p.Root) || filepath.Clean(p.Root) != p.Root || inside(home, p.Root) || !validTests(p.Tests) {
			return denied
		}
		for _, q := range c.Projects[:i] {
			if matches(q, p.Name) || matches(q, p.ID) || q.Identity == p.Identity || inside(q.Root, p.Root) || inside(p.Root, q.Root) {
				return errors.New("duplicate_or_nested_project")
			}
		}
	}
	return nil
}
func modelOK(s string) bool { return s == "deepseek-flash" || s == "deepseek-v4-pro" }
func configPath() string    { return filepath.Join(home, "config.json") }
func readConfig() (Config, error) {
	c := Config{Model: "deepseek-flash", USD: &Price{.003, .15, .6}, Concurrency: 3, managed: true}
	b, e := os.ReadFile(configPath())
	if e == nil {
		c.USD = nil
		if strict(string(b), &c) != nil {
			return c, errors.New("invalid_config")
		}
		if c.Workspace != "" {
			if len(c.Projects) > 0 {
				return c, denied
			}
			p, e := newProject(c.Workspace, c.Model)
			if e != nil {
				return c, errors.New("legacy_workspace_unavailable")
			}
			p.ID = "legacy-" + p.Identity
			c.Projects = []Project{p}
			c.Workspace = ""
		}
	} else if !os.IsNotExist(e) {
		return c, denied
	}
	return c, validate(c)
}
func persist(c Config) error {
	if e := validate(c); e != nil {
		return e
	}
	b, e := json.MarshalIndent(c, "", "  ")
	if e != nil {
		return e
	}
	path := configPath()
	tmp := path + "." + rand.Text()
	defer os.Remove(tmp)
	if e = os.WriteFile(tmp, b, 0600); e != nil {
		return e
	}
	return os.Rename(tmp, path)
}
func projectCLI(c Config, args []string) error {
	if len(args) == 1 && args[0] == "list" {
		printJSON(c.Projects)
		return nil
	}
	if len(args) >= 2 && args[0] == "discover" {
		for _, dir := range args[2:] {
			if !valid(dir) || len(dir) > 120 {
				return denied
			}
		}
		for i, p := range c.Projects {
			if matches(p, args[1]) {
				c.Projects[i].Discover = slices.Clone(args[2:])
				return persist(c)
			}
		}
		return errors.New("unknown_project")
	}
	if len(args) >= 2 && args[0] == "tests" {
		if !validTests(args[2:]) {
			return errors.New("invalid_test_preset")
		}
		for i, p := range c.Projects {
			if matches(p, args[1]) {
				c.Projects[i].Tests = slices.Clone(args[2:])
				return persist(c)
			}
		}
		return errors.New("unknown_project")
	}
	if len(args) != 2 {
		return errors.New("project add|remove|info|enable|disable NAME or list")
	}
	op, q := args[0], args[1]
	if op == "add" {
		p, e := newProject(q, c.Model)
		if e != nil {
			return e
		}
		c.Projects = append(c.Projects, p)
		if e = persist(c); e != nil {
			return e
		}
		printJSON(p)
		return nil
	}
	for i, p := range c.Projects {
		if matches(p, q) {
			switch op {
			case "info":
				var last time.Time
				for _, r := range history() {
					if r.ProjectID == p.ID && r.Started.After(last) {
						last = r.Started
					}
				}
				var used any
				if !last.IsZero() {
					used = last
				}
				printJSON(M{"project": p, "last_used": used, "valid": currentRoot(p)})
				return nil
			case "enable", "disable":
				if op == "enable" && !currentRoot(p) {
					return denied
				}
				c.Projects[i].Enabled = op == "enable"
			case "remove":
				c.Projects = slices.Delete(c.Projects, i, i+1)
			default:
				return denied
			}
			return persist(c)
		}
	}
	return errors.New("unknown_project")
}
func currentRoot(p Project) bool {
	w, e := workspace(p.Root)
	if e != nil {
		return false
	}
	id, e := identity(w)
	return e == nil && id == p.Identity
}
func allowed(path string, patterns []string) bool {
	for _, v := range patterns {
		if v == "./" || strings.EqualFold(path, v) || strings.HasSuffix(v, "/") && strings.HasPrefix(strings.ToLower(path), strings.ToLower(v)) {
			return true
		}
	}
	return false
}
func policy(p Project, t Task) bool {
	if t.discovery != "" && !slices.Contains(p.Discover, t.discovery) {
		return false
	}
	if !p.Enabled || !currentRoot(p) {
		return false
	}
	for _, x := range t.Read {
		if !allowed(x, p.Read) || allowed(x, p.Deny) {
			return false
		}
	}
	for _, x := range t.Write {
		if !allowed(x, p.Write) || allowed(x, p.Deny) {
			return false
		}
	}
	for _, x := range t.Tests {
		if !slices.Contains(p.Tests, x) {
			return false
		}
	}
	return true
}
func (c Config) resolve(q string, t Task) (Config, error) {
	if !c.managed {
		return c, nil
	}
	prior := c.Projects
	fresh, e := readConfig()
	if e != nil {
		return c, denied
	}
	for _, old := range prior {
		if strings.HasPrefix(old.ID, "legacy-") {
			for _, now := range fresh.Projects {
				if old.Root == now.Root && old.Identity != now.Identity {
					return c, denied
				}
			}
		}
	}
	c = fresh
	cwd, _ := os.Getwd()
	for _, p := range c.Projects {
		if inside(cwd, p.Root) {
			if q != "" && !matches(p, q) {
				return c, denied
			}
			q = p.ID
		}
	}
	if q == "" {
		return c, errors.New("specify_authorized_project")
	}
	for _, p := range c.Projects {
		if matches(p, q) {
			if t.Workspace != "" && !strings.EqualFold(filepath.FromSlash(t.Workspace), p.Root) || !policy(p, t) {
				return c, denied
			}
			c.current = p
			c.Workspace = p.Root
			if p.Model != c.Model && c.USD != nil {
				if p.Model == "deepseek-v4-pro" {
					c.USD = &Price{.022, .66, 1.98}
				} else {
					c.USD = &Price{.003, .15, .6}
				}
			}
			c.Model = p.Model
			return c, nil
		}
	}
	return c, denied
}
func (j *Job) authorized() bool {
	if j.report.Kind == "ask" || !j.cfg.managed {
		return true
	}
	c, e := j.cfg.resolve(j.cfg.current.ID, j.t)
	return e == nil && c.current.Identity == j.cfg.current.Identity && c.Model == j.cfg.Model
}
