package main

import (
	"encoding/binary"
	"errors"
	"golang.org/x/sys/windows"
	"runtime"
	"syscall"
	"unsafe"
)

// Standard Win32 DLGTEMPLATE, in dialog units. No browser, shell or child
// process handles the key. Keep the callback on the dialog's owning thread.
var user32 = windows.NewLazySystemDLL("user32.dll")
var (
	dialogBox = user32.NewProc("DialogBoxIndirectParamW")
	setText   = user32.NewProc("SetDlgItemTextW")
	getText   = user32.NewProc("GetDlgItemTextW")
	itemMsg   = user32.NewProc("SendDlgItemMessageW")
	endDialog = user32.NewProc("EndDialog")
)

const (
	idKey = 101 + iota
	idShow
	idScope
	idAllow
	idSkill
	idGit
	idNode
	idRoot
)

type template []byte

func (d *template) word(xs ...uint16) {
	for _, x := range xs {
		*d = binary.LittleEndian.AppendUint16(*d, x)
	}
}
func (d *template) number(x uint32) { *d = binary.LittleEndian.AppendUint32(*d, x) }
func (d *template) str(s string)    { v, _ := windows.UTF16FromString(s); d.word(v...) }
func (d *template) control(class, id, x, y, w, h uint16, style uint32, s string) {
	for len(*d)%4 != 0 {
		*d = append(*d, 0)
	}
	d.number(0x50000000 | style)
	d.number(0)
	d.word(x, y, w, h, id, 0xffff, class)
	d.str(s)
	d.word(0)
	binary.LittleEndian.PutUint16((*d)[8:], binary.LittleEndian.Uint16((*d)[8:])+1)
}
func wizardTemplate(existing, hasKey bool) template {
	var d template
	d.number(0x80c808c0) // popup, caption, system menu, center, modal frame, font
	d.number(0)
	d.word(0, 0, 0, 348, 284, 0, 0)
	d.str("ModelBridge   ·   Codex × DeepSeek")
	d.word(10)
	d.str("Microsoft YaHei UI")
	label := func(y uint16, s string) { d.control(0x82, 0xffff, 14, y, 320, 13, 0x80, s) }
	box := func(id, y uint16, s string) { d.control(0x80, id, 14, y, 320, 13, 0x10003, s) }
	label(12, "01    项目目录   ·   仅授权你信任的项目")
	d.control(0x81, idRoot, 14, 27, 320, 16, 0x10880, "")
	if hasKey {
		label(53, "02    已有 DeepSeek 密钥，将复用 Windows 凭据管理器中的记录。")
		label(73, "本次不读取到输入框，不发送在线请求。")
	} else {
		label(53, "02    DeepSeek API Key   ·   只保存到 Windows 凭据管理器")
		d.control(0x81, idKey, 14, 69, 262, 17, 0x8100a0, "")
		d.control(0x80, idShow, 282, 70, 52, 14, 0x10003, "显示")
	}
	if existing {
		label(98, "03    已授权项目   ·   保留原读写、禁区与测试设置")
		d.control(0x81, idScope, 14, 114, 320, 17, 0x810880, "")
	} else {
		label(98, "03    可读写范围   ·   目录以 / 结尾，逗号分隔，./ 表示整个项目")
		d.control(0x81, idScope, 14, 114, 320, 17, 0x810080, "")
		box(idAllow, 138, "允许向 DeepSeek 发送范围内选定的内容并产生 API 费用")
		box(idNode, 155, "允许申请 Node 测试（执行前仍须单独批准）")
	}
	box(idGit, 174, "注册到 Codex（修改配置前备份并再次确认）")
	box(idSkill, 192, "安装项目协作规则（保留已有 Skill，不改 AGENTS.md）")
	label(216, "写回须本机批准。配置时不上传代码，也不验证密钥是否在线有效。")
	label(231, "请勿授权密钥或私人资料。仅在可信 Codex 客户端使用。")
	d.control(0x80, 2, 178, 253, 65, 20, 0x10000, "取消")
	d.control(0x80, 1, 249, 253, 85, 20, 0x10001, "检查并配置")
	return d
}
func notice(s string, bad bool) {
	title, _ := windows.UTF16PtrFromString("ModelBridge")
	msg, _ := windows.UTF16PtrFromString(s)
	flags := uint32(0x40)
	if bad {
		flags = 0x30
	}
	windows.MessageBox(0, msg, title, flags)
}
func putText(h, id uintptr, s string) {
	p, _ := windows.UTF16PtrFromString(s)
	setText.Call(h, id, uintptr(unsafe.Pointer(p)))
}
func readField(h, id uintptr) []uint16 {
	var buf [2049]uint16
	n, _, _ := getText.Call(h, id, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return buf[:n]
}
func wizard(i *initPlan) error { return openWizard(i, nil) }
func openWizard(i *initPlan, onReady func(uintptr)) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	d := wizardTemplate(i.existing, i.hasKey)
	// A single invocation is made per CLI process.
	cb := syscall.NewCallback(func(h, m, w, l uintptr) uintptr {
		checked := func(id uintptr) bool { v, _, _ := itemMsg.Call(h, id, 0xf0, 0, 0); return v == 1 }
		switch m {
		case 0x110: // WM_INITDIALOG
			putText(h, idRoot, i.project.Root)
			putText(h, idScope, i.scope)
			itemMsg.Call(h, idScope, 0xc5, 2047, 0)
			itemMsg.Call(h, idKey, 0xc5, 1024, 0)
			for _, id := range []uintptr{idSkill, idGit} {
				itemMsg.Call(h, id, 0xf1, 1, 0)
			}
			if onReady != nil {
				onReady(h)
			}
			return 1
		case 0x10: // WM_CLOSE
			w = 2
		case 0x111: // WM_COMMAND
		default:
			return 0
		}
		switch uint16(w) {
		case idShow:
			ch := uintptr(0x25cf)
			if checked(idShow) {
				ch = 0
			}
			itemMsg.Call(h, idKey, 0xcc, ch, 0)
			key, _, _ := user32.NewProc("GetDlgItem").Call(h, idKey)
			user32.NewProc("InvalidateRect").Call(key, 0, 1)
			return 1
		case 1:
			i.install, i.skill = checked(idGit), checked(idSkill)
			if !i.existing {
				if !checked(idAllow) {
					notice("尚未授权项目外发。若不希望发送内容，请选择取消。", true)
					return 1
				}
				if e := i.setScope(windows.UTF16ToString(readField(h, idScope)), checked(idNode)); e != nil {
					notice(e.Error(), true)
					return 1
				}
			}
			if !i.hasKey {
				raw := readField(h, idKey)
				defer clear(raw)
				k := make([]byte, len(raw))
				for n, c := range raw {
					if c < 128 {
						k[n] = byte(c)
					}
				}
				if validateKey(k) != nil {
					clear(k)
					notice("密钥格式有误。请粘贴一次完整的 API Key，不要包含空格。", true)
					return 1
				}
				i.key = k
			}
		case 2:
		default:
			return 0
		}
		putText(h, idKey, "")
		endDialog.Call(h, uintptr(uint16(w)))
		return 1
	})
	res, _, _ := dialogBox.Call(0, uintptr(unsafe.Pointer(&d[0])), 0, cb, 0)
	runtime.KeepAlive(d)
	if res == 2 {
		return errors.New("已取消，未保存更改")
	}
	if res != 1 {
		return errors.New("无法打开 Windows 配置窗口")
	}
	return nil
}
