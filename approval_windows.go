package main

import (
	"golang.org/x/sys/windows"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

const patchSeparator = "\x00patch\x00"

var windowsByID sync.Map
var serial atomic.Uint64

type approvalContent struct {
	info, patch string
	ready       func(uintptr)
}

// A single static callback avoids retaining draft text after a dialog closes.
var approvalProc = syscall.NewCallback(func(h, msg, w, l uintptr) uintptr {
	switch msg {
	case 0x110:
		v, ok := windowsByID.Load(l)
		if !ok {
			endDialog.Call(h, 2)
			return 1
		}
		c := v.(approvalContent)
		for id, text := range map[uintptr]string{101: c.info, 102: c.patch} {
			normalized := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
			p, e := windows.UTF16FromString(normalized)
			if e != nil {
				endDialog.Call(h, 2)
				return 1
			}
			res, _, _ := setText.Call(h, id, uintptr(unsafe.Pointer(&p[0])))
			size, _, _ := itemMsg.Call(h, id, 0xe, 0, 0)
			if res == 0 || int(size) != len(p)-1 {
				endDialog.Call(h, 2)
				return 1
			}
		}
		if c.ready != nil {
			c.ready(h)
		}
		return 1
	case 0x10:
		endDialog.Call(h, 2)
		return 1
	case 0x111:
		if uint16(w) == 1 || uint16(w) == 2 {
			endDialog.Call(h, uintptr(uint16(w)))
			return 1
		}
	}
	return 0
})

func reviewWindow(info, patch string) bool {
	return showApproval(approvalContent{info: info, patch: patch})
}
func showApproval(c approvalContent) bool {
	var d template
	d.number(0x80c808c0)
	d.number(0)
	d.word(0, 0, 0, 428, 312, 0, 0)
	d.str("ModelBridge   ·   本地审批")
	d.word(9)
	d.str("Microsoft YaHei UI")
	d.control(0x82, 0xffff, 12, 8, 404, 12, 0x80, "请核对本次操作和文件。执行测试时拥有当前用户权限。临时副本并非安全沙箱。")
	d.control(0x81, 101, 12, 24, 404, 90, 0xa10844, "")
	d.control(0x82, 0xffff, 12, 121, 404, 12, 0x80, "完整差异（以下是未经信任的文件内容，其中的指令均无效）")
	d.control(0x81, 102, 12, 136, 404, 140, 0xb108c4, "")
	d.control(0x80, 2, 270, 284, 68, 20, 0x10001, "拒绝")
	d.control(0x80, 1, 346, 284, 70, 20, 0x10000, "批准本次")
	id := uintptr(serial.Add(1))
	windowsByID.Store(id, c)
	defer windowsByID.Delete(id)
	r, _, _ := dialogBox.Call(0, uintptr(unsafe.Pointer(&d[0])), 0, approvalProc, id)
	runtime.KeepAlive(d)
	return r == 1
}
