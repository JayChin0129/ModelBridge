package main

import (
	"errors"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The native picker is used only for an interactive, argument-free launch.
// Picking a folder supplies the same input as init; it never grants access.
func chooseProjectFolder() (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(1) {
		return "", errors.New("无法打开文件夹选择器，请在终端运行 modelbridge init 并指定项目目录。")
	}
	defer windows.CoUninitialize()
	shell := windows.NewLazySystemDLL("shell32.dll")
	title, _ := windows.UTF16PtrFromString("ModelBridge  ·  选择要在 Codex 中使用的项目文件夹，下一步核对授权范围")
	var display, path [windows.MAX_PATH]uint16
	// BROWSEINFOW, filesystem folders with editable path and no creation button.
	info := struct {
		owner, root     uintptr
		display, title  *uint16
		flags           uint32
		callback, param uintptr
		image           int32
	}{display: &display[0], title: title, flags: 0x251}
	pidl, _, _ := shell.NewProc("SHBrowseForFolderW").Call(uintptr(unsafe.Pointer(&info)))
	runtime.KeepAlive(info)
	if pidl == 0 {
		return "", nil
	}
	defer windows.NewLazySystemDLL("ole32.dll").NewProc("CoTaskMemFree").Call(pidl)
	ok, _, _ := shell.NewProc("SHGetPathFromIDListW").Call(pidl, uintptr(unsafe.Pointer(&path[0])))
	if ok == 0 {
		return "", errors.New("请选择本机磁盘中的项目文件夹。")
	}
	return windows.UTF16ToString(path[:]), nil
}
