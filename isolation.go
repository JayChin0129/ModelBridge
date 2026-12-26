package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func confirm(msg string) bool {
	if info, patch, ok := strings.Cut(msg, patchSeparator); ok {
		return reviewWindow(info, patch)
	}
	s, e := windows.UTF16PtrFromString(msg)
	if e != nil {
		return false
	}
	title, _ := windows.UTF16PtrFromString("ModelBridge • 本地授权")
	n, e := windows.MessageBox(0, s, title, 0x4|0x100|0x30|0x10000)
	return e == nil && n == 6
}
func isMissing(p string) bool { _, err := os.Lstat(p); return os.IsNotExist(err) }
func env() []string {
	return []string{"SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + os.TempDir(), "TMP=" + os.TempDir(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=NUL", "GIT_TERMINAL_PROMPT=0"}
}
func isolate(ctx context.Context, s snapshot) (string, func(), error) {
	base, e := os.MkdirTemp(home, "job-")
	if e != nil {
		return "", nil, e
	}
	cleanup := func() { os.RemoveAll(base) }
	w := filepath.Join(base, "tree")
	for _, args := range [][]string{{"init", "--bare", "--template=", "repo.git"}, {"--git-dir=repo.git", "worktree", "add", "--orphan", "-b", "task", "tree"}} {
		cmd := exec.CommandContext(ctx, "git.exe", args...)
		cmd.Dir = base
		cmd.Env = env()
		if !filepath.IsAbs(cmd.Path) || cmd.Run() != nil {
			cleanup()
			return "", nil, errors.New("git_worktree_failed")
		}
	}
	for p, f := range s {
		if f.Exists {
			if put(w, p, f.Text) != nil {
				cleanup()
				return "", nil, denied
			}
		}
	}
	return w, cleanup, nil
}
func put(w, p, v string) error {
	r, e := os.OpenRoot(w)
	if e != nil {
		return e
	}
	defer r.Close()
	if _, e := loadFile(r, p); e != nil {
		return e
	}
	if e = r.MkdirAll(filepath.Dir(p), 0700); e != nil {
		return e
	}
	return r.WriteFile(p, []byte(v), 0600)
}
func digest(a, b snapshot) string {
	h := sha256.New()
	for _, p := range paths(a) {
		fmt.Fprintf(h, "%q%t%q%t%q", p, a[p].Exists, a[p].Text, b[p].Exists, b[p].Text)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}
func approve(ctx context.Context, ask func(string) bool, msg string) bool {
	if ctx.Err() != nil {
		return false
	}
	ch := make(chan bool, 1)
	go func() { ch <- ask(msg) }()
	select {
	case ok := <-ch:
		return ok && ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

var applyLock sync.Mutex

func apply(ctx context.Context, j *Job, hash string, ask func(string) bool) error {
	j.mu.Lock()
	if !ready(j.report.State) || len(j.report.Files) == 0 || hash != digest(j.before, j.after) || !j.reviewed || !j.authorized() {
		j.mu.Unlock()
		return denied
	}
	ctx, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()
	j.applyCancel = cancel
	receipt := approvalReceipt(j.report)
	previous := j.report.State
	j.report.State = "awaiting_approval"
	j.mu.Unlock()
	if !approve(ctx, ask, receipt+j.cfg.Workspace+"\n任务 "+j.t.ID+"\n"+strings.Join(j.report.Files, "\n")+"\nSHA256 "+hash+"\n确认应用？"+patchSeparator+diff(j.before, j.after)) || ctx.Err() != nil {
		j.mu.Lock()
		j.report.State = previous
		j.report.ApplyResult = "rejected"
		j.save()
		j.mu.Unlock()
		return errors.New("apply_rejected")
	}
	applyLock.Lock()
	defer applyLock.Unlock()
	j.mu.Lock()
	defer j.mu.Unlock()
	j.report.State = previous
	if !j.authorized() || ctx.Err() != nil {
		return denied
	}
	// Serialize commits across independent Codex sessions as well as goroutines.
	ptr, err := windows.UTF16PtrFromString(filepath.Join(home, "apply.lock"))
	if err != nil {
		return denied
	}
	h, err := windows.CreateFile(ptr, windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return errors.New("another_apply_in_progress")
	}
	defer windows.CloseHandle(h)
	w, e := workspace(j.cfg.Workspace)
	if e != nil {
		return denied
	}
	r, e := os.OpenRoot(w)
	if e != nil {
		return denied
	}
	defer r.Close()
	conflict := errors.New("source_changed")
	for p, f := range j.before {
		now, e := loadFile(r, p)
		if e != nil || now != f {
			return conflict
		}
	}
	for i, p := range j.report.Files {
		if e := replace(r, p, j.before[p], j.after[p]); e != nil {
			for k := i - 1; k >= 0; k-- {
				q := j.report.Files[k]
				if replace(r, q, j.after[q], j.before[q]) != nil {
					return errors.New("partial_apply_check_files")
				}
			}
			return errors.New("apply_failed_check_files")
		}
	}
	j.report.State = "applied"
	j.report.ApplyResult = "applied"
	j.report.NeedsReview = false
	j.save()
	return nil
}
func replace(r *os.Root, p string, old, newFile file) error {
	if f, e := loadFile(r, p); e != nil || f != old {
		return denied
	}
	if !newFile.Exists {
		return r.Remove(p)
	}
	if e := r.MkdirAll(filepath.Dir(p), 0700); e != nil {
		return e
	}
	tmp := filepath.Join(filepath.Dir(p), fmt.Sprintf(".mb-%d.tmp", time.Now().UnixNano()))
	out, e := r.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	defer r.Remove(tmp)
	_, e = out.WriteString(newFile.Text)
	if out.Close() != nil || e != nil {
		return denied
	}
	if f, e := loadFile(r, p); e != nil || f != old {
		return denied
	}
	if !old.Exists {
		return r.Link(tmp, p)
	}
	return r.Rename(tmp, p)
}
