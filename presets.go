package main

import (
	"context"
	"golang.org/x/sys/windows"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var presets = []string{"node-test", "go-test", "go-vet", "gofmt", "typescript", "vite", "vitest"}

func validTests(xs []string) bool {
	for i, s := range xs {
		if !slices.Contains(presets, s) || slices.Contains(xs[:i], s) {
			return false
		}
	}
	return true
}
func program(name string) string {
	if p, e := exec.LookPath(name + ".exe"); e == nil && filepath.IsAbs(p) {
		return p
	}
	if name == "go" || name == "gofmt" {
		exe, _ := os.Executable()
		p := filepath.Join(filepath.Dir(exe), ".tools", "go", "bin", name+".exe")
		if attr(p) == nil {
			return p
		}
	}
	return ""
}

var jsTool = map[string]string{"typescript": "typescript/bin/tsc", "vite": "vite/bin/vite.js", "vitest": "vitest/vitest.mjs"}

func capable(name, w string) bool {
	switch name {
	case "go-test", "go-vet":
		return program("go") != ""
	case "gofmt":
		return program("gofmt") != ""
	case "node-test":
		return program("node") != ""
	}
	rel, ok := jsTool[name]
	return ok && program("node") != "" && attr(filepath.Join(w, "node_modules", rel)) == nil
}

type limitedOutput struct{ strings.Builder }

func (b *limitedOutput) Write(p []byte) (int, error) {
	n := len(p)
	b.Builder.Write(p[:min(n, 32768-b.Len())])
	return n, nil
}
func attach(pid uint32, job windows.Handle) error {
	h, e := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if e != nil {
		return e
	}
	defer windows.CloseHandle(h)
	if e = windows.AssignProcessToJobObject(job, h); e != nil {
		return e
	}
	ss, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if e != nil {
		return e
	}
	defer windows.CloseHandle(ss)
	var th windows.ThreadEntry32
	th.Size = uint32(unsafe.Sizeof(th))
	for e = windows.Thread32First(ss, &th); e == nil; e = windows.Thread32Next(ss, &th) {
		if th.OwnerProcessID == pid {
			t, e := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, th.ThreadID)
			if e != nil {
				return e
			}
			defer windows.CloseHandle(t)
			_, e = windows.ResumeThread(t)
			return e
		}
	}
	return denied
}

// Start suspended so no test code runs before process-tree containment.
func runTree(cmd *exec.Cmd) error {
	h, e := windows.CreateJobObject(nil, nil)
	if e != nil {
		return denied
	}
	defer windows.CloseHandle(h)
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, e = windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); e != nil {
		return denied
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW}
	cmd.WaitDelay = time.Second
	if cmd.Start() != nil {
		return denied
	}
	if attach(uint32(cmd.Process.Pid), h) != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return denied
	}
	return cmd.Wait()
}

var diagnostic = regexp.MustCompile(`(?i)(error|fail|assert|expected|actual|panic|undefined|\.\w+[:(]\d+|^[-+] |^\S+\.go$)`)
var privatePath = regexp.MustCompile(`(?i)([a-z]:[\\/]|[/\\]{2}|/(home|users|tmp)/)\S+`)
var regexpSensitive = regexp.MustCompile(`(?i)(key|secret|passw|bearer|token|credential|cookie|auth|sk-|gh[pousr]_|access.id|connection.string|database.url|\S+@\S+)`)
var opaque = regexp.MustCompile(`[A-Za-z0-9_+=/-]{28,}`)
var ansi = regexp.MustCompile("\x1b\\[[0-9;]*m")

func extract(s, w string) string {
	s = ansi.ReplaceAllString(s, "")
	if strings.Contains(s, "PRIVATE KEY") {
		return "redacted failure"
	}
	var a []string
	for _, line := range strings.Split(s, "\n") {
		l := strings.TrimSpace(strings.ReplaceAll(line, w, "."))
		if len(a) >= 6 {
			break
		}
		if !diagnostic.MatchString(l) || regexpSensitive.MatchString(l) || !clean(l) || strings.ContainsAny(l, "\x1b\x00") || strings.Contains(l, "://") {
			continue
		}
		l = privatePath.ReplaceAllString(l, "[path]")
		l = opaque.ReplaceAllString(l, "[redacted]")
		a = append(a, clip(l, 160))
	}
	if len(a) == 0 {
		return "failed (no safe diagnostic)"
	}
	return strings.Join(a, "\n")
}

