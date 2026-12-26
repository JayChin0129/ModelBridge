package main

import (
	"encoding/json"
	"errors"
	"github.com/pmezard/go-difflib/difflib"
	"golang.org/x/sys/windows"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

type Task struct {
	maxUSD        float64
	discovery     string
	ID            string   `json:"id"`
	Task          string   `json:"task"`
	Workspace     string   `json:"workspace"`
	Read          []string `json:"read_files"`
	Write         []string `json:"write_files"`
	Deny          []string `json:"forbidden_files,omitempty"`
	Interfaces    string   `json:"interfaces,omitempty"`
	Context       string   `json:"context,omitempty"`
	RequiredCalls []string `json:"required_calls,omitempty"`
	Requirements  []string `json:"requirements,omitempty"`
	Acceptance    []string `json:"acceptance"`
	Tests         []string `json:"approved_tests,omitempty" jsonschema:"Project-approved presets, local confirmation required"`
	Timeout       int      `json:"timeout_seconds"`
}

var denied = errors.New("scope_or_input_denied")
var nameRE = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,48}$`)
var component = regexp.MustCompile(`^[\pL\pN_@-][\pL\pN_@. -]*$`)
var device = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9¹²³]|lpt[0-9¹²³]) *(\.|$)`)
var blocked = regexp.MustCompile(`(?i)^(node_modules|vendor|dist|build|target|__pycache__|agents\.md|modelbridge\.exe|id_.*|.*(credential|secret|password|passwd|token|private.key|api.key|pgpass|kubeconfig|netrc|wallet|auth\.json|service.account|appsettings|\.prod\.env|database\.yml|config\.local|config\.production).*|.*\.(pem|key|pfx|p12|der|crt|jks|kdbx|db|sql|sqlite3?|exe|dll|cmd|bat|ps1))$`)
var secret = regexp.MustCompile(`(?i)(-----BEGIN [^-\n]*PRIVATE KEY|sk-[a-z0-9_-]{12,}|gh[pousr]_[a-z0-9]{12,}|github_pat_|AKIA[A-Z0-9]{16}|://[^/\s]+:[^/\s]+@|bearer\s+[a-z0-9._-]{8,}|(password|passwd|token|secret|api[_-]?key|database_url)["']?\s*[:=]\s*["']?[^\s"']{4,})`)

func clean(s string) bool {
	return len(s) <= 512*1024 && utf8.ValidString(s) && !strings.ContainsRune(s, 0) && !secret.MatchString(s)
}
func valid(p string) bool {
	if len(p) > 180 || !filepath.IsLocal(p) {
		return false
	}
	for _, c := range strings.Split(p, "/") {
		if !component.MatchString(c) || strings.TrimRight(c, ". ") != c || device.MatchString(c) || blocked.MatchString(c) {
			return false
		}
	}
	return true
}
func checkInfo(i os.FileInfo) error {
	if i.Mode()&os.ModeIrregular != 0 || i.Mode()&os.ModeSymlink != 0 {
		return denied
	}
	return nil
}
func attr(p string) error {
	ptr, e := windows.UTF16PtrFromString(p)
	if e != nil {
		return denied
	}
	a, e := windows.GetFileAttributes(ptr)
	if e != nil {
		return e
	}
	if a&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return denied
	}
	return nil
}

// Optional machine-specific exclusions stay outside the distributed source.
var reservedRoots []string

func protected(p string) bool {
	if strings.EqualFold(p, home) {
		return true
	}
	for _, dir := range reservedRoots {
		if strings.EqualFold(p, dir) {
			return true
		}
	}
	return false
}
func workspace(p string) (string, error) {
	p = filepath.FromSlash(p)
	if !filepath.IsAbs(p) || len(filepath.VolumeName(p)) != 2 || filepath.Clean(p) != p || len(p) <= 3 {
		return "", denied
	}
	cur := p[:3]
	drive, err := windows.UTF16PtrFromString(cur)
	if err != nil || windows.GetDriveType(drive) != windows.DRIVE_FIXED {
		return "", denied
	}
	for _, part := range strings.Split(p[3:], "\\") {
		if device.MatchString(part) || !component.MatchString(part) || strings.TrimRight(part, ". ") != part {
			return "", denied
		}
		cur = filepath.Join(cur, part)
		if protected(cur) {
			return "", denied
		}
		if attr(cur) != nil {
			return "", denied
		}
	}
	i, e := os.Stat(p)
	if e != nil || !i.IsDir() {
		return "", denied
	}
	return p, nil
}

