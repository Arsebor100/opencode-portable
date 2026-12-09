package main

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func portableEnv(root string) []string {
	set := map[string]string{
		"XDG_DATA_HOME":   filepath.Join(root, "data"),
		"XDG_CONFIG_HOME": filepath.Join(root, "config"),
		"XDG_CACHE_HOME":  filepath.Join(root, "cache"),
		"XDG_STATE_HOME":  filepath.Join(root, "state"),
		"TMP":             filepath.Join(root, "tmp"),
		"TEMP":            filepath.Join(root, "tmp"),
		"TMPDIR":          filepath.Join(root, "tmp"),
	}
	env := os.Environ()
	out := make([]string, 0, len(env)+len(set))
	for _, kv := range env {
		key := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			key = kv[:i]
		}
		if _, ok := set[strings.ToUpper(key)]; ok {
			continue
		}
		out = append(out, kv)
	}
	for k, v := range set {
		out = append(out, k+"="+v)
	}
	return out
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func configureService(oc string, env []string, workdir string) (int, error) {
	// A previous portable run on this drive may have left the managed service
	// up with an old port. Stop it so the port can be changed.
	_, _, _ = runCmd(oc, env, workdir, "service", "stop")
	port, err := freePort()
	if err != nil {
		return 0, err
	}
	out, e, err := runCmd(oc, env, workdir, "service", "set", "port", strconv.Itoa(port))
	if err != nil {
		return 0, fmt.Errorf("service set port: %v %s", err, strings.TrimSpace(out+e))
	}
	return port, nil
}

func serviceIsUp(oc string, env []string, workdir string) bool {
	out, e, err := runCmd(oc, env, workdir, "service", "status")
	if err != nil {
		return false
	}
	return strings.Contains(out+e, "http")
}

func startService(oc string, env []string, workdir string) error {
	out, e, err := runCmd(oc, env, workdir, "service", "start")
	if err != nil {
		return fmt.Errorf("service start: %v %s", err, strings.TrimSpace(out+e))
	}
	for i := 0; i < 120; i++ {
		if serviceIsUp(oc, env, workdir) {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("сервер OpenCode не запустился за 30 секунд")
}

func stopService(oc string, env []string, workdir string) {
	_, _, _ = runCmd(oc, env, workdir, "service", "stop")
	for i := 0; i < 20; i++ {
		if !serviceIsUp(oc, env, workdir) {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func runTUI(oc string, env []string, workdir string) error {
	cmd := exec.Command(oc)
	cmd.Env = env
	cmd.Dir = workdir
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err := cmd.Run()
	if err != nil {
		if _, ok := err.(*exec.ExitError); ok {
			return nil
		}
	}
	return err
}

var (
	ansiRe       = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	connectURLRe = regexp.MustCompile(`https?://[^\s]+/auth/connect/[^\s]+`)
)

func stripANSI(s string) string {
	return ansiRe.ReplaceAllString(s, "")
}

func findConnectURL(s string) string {
	s = stripANSI(s)
	m := connectURLRe.FindString(s)
	m = strings.TrimSpace(m)
	return strings.TrimRight(m, `.,;)'"`)
}

func openBrowser(url string) error {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

// runGUI starts the portable server, pairs a browser and waits until the user
// presses Enter. The caller must stop the service after exporting chats.
func runGUI(oc string, env []string, workdir string, noBrowser bool) error {
	if err := startService(oc, env, workdir); err != nil {
		return err
	}
	status, _, _ := runCmd(oc, env, workdir, "service", "status")
	port := ""
	if m := regexp.MustCompile(`127\.0\.0\.1:(\d+)`).FindStringSubmatch(status); len(m) == 2 {
		port = m[1]
	}
	url := ""
	if port != "" {
		url = "http://127.0.0.1:" + port
	}
	pairArgs := []string{"pair"}
	if url != "" {
		pairArgs = append(pairArgs, "--url", url)
	}
	out, e, err := runCmd(oc, env, workdir, pairArgs...)
	if err != nil && strings.TrimSpace(out) == "" {
		return fmt.Errorf("pair: %v %s", err, strings.TrimSpace(e))
	}
	link := findConnectURL(out + "\n" + e)
	if link == "" {
		return fmt.Errorf("не нашёл ссылку подключения.\n%s", strings.TrimSpace(out+e))
	}
	fmt.Println()
	fmt.Println("GUI (веб-интерфейс) готов.")
	fmt.Println("Ссылка для входа (одноразовая):")
	fmt.Println("  " + link)
	if noBrowser {
		fmt.Println("Браузер не открываю (--no-browser). Откройте ссылку вручную.")
	} else if err := openBrowser(link); err != nil {
		fmt.Println("Не удалось открыть браузер автоматически:", err)
		fmt.Println("Откройте ссылку выше вручную.")
	} else {
		fmt.Println("Браузер открыт.")
	}
	fmt.Println()
	fmt.Println("Работайте в браузере. Когда закончите — вернитесь в это окно")
	fmt.Println("и нажмите Enter. Сервер будет остановлен, чаты предложат сохранить.")
	fmt.Print("> ")
	_, _ = readLine()
	return nil
}

func resolveOpenCode(exeDir, root string) (string, error) {
	exe, _ := os.Executable()
	candidates := []string{
		filepath.Join(exeDir, "opencode.exe"),
		filepath.Join(exeDir, "bin", "opencode.exe"),
		filepath.Join(root, "bin", "opencode.exe"),
	}
	for _, c := range candidates {
		st, err := os.Stat(c)
		if err == nil && !st.IsDir() && st.Size() > 1024*1024 {
			if samePath(c, exe) {
				continue
			}
			return c, nil
		}
	}
	if len(embeddedOpenCode) < 1024*1024 {
		return "", fmt.Errorf("не найден opencode.exe рядом с лаунчером, а встроенная копия отсутствует")
	}
	dst := filepath.Join(root, "bin", "opencode.exe")
	if err := ensureDir(filepath.Dir(dst)); err != nil {
		return "", err
	}
	// Reuse an already extracted binary when it matches the embedded payload
	// (portable mode runs often; avoids rewriting 275 MB every launch).
	if st, err := os.Stat(dst); err == nil && st.Size() == int64(len(embeddedOpenCode)) {
		return dst, nil
	}
	fmt.Printf("Распаковка OpenCode (%s)…\n", humanBytes(int64(len(embeddedOpenCode))))
	if err := writeFileAtomic(dst, embeddedOpenCode, 0o755); err != nil {
		return "", err
	}
	return dst, nil
}

func samePath(a, b string) bool {
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return strings.EqualFold(a, b)
	}
	return strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
}