// Dependencies are executable input. Never traverse package links or copy
// hidden files such as .npmrc into the disposable project.
func copyPackages(ctx context.Context, src, dst string) error {
	if attr(src) != nil {
		return denied
	}
	r, e := os.OpenRoot(src)
	if e != nil {
		return e
	}
	defer r.Close()
	var size int64
	return fs.WalkDir(r.FS(), ".", func(p string, d fs.DirEntry, e error) error {
		if e != nil || ctx.Err() != nil {
			return denied
		}
		if p != "." && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if attr(filepath.Join(src, p)) != nil || d.Type()&os.ModeSymlink != 0 {
			return denied
		}
		out := filepath.Join(dst, p)
		if d.IsDir() {
			return os.Mkdir(out, 0700)
		}
		if !d.Type().IsRegular() {
			return denied
		}
		f, e := r.Open(p)
		if e != nil {
			return e
		}
		defer f.Close()
		var stat windows.ByHandleFileInformation
		if windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &stat) != nil || stat.NumberOfLinks != 1 {
			return denied
		}
		size += (int64(stat.FileSizeHigh) << 32) + int64(stat.FileSizeLow)
		if size > 512<<20 {
			return denied
		}
		g, e := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return e
		}
		_, e = io.Copy(g, f)
		if g.Close() != nil {
			return denied
		}
		return e
	})
}
func oneTest(ctx context.Context, j *Job, ask func(string) bool, name string) string {
	return runSnapshot(ctx, j, ask, name, j.after, false)
}
func runSnapshot(ctx context.Context, j *Job, ask func(string) bool, name string, files snapshot, baseline bool) string {
	stage := "草稿验证"
	if baseline {
		stage = "原有测试验收（本次不使用新增或追加的测试）"
	}

	if !j.authorized() || !capable(name, j.cfg.Workspace) {
		return "unavailable"
	}
	w, done, e := isolate(ctx, files)
	if e != nil {
		return "unavailable"
	}
	defer done()
	deps := filepath.Join(j.cfg.Workspace, "node_modules")
	bin := program("node")
	args := []string{}
	switch name {
	case "go-test", "go-vet":
		bin = program("go")
		args = []string{strings.TrimPrefix(name, "go-"), "./..."}
	case "gofmt":
		bin = program("gofmt")
		args = []string{"-l", "."}
	case "node-test":
		if !files["test.cjs"].Exists {
			return "unavailable"
		}
		args = []string{"--permission", "--allow-fs-read=.", "--allow-fs-read=" + deps, "test.cjs"}
	default:
		args = []string{filepath.Join("node_modules", jsTool[name])}
		switch name {
		case "typescript":
			args = append(args, "--noEmit", "--pretty", "false")
		case "vite":
			args = append(args, "build")
		case "vitest":
			args = append(args, "run", "--maxWorkers=1")
		default:
			return "unavailable"
		}
	}
	if bin == "" || strings.ContainsAny(deps, "*,;") || attr(deps) != nil && !isMissing(deps) {
		return "unavailable"
	}
	j.mu.Lock()
	j.report.State = "awaiting_approval"
	j.approvalPreview = true
	j.approvalFiles = files
	j.baselinePreview = baseline
	j.save()
	j.mu.Unlock()
	defer func() {
		j.mu.Lock()
		j.approvalPreview = false
		j.approvalFiles = nil
		j.baselinePreview = false
		j.mu.Unlock()
	}()
	if !approve(ctx, ask, stage+"  ·  "+name+"\n"+"测试可在当前账户执行任意代码，可能读写其他文件或联网。临时副本不是安全沙箱。请仅批准已审查的可信代码和依赖。\n"+w+"\n任务 "+j.t.ID+"\n项目 "+j.cfg.Workspace+"\n"+bin+" "+strings.Join(args, " ")+"\n"+strings.Join(paths(files), ", ")+"\nSHA256 "+digest(j.before, files)+"\n允许本次执行和发送脱敏错误摘要？"+patchSeparator+diff(j.before, files)) {
		return "denied"
	}
	if !j.authorized() {
		return "denied"
	}
	j.phase("testing")
	r, e := os.OpenRoot(w)
	if e != nil {
		return "unavailable"
	}
	defer r.Close()
	for p, f := range files {
		if actual, e := loadFile(r, p); e != nil || actual != f {
			return "unavailable"
		}
	}
	if jsTool[name] != "" {
		if attr(deps) != nil || copyPackages(ctx, deps, filepath.Join(w, "node_modules")) != nil {
			return "unavailable"
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = w
	base := filepath.Dir(w)
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "TEMP=" + base, "TMP=" + base, "PATH=" + filepath.Dir(bin) + ";" + filepath.Join(os.Getenv("SystemRoot"), "System32"), "USERPROFILE=" + base, "HOME=" + base, "GOWORK=off", "GOENV=off", "GOTOOLCHAIN=local", "GOFLAGS=-mod=readonly", "CGO_ENABLED=0", "GOPROXY=off", "GOSUMDB=off", "GOCACHE=" + filepath.Join(base, "cache"), "GOPATH=" + filepath.Join(base, "gp"), "CI=1", "NO_COLOR=1"}
	if name == "node-test" {
		cmd.Env = append(cmd.Env, "NODE_PATH="+deps)
	}
	buf := &limitedOutput{}
	cmd.Stdout = buf
	cmd.Stderr = buf
	e = runTree(cmd)
	if e == denied {
		return "unavailable"
	}
	if ctx.Err() != nil {
		return "timeout"
	}
	if e != nil || name == "gofmt" && buf.Len() > 0 {
		j.feedback = name + ": " + extract(buf.String(), w)
		return "failed"
	}
	j.feedback = ""
	return "passed"
}