type file struct {
	Text   string
	Exists bool
}
type snapshot map[string]file

func loadFile(r *os.Root, p string) (file, error) {
	if !valid(p) {
		return file{}, denied
	}
	cur := ""
	for _, part := range strings.Split(p, "/") {
		cur = filepath.Join(cur, part)
		if protected(filepath.Join(r.Name(), cur)) {
			return file{}, denied
		}
		i, e := r.Lstat(cur)
		if os.IsNotExist(e) {
			return file{}, nil
		}
		if e != nil || checkInfo(i) != nil || attr(filepath.Join(r.Name(), cur)) != nil {
			return file{}, denied
		}
		if i.Name() != part {
			return file{}, denied
		}
	}
	f, e := r.Open(p)
	if e != nil {
		return file{}, denied
	}
	defer f.Close()
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info) != nil || info.NumberOfLinks != 1 || info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0 {
		return file{}, denied
	}
	b, e := io.ReadAll(io.LimitReader(f, 512*1024+1))
	if !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
		return file{}, errors.New("unsupported_encoding_utf8_required")
	}
	if e != nil || !clean(string(b)) {
		return file{}, denied
	}
	return file{string(b), true}, nil
}
func capture(t Task, kind string, c Config) (snapshot, error) {
	b, _ := json.Marshal(t)
	for _, v := range append(append([]string{t.Task, t.Context, t.Interfaces}, t.Requirements...), t.Acceptance...) {
		if !clean(v) {
			return nil, denied
		}
	}
	if !nameRE.MatchString(t.ID) || strings.TrimSpace(t.Task) == "" || len(t.Acceptance) == 0 || t.Timeout < 5 || t.Timeout > 600 || len(b) > 16384 || !clean(string(b)) || len(t.Read)+len(t.Write) > 32 || len(t.Tests) > 5 || !validTests(t.Tests) {
		return nil, denied
	}
	ro := kind == "review" || kind == "analyze"
	if ro && (len(t.Write) > 0 || len(t.Tests) > 0) || !ro && len(t.Write) == 0 {
		return nil, denied
	}
	if c.Workspace == "" || filepath.FromSlash(t.Workspace) != c.Workspace {
		return nil, denied
	}
	w, e := workspace(c.Workspace)
	if e != nil {
		return nil, e
	}
	r, e := os.OpenRoot(w)
	if e != nil {
		return nil, denied
	}
	defer r.Close()
	s := snapshot{}
	total := 0
	for _, p := range t.Deny {
		if p == "" || strings.ContainsAny(p, "\\\\:*?") {
			return nil, denied
		}
	}
	for _, p := range append(append([]string{}, t.Write...), t.Read...) {
		for _, d := range t.Deny {
			if strings.EqualFold(p, d) || strings.HasPrefix(strings.ToLower(p), strings.ToLower(d)+"/") {
				return nil, denied
			}
		}
		for k := range s {
			if k != p && strings.EqualFold(k, p) {
				return nil, denied
			}
		}
		if _, ok := s[p]; ok {
			continue
		}
		f, e := loadFile(r, p)
		if e != nil {
			return nil, e
		}
		total += len(f.Text)
		if total > 1024*1024 {
			return nil, denied
		}
		s[p] = f
	}
	if slices.Contains(t.Tests, "node-test") {
		if _, ok := s["test.cjs"]; !ok {
			return nil, denied
		}
	}
	return s, nil
}
func paths(s snapshot) []string {
	var a []string
	for p := range s {
		a = append(a, p)
	}
	sort.Strings(a)
	return a
}
func changes(a, b snapshot) []string {
	var out []string
	for _, p := range paths(a) {
		if a[p] != b[p] {
			out = append(out, p)
		}
	}
	return out
}
func lines(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.SplitAfter(s, "\n")
	n := len(parts) - 1
	if parts[n] == "" {
		return parts[:n]
	}
	parts[n] += "\n\\ No newline at end of file\n"
	return parts
}
func diff(a, b snapshot) string {
	var out strings.Builder
	for _, p := range changes(a, b) {
		old := "a/" + p
		if !a[p].Exists {
			old = "/dev/null"
		}
		x, _ := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{A: lines(a[p].Text), B: lines(b[p].Text), FromFile: old, ToFile: "b/" + p, Context: 3})
		if x == "" {
			x = "created empty " + p + "\n"
		}
		out.WriteString(x)
		out.WriteByte('\n')
	}
	return out.String()
}
