package main

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"github.com/danieljoos/wincred"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

//go:embed skills/modelbridge/SKILL.md skills/modelbridge/agents/openai.yaml
var skillFiles embed.FS

type initPlan struct {
	project                          Project
	scope                            string
	existing, hasKey, install, skill bool
	key                              []byte
}

func planInit(c Config, path string) (initPlan, error) {
	p, e := newProject(path, c.Model)
	if e != nil {
		return initPlan{}, errors.New("请选择本机固定磁盘中的普通项目目录，不能使用链接或磁盘根目录")
	}
	for _, old := range c.Projects {
		if strings.EqualFold(old.Root, p.Root) {
			if old.Identity != p.Identity || !old.Enabled {
				return initPlan{}, errors.New("项目已停用或目录身份已变化，请先核查原授权")
			}
			return initPlan{project: old, existing: true, scope: "读 " + strings.Join(old.Read, ", ") + "    写 " + strings.Join(old.Write, ", ") + "    禁止 " + strings.Join(old.Deny, ", ")}, nil
		}
	}
	p.Read, p.Write, p.Tests = nil, nil, nil
	c.Projects = append(c.Projects, p)
	if e := validate(c); e != nil {
		return initPlan{}, errors.New("项目与现有授权冲突，请检查同名项目或父子目录")
	}
	i := initPlan{project: p}
	src := filepath.Join(p.Root, "src")
	if attr(src) == nil {
		if info, err := os.Stat(src); err == nil && info.IsDir() {
			i.scope = "src/"
		}
	}
	return i, nil
}
func (i *initPlan) setScope(raw string, node bool) error {
	if i.existing {
		return denied
	}
	paths := strings.Split(strings.ReplaceAll(raw, "，", ","), ",")
	if len(raw) > 1024 || len(paths) > 32 {
		return errors.New("请缩小授权范围，最多 32 项")
	}
	for n, path := range paths {
		v := strings.TrimSpace(path)
		if v == "./" && len(paths) == 1 {
			paths[n] = v
			continue
		}
		name := strings.TrimSuffix(v, "/")
		if !valid(name) || allowed(v, i.project.Deny) || allowed(name+"/", i.project.Deny) {
			return errors.New("请明确填写相对路径，例如 src/, tests/ 或 main.go。请勿选择敏感文件。")
		}
		paths[n] = v
	}
	i.project.Read, i.project.Write = paths, paths
	i.project.Tests = nil
	if node {
		if !allowed("test.cjs", paths) {
			return errors.New("Node 预设需要项目根目录的 test.cjs。请将它加入范围或取消测试选项。")
		}
		i.project.Tests = []string{"node-test"}
	}
	return nil
}

