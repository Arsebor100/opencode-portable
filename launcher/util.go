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

func askDefault(prompt, def string) string {
	if def == "" {
		return ask(prompt)
	}
	s := ask(fmt.Sprintf("%s [%s]: ", prompt, def))
	if s == "" {
		return def
	}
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
// moment. Falls back to rmdir /s /q.
func removeAllRetry(path string) {
	for i := 0; i < 8; i++ {
		_ = os.RemoveAll(path)
		if !exists(path) {
			return
		}
		time.Sleep(time.Duration(150*(i+1)) * time.Millisecond)
	}
	_ = exec.Command("cmd", "/c", "rmdir", "/s", "/q", path).Run()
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

func copyDirContents(src, dst string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		s := filepath.Join(src, e.Name())
		d := filepath.Join(dst, e.Name())
		if e.IsDir() {
			if err := copyDirContents(s, d); err != nil {
				return err
			}
		} else if err := copyFile(s, d); err != nil {
			return err
		}
	}
	return nil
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
	return strings.Trim(string(r), " ._")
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
	return fmt.Sprintf("%.1f %cБ", float64(n)/float64(div), "КМГТ"[exp])
}

// stripJSONC removes // and /* */ comments plus trailing commas so encoding/json
// can parse configs that were written as JSONC.
func stripJSONC(b []byte) []byte {
	out := make([]byte, 0, len(b))
	inStr := false
	esc := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if inStr {
			out = append(out, c)
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			out = append(out, c)
			continue
		}
		if c == '/' && i+1 < len(b) {
			if b[i+1] == '/' {
				for i < len(b) && b[i] != '\n' {
					i++
				}
				if i < len(b) {
					out = append(out, '\n')
				}
				continue
			}
			if b[i+1] == '*' {
				i += 2
				for i+1 < len(b) && !(b[i] == '*' && b[i+1] == '/') {
					i++
				}
				i++
				continue
			}
		}
		out = append(out, c)
	}
	return removeTrailingCommas(out)
}

func removeTrailingCommas(b []byte) []byte {
	out := make([]byte, 0, len(b))
	inStr := false
	esc := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if inStr {
			out = append(out, c)
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			out = append(out, c)
			continue
		}
		if c == ',' {
			j := i + 1
			for j < len(b) && (b[j] == ' ' || b[j] == '\t' || b[j] == '\r' || b[j] == '\n') {
				j++
			}
			if j < len(b) && (b[j] == '}' || b[j] == ']') {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

func commandExists(name string) bool {
	if name == "" {
		return false
	}
	if strings.ContainsAny(name, `/\`) || filepath.IsAbs(name) {
		return exists(name)
	}
	_, err := exec.LookPath(name)
	return err == nil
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
	return time.Now().Format("2006-01-02_15-04-05")
}

func formatMillis(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	return time.UnixMilli(ms).Format("2006-01-02 15:04:05")
}
