package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var stdinReader = bufio.NewReader(os.Stdin)

func readLine() (string, error) {
	s, err := stdinReader.ReadString('\n')
	s = strings.TrimRight(s, "\r\n")
	if err == io.EOF && s != "" {
		return s, nil
	}
	return s, err
}

func ask(prompt string) string {
	fmt.Print(prompt)
	s, _ := readLine()
	return strings.TrimSpace(s)
}

func askPath(prompt string) string {
	s := ask(prompt)
	s = strings.TrimSpace(s)
	s = strings.Trim(s, `"'`)
	return s
}

func confirm(question string, defaultYes bool) bool {
	suffix := " [Y/n]: "
	if !defaultYes {
		suffix = " [y/N]: "
	}
	fmt.Print(question + suffix)
	s, _ := readLine()
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return defaultYes
	}
	switch s {
	case "y", "yes", "д", "да", "1":
		return true
	}
	return false
}

func pause() {
	fmt.Print("Нажмите Enter, чтобы закрыть...")
	_, _ = readLine()
}

func fatal(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "\nОшибка: "+format+"\n", a...)
	pause()
	os.Exit(1)
}

func ensureDir(p string) error {
	return os.MkdirAll(p, 0o755)
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	_ = os.Remove(path)
	return os.Rename(tmp, path)
}

// removeAllRetry deletes a temp tree and retries briefly: on Windows a
// just-stopped service or antivirus scanner can still hold a handle for a
// moment. Pure Go on purpose: the old `cmd /c rmdir` fallback passed the
// path to a shell unquoted, where TEMP components with CMD-special
// characters could be misinterpreted (external audit). A tree that
// survives all retries is left for the next cleanupStaleTemp pass.
func removeAllRetry(path string) {
	for i := 0; i < 8; i++ {
		_ = os.RemoveAll(path)
		if !exists(path) {
			return
		}
		time.Sleep(time.Duration(150*(i+1)) * time.Millisecond)
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := ensureDir(filepath.Dir(dst)); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

var badFileChars = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)

func slugify(s string, max int) string {
	s = badFileChars.ReplaceAllString(s, "_")
	s = strings.Trim(s, " ._")
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		s = "chat"
	}
	r := []rune(s)
	if len(r) > max {
		r = r[:max]
	}
	out := strings.Trim(string(r), " ._")
	if out == "" {
		out = "chat"
	}
	// Windows reserved device names are invalid as filenames.
	upper := strings.ToUpper(out)
	base := upper
	if dot := strings.IndexByte(base, '.'); dot >= 0 {
		base = base[:dot]
	}
	switch base {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		out = "_" + out
	}
	return out
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d Б", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	units := []string{"К", "М", "Г", "Т"}
	u := "?"
	if exp >= 0 && exp < len(units) {
		u = units[exp]
	}
	return fmt.Sprintf("%.1f %sБ", float64(n)/float64(div), u)
}

func copyTree(src, dst string) error {
	st, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return copyFile(src, dst)
	}
	if err := ensureDir(dst); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := copyTree(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// movePath moves src onto dst (replacing dst). Rename is instant on the
// same volume; falls back to copy+delete across volumes.
func movePath(src, dst string) error {
	if exists(dst) {
		removeAllRetry(dst)
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := copyTree(src, dst); err != nil {
		return err
	}
	removeAllRetry(src)
	return nil
}

// movePathNoReplace moves src to dst but refuses to overwrite an existing dst.
// This prevents promote/merge operations from destroying an existing install.
func movePathNoReplace(src, dst string) error {
	if exists(dst) {
		return fmt.Errorf("destination already exists: %s", dst)
	}
	if err := ensureDir(filepath.Dir(dst)); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Cross-volume: copy first, only delete src after a verified copy.
	if err := copyTree(src, dst); err != nil {
		_ = removeAllRetryErr(dst) // clean partial copy
		return err
	}
	removeAllRetry(src)
	return nil
}

func removeAllRetryErr(path string) error {
	for i := 0; i < 8; i++ {
		_ = os.RemoveAll(path)
		if !exists(path) {
			return nil
		}
		time.Sleep(time.Duration(150*(i+1)) * time.Millisecond)
	}
	_ = exec.Command("cmd", "/c", "rmdir", "/s", "/q", path).Run()
	if exists(path) {
		return fmt.Errorf("could not remove %s", path)
	}
	return nil
}

func runCmd(path string, env []string, dir string, args ...string) (string, string, error) {
	cmd := exec.Command(path, args...)
	cmd.Env = env
	if dir != "" {
		cmd.Dir = dir
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

func timestamp() string {
	// Nanoseconds avoid collisions when two exports happen within the same second.
	return time.Now().Format("2006-01-02_15-04-05.000000000")
}

func formatMillis(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	return time.UnixMilli(ms).Format("2006-01-02 15:04:05")
}