// Install only in a newly created directory. Never merge over a user's Skill.
func installSkill(p Project) (string, error) {
	if !currentRoot(p) {
		return "", denied
	}
	r, err := os.OpenRoot(p.Root)
	if err != nil {
		return "", denied
	}
	defer r.Close()
	const dir = ".agents/skills/modelbridge"
	for _, path := range []string{".agents", ".agents/skills", dir, dir + "/agents"} {
		if e := r.Mkdir(path, 0700); e != nil {
			if !os.IsExist(e) || attr(filepath.Join(p.Root, path)) != nil {
				return "", denied
			}
			st, e := r.Lstat(path)
			if e != nil || !st.IsDir() {
				return "", denied
			}
			if path == dir {
				return "已有同名 Skill，保留原文件，请核对版本", nil
			}
			if path == dir+"/agents" {
				return "", denied
			}
		}
	}
	for _, file := range []string{"agents/openai.yaml", "SKILL.md"} {
		data, e := skillFiles.ReadFile("skills/modelbridge/" + file)
		if e != nil {
			return "", e
		}
		f, e := r.OpenFile(dir+"/"+file, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if e != nil {
			return "", denied
		}
		_, e = f.Write(data)
		if f.Close() != nil || e != nil {
			return "", denied
		}
	}
	return "已安装项目 Skill", nil
}
func (i *initPlan) commitProject(c Config) error {
	if !currentRoot(i.project) {
		return denied
	}
	fresh, e := readConfig()
	if e != nil || !reflect.DeepEqual(c, fresh) {
		return errors.New("配置已变化，请重新运行 init")
	}
	if i.existing {
		return nil
	}
	if len(i.project.Read) == 0 || len(i.project.Write) == 0 {
		return denied
	}
	if isMissing(configPath()) {
		c.Lean = true
	}
	c.Projects = append(c.Projects, i.project)
	return persist(c)
}
func offlineCheck(c Config) error {
	exe, _ := os.Executable()
	state := registrationState(codexPath(), exe)
	ok := probe(exe)
	git := program("git") != ""
	printJSON(M{"version": version, "registration": state, "local_stdio": ok, "git": git, "lean": c.Lean, "credential": "not_checked", "online": "not_checked"})
	if state != "registered" || !ok || !git {
		return errors.New("incomplete_setup")
	}
	return nil
}
func initialize(c Config, args []string) error {
	if len(args) > 1 {
		return errors.New("usage: modelbridge init [project-folder]")
	}
	exe, _ := os.Executable()
	path := "."
	if len(args) > 0 {
		path = args[0]
	}
	path, e := filepath.Abs(path)
	if e != nil {
		return denied
	}
	if len(args) == 0 && strings.EqualFold(filepath.Dir(exe), path) {
		return errors.New("请将 ModelBridge 放在项目之外，再选择目标项目。")
	}
	i, e := planInit(c, path)
	if e != nil {
		return e
	}
	if program("git") == "" {
		return errors.New("未找到 Git，请先安装 Git 并重新打开终端")
	}
	cred, e := wincred.GetGenericCredential(target)
	if e == nil {
		i.hasKey = validateKey(cred.CredentialBlob) == nil
		clear(cred.CredentialBlob)
	} else if !errors.Is(e, wincred.ErrElementNotFound) {
		return errors.New("无法访问 Windows 凭据管理器")
	}
	if e = wizard(&i); e != nil {
		return e
	}
	defer clear(i.key)
	var log bytes.Buffer
	fail := func(msg string) error {
		return errors.New(log.String() + msg + "\n已完成的步骤保留。修复后可重新运行 init。")
	}
	if !i.existing && !confirm("请确认本次授权的读写范围\n"+path+"\n"+strings.Join(i.project.Read, "\n")+"\n\n可信客户端可请求外发选定内容，按 API 用量付费。写回与执行测试仍须单独批准。确认授权？") {
		return errors.New("已取消")
	}
	if i.install {
		e = registerCodex(true, func(_, exe, file string) bool {
			return confirm("注册本地 MCP 服务\n" + exe + " serve\n\n将修改以下 Codex 配置，如已存在则先备份。\n" + file + "\n确认注册？")
		})
		if e != nil {
			return fail("Codex 注册未完成，请检查 CLI 或已有注册路径。\n" + e.Error())
		}
		log.WriteString("✓ Codex 注册已核对\n")
	} else {
		log.WriteString("• 已跳过 Codex 注册\n")
	}
	if !probe(exe) {
		return fail("MCP 本地握手失败")
	}
	if !i.hasKey {
		if saveKey(i.key) != nil {
			return fail("无法保存密钥")
		}
		clear(i.key)
	}
	log.WriteString("✓ Windows 凭据已就绪，未在线验证\n")
	if e = i.commitProject(c); e != nil {
		return fail("未更新项目授权，请检查项目和配置是否变化")
	}
	log.WriteString("✓ 已核对项目授权    " + i.project.Name + "\n")
	if i.skill {
		status, e := installSkill(i.project)
		if e != nil {
			return fail("Skill 安装失败，请检查 .agents/skills/modelbridge 的权限与内容")
		}
		log.WriteString("• " + status + "\n")
	}
	if !probe(exe) {
		return fail("保存后 MCP 检查失败，请运行 doctor --offline")
	}
	log.WriteString("✓ 本地 MCP 已就绪，本次未调用 DeepSeek。\n")
	if i.install {
		log.WriteString("\n在 Codex 中重新打开项目，新建会话。\n可以先说「用 ModelBridge 查询 " + i.project.Name + " 的任务状态，不调用付费接口」。\n日常开发时直接说需求，并说明哪些文件可交给 DeepSeek。")
	} else {
		log.WriteString("未检查 Codex 连接。尚未注册时请重新运行向导并选中注册。")
	}
	fmt.Println(log.String())
	notice(log.String(), false)
	return nil
}
