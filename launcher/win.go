//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")

	procGetDriveTypeW        = kernel32.NewProc("GetDriveTypeW")
	procGetConsoleMode       = kernel32.NewProc("GetConsoleMode")
	procSetConsoleMode       = kernel32.NewProc("SetConsoleMode")
	procGetConsoleCP         = kernel32.NewProc("GetConsoleCP")
	procSetConsoleCP         = kernel32.NewProc("SetConsoleCP")
	procGetConsoleOutputCP   = kernel32.NewProc("GetConsoleOutputCP")
	procSetConsoleOutputCP   = kernel32.NewProc("SetConsoleOutputCP")
	procSHGetKnownFolderPath   = shell32.NewProc("SHGetKnownFolderPath")
	procCoTaskMemFree          = ole32.NewProc("CoTaskMemFree")
	procGetConsoleProcessList  = kernel32.NewProc("GetConsoleProcessList")
)

// ownsConsole reports whether this process created its console window (for
// example the user double-clicked the exe) instead of inheriting one from a
// terminal. Only then is it useful to pause before closing.
func ownsConsole() bool {
	var pids [16]uint32
	n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	return n <= 1
}

// drive types returned by GetDriveTypeW
const (
	driveUnknown   = 0
	driveNoRootDir = 1
	driveRemovable = 2
	driveFixed     = 3
	driveRemote    = 4
	driveCDROM     = 5
	driveRAMDisk   = 6
)

// enableUTF8Console switches the attached console to UTF-8 and returns a
// function that restores the previous code pages. Without this Russian
// paths and menu text can turn into mojibake on older Windows consoles.
func enableUTF8Console() func() {
	var mode uint32
	h := syscall.Handle(os.Stdout.Fd())
	ok, _, _ := procGetConsoleMode.Call(uintptr(h), uintptr(unsafe.Pointer(&mode)))
	if ok == 0 {
		return func() {}
	}
	outCP, _, _ := procGetConsoleOutputCP.Call()
	inCP, _, _ := procGetConsoleCP.Call()
	procSetConsoleOutputCP.Call(65001)
	procSetConsoleCP.Call(65001)
	return func() {
		if outCP != 0 {
			procSetConsoleOutputCP.Call(outCP)
		}
		if inCP != 0 {
			procSetConsoleCP.Call(inCP)
		}
	}
}

// readPassword reads a line with terminal echo disabled when possible.
func readPassword(prompt string) (string, error) {
	fmt.Print(prompt)
	h := syscall.Handle(os.Stdin.Fd())
	var mode uint32
	ok, _, _ := procGetConsoleMode.Call(uintptr(h), uintptr(unsafe.Pointer(&mode)))
	if ok == 0 {
		s, err := readLine()
		return s, err
	}
	const enableEchoInput = 0x0004
	procSetConsoleMode.Call(uintptr(h), uintptr(mode&^enableEchoInput))
	defer procSetConsoleMode.Call(uintptr(h), uintptr(mode))
	s, err := readLine()
	fmt.Println()
	return s, err
}

func getDriveType(path string) uint32 {
	vol := filepath.VolumeName(path)
	if vol == "" {
		return driveUnknown
	}
	root := vol + `\`
	p, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return driveUnknown
	}
	r, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(p)))
	return uint32(r)
}

var folderIDDesktop = syscall.GUID{
	Data1: 0xB4BFCC3A,
	Data2: 0xDB2C,
	Data3: 0x424C,
	Data4: [8]byte{0xB0, 0x29, 0x7F, 0xE9, 0x9A, 0x87, 0xC6, 0x41},
}

// desktopDir resolves the real Desktop folder even when OneDrive redirected
// it or Windows is localized.
func desktopDir() string {
	var p *uint16
	hr, _, _ := procSHGetKnownFolderPath.Call(
		uintptr(unsafe.Pointer(&folderIDDesktop)),
		0, 0,
		uintptr(unsafe.Pointer(&p)),
	)
	if hr == 0 && p != nil {
		defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
		return utf16PtrToString(p)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	candidates := []string{
		filepath.Join(home, "Desktop"),
		filepath.Join(home, "OneDrive", "Desktop"),
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c
		}
	}
	return home
}

func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	var s []uint16
	for i := 0; i < 32768; i++ {
		v := *(*uint16)(unsafe.Pointer(uintptr(unsafe.Pointer(p)) + uintptr(i)*2))
		if v == 0 {
			break
		}
		s = append(s, v)
	}
	return string(utf16.Decode(s))
}
