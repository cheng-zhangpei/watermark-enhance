package platform

import (
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"unsafe"
)

func Detach(cmd *exec.Cmd) {
	const detachedProcess = 0x00000008
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedProcess | syscall.CREATE_NEW_PROCESS_GROUP}
}

var lockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

// Lock holds an exclusive byte-range lock until the file is closed.
func Lock(file *os.File) error {
	const exclusive = 2
	const failImmediately = 1
	var offset syscall.Overlapped
	ok, _, err := lockFileEx.Call(file.Fd(), exclusive|failImmediately, 0, 1, 0, uintptr(unsafe.Pointer(&offset)))
	runtime.KeepAlive(file)
	if ok == 0 {
		return err
	}
	return nil
}
