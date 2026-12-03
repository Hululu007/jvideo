//go:build windows

package app

import "golang.org/x/sys/windows"

var (
	modKernel32               = windows.NewLazySystemDLL("kernel32.dll")
	procSetProcessWorkingSet  = modKernel32.NewProc("SetProcessWorkingSetSize")
)

// trimProcessMemory asks Windows to trim unused pages from the process working
// set when hibernated in the system tray, lowering Task Manager memory footprint.
func trimProcessMemory() {
	if procSetProcessWorkingSet.Find() != nil {
		return
	}
	h := windows.CurrentProcess()
	all := ^uintptr(0)
	_, _, _ = procSetProcessWorkingSet.Call(uintptr(h), all, all)
}
