package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	buildVersion = "dev"
	buildCommit  = ""
)

var errUserExit = errors.New("user exit")

type options struct {
	cli           bool
	gui           bool
	continueChat  bool
	forcePortable bool
	forceTemp     bool
	work          string
	importChat    string
	prompt        string
	exportAll     bool
	noUpdate      bool
	noSave        bool
	keep          bool
	installHome   bool
	noBrowser     bool
	version       bool
	help          bool
}

type portableState struct {
	WorkDir  string `json:"workdir,omitempty"`
	LastMode string `json:"lastMode,omitempty"`
}

func parseArgs() options {
	var o options
	args := os.Args[1:]
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := func() string {
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch {
		case a == "-h" || a == "--help":
			o.help = true
		case a == "-v" || a == "--version":
			o.version = true
		case a == "--cli" || a == "--tui":
			o.cli = true
		case a == "--gui" || a == "--web":
			o.gui = true
		case a == "--continue" || a == "-c":
			o.continueChat = true
		case a == "--portable":
			o.forcePortable = true
		case a == "--temp":
			o.forceTemp = true
		case a == "--no-save":
			o.noSave = true
		case a == "--keep":
			o.keep = true
		case a == "--install-home":
			o.installHome = true
		case a == "--no-browser":
			o.noBrowser = true
		case a == "--work":
			o.work = next()
		case strings.HasPrefix(a, "--work="):
			o.work = strings.TrimPrefix(a, "--work=")
		case a == "--import-chat":
			o.importChat = next()
		case strings.HasPrefix(a, "--import-chat="):
			o.importChat = strings.TrimPrefix(a, "--import-chat=")
		case a == "--run":
			o.prompt = next()
		case strings.HasPrefix(a, "--run="):
			o.prompt = strings.TrimPrefix(a, "--run=")
		case a == "--export-all":
			o.exportAll = true
		case a == "--no-update":
			o.noUpdate = true
		case !strings.HasPrefix(a, "-") && o.work == "":
			o.work = a
		}
	}
	return o
}

func main() {
	restore := enableUTF8Console()
	defer restore()

	// A staged self-update ("<exe>.new" from a previous run or from
	// opencode-ars.cmd) is swapped in and re-executed before anything else.
	if applyPendingUpdate() {
		return
	}

	opts := parseArgs()
	if opts.version {
		fmt.Printf("OpenCode Portable %s\n", buildVersion)
		return
	}
	if opts.help {
		printHelp()
		return
	}

	if !opts.noUpdate {
		checkForUpdate()
	}

	err := run(opts)
	if errors.Is(err, errUserExit) {
		return
	}
	if err != nil {
		fmt.Println()
		fmt.Println("Ошибка:", err)
		fmt.Println()
		if ownsConsole() {
			pause()
		}
	} else if ownsConsole() {
		pause()
	}
}

func printHelp() {
	fmt.Print(`OpenCode Portable — один exe с OpenCode внутри.
Модель по умолчанию: Big Pickle, настройка не нужна.

Использование:
  OpenCodePortable.exe                  меню
  OpenCodePortable.exe --cli            новый чат в терминале
  OpenCodePortable.exe --continue       продолжить последний чат (терминал)
  OpenCodePortable.exe --gui            новый чат в браузере
  OpenCodePortable.exe --work D:\proj   рабочая папка (без этого — своя папка по умолчанию)
  OpenCodePortable.exe --portable       данные рядом с exe (флешка)
  OpenCodePortable.exe --temp           временный режим (данные лаунчера удаляются при выходе)
  OpenCodePortable.exe --import-chat session.json   импортировать чат (JSON)
  OpenCodePortable.exe --export-all     сохранить все чаты (JSON + Markdown)
  OpenCodePortable.exe --run "запрос"   один запрос без TUI (с авто-подтверждением разрешений --auto)
  --no-save      не предлагать сохранять чаты
  --no-browser   не открывать браузер в GUI
  --keep         оставить данные после выхода (не удалять временную папку)
  --install-home установить постоянный opencode-ars в C:\Arsebor100\opencode-ars
  --no-update    не проверять новые версии при запуске
  --version, --help

Режим данных определяется сам: съёмный диск — рядом с exe; C:\Arsebor100 —
папка C:\Arsebor100\opencode-ars (команда opencode-ars); иначе временная
папка, данные лаунчера удаляются при выходе.
`)
}

func run(opts options) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exeDir := filepath.Dir(exe)

	portable, home, reason := detectMode(exeDir, opts)
	root, actualPortable, err := prepareRoot(exeDir, portable, home, opts)
	if err != nil {
		return err
	}
	portable = actualPortable
	if !portable {
		home = false
	}
	env := portableEnv(root)
	ensureHomeCmd(exeDir)

	ocPath := ""
	var ocMu sync.Mutex
	stopActive := make(chan struct{})
	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			close(stopActive)
			// ocPath is written by the main goroutine and read here, possibly
			// from the signal goroutine - guard it (flagged in external audit).
			ocMu.Lock()
			oc := ocPath
			ocMu.Unlock()
			if oc != "" {
				stopService(oc, portableEnv(root), root)
			}
			if !portable && (opts.keep || opts.installHome) {
				if opts.installHome && !home {
					// Explicit request: install/update permanent opencode-ars home.
					promoteToHome(exe, root)
					return
				}
				// --keep (without --install-home): leave temp data in place.
				fmt.Println("Данные сохранены:", root)
				return
			}
			if !portable && !opts.keep && !opts.installHome {
				removeAllRetry(root)
			}
		})
	}
	// Ctrl+C / закрытие окна — тоже убираем временные данные.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		fmt.Println()
		cleanup()
		os.Exit(130)
	}()
	// We only clean up on a normal return from here.
	normalExit := false
	defer func() {
		if !normalExit {
			cleanup()
		}
	}()
	for _, d := range []string{
		filepath.Join(root, "data"),
		filepath.Join(root, "config"),
		filepath.Join(root, "cache"),
		filepath.Join(root, "state"),
		filepath.Join(root, "tmp"),
		filepath.Join(root, "bin"),
		filepath.Join(root, "Chats"),
	} {
		if err := ensureDir(d); err != nil {
			return fmt.Errorf("не могу создать %s: %w", d, err)
		}
	}
	configDir := filepath.Join(root, "config", "opencode")
	if err := ensureConfig(configDir); err != nil {
		return err
	}
	// Heartbeat lock: cleanupStaleTemp must never delete a root whose
	// instance is merely idle (>24h without writes). The lock file mtime
	// is refreshed every minute while this process lives; a crashed
	// process leaves it stale and the root becomes deletable again.
	activePath := filepath.Join(root, "launcher.active")
	_ = os.WriteFile(activePath, []byte(fmt.Sprintf("pid=%d\n", os.Getpid())), 0o644)
	go func() {
		t := time.NewTicker(60 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stopActive:
				return
			case <-t.C:
				_ = os.Chtimes(activePath, time.Now(), time.Now())
			}
		}
	}()

	oc, err := resolveOpenCode(exeDir, root)
	if err != nil {
		return err
	}
	ocMu.Lock()
	ocPath = oc
	ocMu.Unlock()

	cleanupStaleTemp(root)

	fmt.Println()
	fmt.Println("============================================================")
	typeLine(fmt.Sprintf("  🚀 OpenCode Portable %s", buildVersion))
	if home {
		fmt.Println("  Режим: ДОМАШНИЙ — всё хранится в C:\\Arsebor100\\opencode-ars")
	} else if portable {
		fmt.Println("  Режим: ФЛЕШКА / съёмный диск — данные рядом с exe")
	} else {
		fmt.Println("  Режим: ВРЕМЕННЫЙ — данные лаунчера удаляются при выходе")
	}
	if reason != "" {
		fmt.Println("  " + reason)
	}
	fmt.Printf("  Данные: %s\n", root)
	fmt.Println("============================================================")

	st := loadState(root)

	if opts.importChat != "" {
		if err := importChatFile(oc, env, root, opts.importChat); err != nil {
			return err
		}
		return nil
	}

	// No questions at all: Big Pickle works out of the box and the work
	// folder is picked automatically (see chooseWorkDir).
	workdir := chooseWorkDir(opts, st, portable, home, exeDir, root)
	st.WorkDir = workdir
	saveState(root, st)

	if opts.prompt != "" {
		return runPrompt(oc, env, workdir, root, portable, st, opts)
	}
	if opts.exportAll {
		return runExportAll(oc, env, workdir, root, portable)
	}
	if opts.continueChat && !opts.gui {
		opts.cli = true
	}
	if opts.cli {
		return runSession(oc, env, workdir, root, portable, st, "tui", opts)
	}
	if opts.gui {
		return runSession(oc, env, workdir, root, portable, st, "gui", opts)
	}

	for {
		printMenu(portable, home, root, workdir)
		switch strings.TrimSpace(ask("Выбор: ")) {
		case "1":
			if err := runSession(oc, env, workdir, root, portable, st, "tui", opts); err != nil {
				fmt.Println("Ошибка:", err)
			}
		case "2":
			if err := runSession(oc, env, workdir, root, portable, st, "gui", opts); err != nil {
				fmt.Println("Ошибка:", err)
			}
		case "3":
			if err := importChatPrompt(oc, env, root); err != nil {
				fmt.Println("Ошибка:", err)
			}
		case "4":
			if err := runExportAll(oc, env, workdir, root, portable); err != nil {
				fmt.Println("Ошибка:", err)
			}
		case "5":
			o2 := opts
			o2.continueChat = true
			if err := runSession(oc, env, workdir, root, portable, st, "tui", o2); err != nil {
				fmt.Println("Ошибка:", err)
			}
		case "0", "q", "exit", "выход":
			if !portable && !opts.keep {
				if opts.installHome {
					opts.keep = true
					fmt.Println("Оставляю всё и ставлю домашнюю версию opencode-ars...")
				} else if confirm("Удалить временные данные при выходе?", true) {
					// delete as usual
				} else {
					opts.keep = true
					fmt.Println("Данные останутся в этой временной папке. Чтобы установить opencode-ars позже — запустите с --install-home.")
				}
			}
			normalExit = true
			cleanup()
			return errUserExit
		default:
			fmt.Println("Не понял. Введите номер пункта.")
		}
	}
}

// homeBaseDir is the permanent home install location on the owner's own PC:
// everything (data, chats, the opencode-ars command) lives in this one
// folder, so it can also be removed by deleting the folder.
const homeBaseDir = `C:\Arsebor100\opencode-ars`

// The .cmd intentionally does NOT swap OpenCodePortable.exe.new itself:
// applyPendingUpdate in the exe verifies the .sha256 sidecar (fail-closed)
// and performs the swap. A blind batch move would bypass that check.
const arsCmdContent = "@echo off\r\n" +
	"\"%~dp0OpenCodePortable.exe\" %*\r\n"

// ensureHomeCmd self-heals opencode-ars.cmd in the permanent home install.
// Home installs created before the safe .cmd existed still ship the old
// blind-swap .cmd, which moves .exe.new into place BEFORE the exe starts —
// so the new fail-closed check in applyPendingUpdate never sees it, and a
// promote (which rewrites the .cmd) may never happen for a user who just
// runs opencode-ars daily. Narrow scope by design: only when this exe
// itself lives in the home folder do we bring its sibling .cmd up to date.
func ensureHomeCmd(exeDir string) {
	if !samePath(exeDir, homeBaseDir) {
		return
	}
	writeHomeCmdIfStale(homeBaseDir)
}

func writeHomeCmdIfStale(dir string) {
	p := filepath.Join(dir, "opencode-ars.cmd")
	if data, err := os.ReadFile(p); err == nil && string(data) == arsCmdContent {
		return
	}
	if err := os.WriteFile(p, []byte(arsCmdContent), 0o644); err != nil {
		fmt.Printf("Не удалось обновить opencode-ars.cmd: %v\n", err)
	}
}

// promoteToHome turns a kept temp run into the permanent home install:
// copies this launcher exe, moves the session data over, writes the
// opencode-ars command and registers the folder in the user PATH. On any
// failure the data simply stays in the current root (nothing is deleted).
func promoteToHome(exePath string, root string) bool {
	fmt.Println("Установка opencode-ars в " + homeBaseDir + " ...")
	if err := ensureDir(homeBaseDir); err != nil {
		fmt.Printf("Не могу создать %s (%v).\nОставляю данные здесь: %s\n", homeBaseDir, err, root)
		return false
	}
	homeExe := filepath.Join(homeBaseDir, "OpenCodePortable.exe")
	if !samePath(exePath, homeExe) {
		if err := copyFile(exePath, homeExe); err != nil {
			// Home exe is running right now: stage the update as .new (with
			// a .sha256 sidecar); the exe itself verifies and swaps it in
			// on the next launch (the .cmd no longer swaps blindly).
			if err2 := copyFile(exePath, homeExe+".new"); err2 != nil {
				fmt.Printf("Не могу скопировать exe (%v / %v).\nОставляю данные здесь: %s\n", err, err2, root)
				return false
			}
			// Sidecar for the fail-closed check in applyPendingUpdate.
			sum, serr := sha256Of(homeExe + ".new")
			if serr != nil || sum == "" {
				_ = os.Remove(homeExe + ".new")
				fmt.Printf("Не могу посчитать контрольную сумму exe (%v).\nОставляю данные здесь: %s\n", serr, root)
				return false
			}
			if werr := os.WriteFile(homeExe+".new.sha256", []byte(sum+"  OpenCodePortable.exe\n"), 0o644); werr != nil {
				_ = os.Remove(homeExe + ".new")
				fmt.Printf("Не могу записать контрольную сумму (%v).\nОставляю данные здесь: %s\n", werr, root)
				return false
			}
			fmt.Println("Домашний exe сейчас запущен — обновление применится при следующем запуске opencode-ars.")
		} else {
			_ = os.Remove(homeExe + ".new")
			_ = os.Remove(homeExe + ".new.sha256")
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		fmt.Printf("Не могу прочитать данные (%v).\nОставляю данные здесь: %s\n", err, root)
		return false
	}
	for _, e := range entries {
		src := filepath.Join(root, e.Name())
		dst := filepath.Join(homeBaseDir, e.Name())
		if samePath(src, dst) {
			continue
		}
		if exists(dst) {
			// Never wipe an existing home folder (it may contain chats/config).
			// Keep the home copy and leave the source in place for the user.
			fmt.Printf("  Пропускаю %s — в домашней папке уже есть.\n", e.Name())
			continue
		}
		if err := movePathNoReplace(src, dst); err != nil {
			fmt.Printf("Не могу перенести %s (%v).\nОставляю данные здесь: %s\n", e.Name(), err, root)
			return false
		}
	}
	// Only delete the temp root when it is empty (everything moved). If some
	// items were kept because home already had them, leave the root intact.
	if left, _ := os.ReadDir(root); len(left) == 0 {
		_ = os.Remove(root)
	} else {
		fmt.Println("Часть данных оставлена в временной папке, потому что в домашней уже были такие элементы:", root)
	}
	_ = os.WriteFile(filepath.Join(homeBaseDir, "opencode-ars.cmd"), []byte(arsCmdContent), 0o644)
	addToUserPath(homeBaseDir)
	fmt.Println()
	fmt.Println("🎉 Готово: opencode-ars установлен со всем своим в " + homeBaseDir)
	fmt.Println("В новой консоли просто впишите:  opencode-ars")
	fmt.Println("Удалить всё: закрыть OpenCode и удалить эту папку.")
	return true
}

// addToUserPath registers dir in the per-user PATH so the command works in
// any newly opened console. Best effort: failure only means the user adds
// the folder to PATH by hand.
func addToUserPath(dir string) {
	// Pass dir via the environment, never interpolate it into the script
	// text: a quote/special char in the path must not break out of the
	// PowerShell string literal (flagged in external audit).
	script := "$p=[Environment]::GetEnvironmentVariable('Path','User');" +
		"if(-not $p){$p=''};" +
		"$d=$env:OPENCODE_PORTABLE_HOME_DIR;" +
		"if(($p -split ';') -notcontains $d){" +
		"[Environment]::SetEnvironmentVariable('Path', ($p.TrimEnd(';')+';'+$d), 'User')}"
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "OPENCODE_PORTABLE_HOME_DIR="+dir)
	_ = cmd.Run()
}

// detectMode decides where data lives. Priority: explicit flags, removable
// media (USB stick), then the permanent home folder under C:\Arsebor100,
// otherwise a no-trace temp folder.
func detectMode(exeDir string, opts options) (persistent bool, home bool, reason string) {
	if opts.forceTemp {
		return false, false, "Принудительно включён временный режим."
	}
	if opts.forcePortable {
		return true, false, "Принудительно включён портативный режим."
	}
	if exists(filepath.Join(exeDir, ".portable")) || exists(filepath.Join(exeDir, "OpenCodePortableData")) {
		return true, false, "Найден маркер портативного режима."
	}
	switch getDriveType(exeDir) {
	case driveRemovable:
		return true, false, "Съёмный диск определён автоматически."
	case driveRemote:
		return true, false, "Сетевой диск определён автоматически."
	}
	if isDir(`C:\Arsebor100`) {
		return true, true, "Домашний режим — команда: opencode-ars"
	}
	return false, false, ""
}

func prepareRoot(exeDir string, persistent bool, home bool, opts options) (string, bool, error) {
	if home {
		root := homeBaseDir
		if err := ensureDirs(root); err != nil {
			fmt.Println("Не могу писать в C:\\Arsebor100\\opencode-ars, переключаюсь во временный режим:", err)
			r, e := os.MkdirTemp("", "opencode-portable-")
			return r, false, e
		}
		test := filepath.Join(root, ".write-test")
		if err := os.WriteFile(test, []byte("ok"), 0o644); err != nil {
			fmt.Println("C:\\Arsebor100 только для чтения, переключаюсь во временный режим.")
			r, e := os.MkdirTemp("", "opencode-portable-")
			return r, false, e
		}
		_ = os.Remove(test)
		return root, true, nil
	}
	if persistent {
		root := filepath.Join(exeDir, "OpenCodePortableData")
		if err := ensureDirs(root); err != nil {
			fmt.Println("Не удалось писать рядом с exe, переключаюсь во временный режим:", err)
			r, e := os.MkdirTemp("", "opencode-portable-")
			return r, false, e
		}
		test := filepath.Join(root, ".write-test")
		if err := os.WriteFile(test, []byte("ok"), 0o644); err != nil {
			fmt.Println("Флешка только для чтения, переключаюсь во временный режим.")
			r, e := os.MkdirTemp("", "opencode-portable-")
			return r, false, e
		}
		_ = os.Remove(test)
		return root, true, nil
	}
	// A clear, stable place for the temp root so run.ps1 can clean it too.
	if v := os.Getenv("OPENCODE_PORTABLE_ROOT"); v != "" {
		if err := ensureDirs(v); err != nil {
			return "", false, err
		}
		return v, false, nil
	}
	r, err := os.MkdirTemp("", "opencode-portable-")
	return r, false, err
}

func ensureDirs(root string) error {
	return ensureDir(root)
}

var errWalkStop = errors.New("stop walk")

// recentActivity reports whether anything inside path was modified after
// cutoff. Walking stops at the first recent entry.
func recentActivity(path string, cutoff time.Time) bool {
	recent := false
	_ = filepath.WalkDir(path, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil && info.ModTime().After(cutoff) {
			recent = true
			return errWalkStop
		}
		return nil
	})
	return recent
}

func cleanupStaleTemp(current string) {
	tmp := os.TempDir()
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-24 * time.Hour)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := strings.ToLower(e.Name())
		// Matches both launcher temp roots (opencode-portable-*) and run.ps1
		// download roots (OpenCodePortable-<guid>).
		if !strings.HasPrefix(name, "opencode-portable-") && !strings.HasPrefix(name, "opencodeportable-") {
			continue
		}
		if name == "opencode-portable-keep" || name == "opencodeportable-keep" {
			// Stable folders used by run.ps1 keep mode (data + exe): the
			// user was told these stay; never auto-delete.
			continue
		}
		p := filepath.Join(tmp, e.Name())
		if samePath(p, current) {
			continue
		}
		if exists(filepath.Join(p, "opencode-portable.keep")) {
			// run.ps1 keep mode: the user was told this exe folder is kept;
			// never auto-delete it (delete manually when done).
			continue
		}
		if lockPath := filepath.Join(p, "launcher.active"); exists(lockPath) {
			// Heartbeat of a running instance (even a long-idle session):
			// a fresh lock mtime means do not delete this root.
			if st, err := os.Stat(lockPath); err == nil && st.ModTime().After(cutoff) {
				continue
			}
		}
		// Age alone is not proof of abandonment: a session running >24h
		// keeps writing inside its root, so skip any tree with recent
		// activity (newest entry inside) even if the root dir itself is old.
		if st, err := os.Stat(p); err == nil && st.ModTime().Before(cutoff) && !recentActivity(p, cutoff) {
			removeAllRetry(p)
		}
	}
}

func statePath(root string) string {
	return filepath.Join(root, "config", "portable.json")
}

func loadState(root string) portableState {
	var st portableState
	data, err := os.ReadFile(statePath(root))
	if err == nil {
		_ = json.Unmarshal(data, &st)
	}
	return st
}

func saveState(root string, st portableState) {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	_ = writeFileAtomic(statePath(root), append(data, '\n'), 0o644)
}

func isSessionExport(data []byte) bool {
	var m map[string]any
	if json.Unmarshal(data, &m) != nil {
		return false
	}
	_, hasMessages := m["messages"].([]any)
	_, hasInfo := m["info"].(map[string]any)
	return hasMessages && hasInfo
}

// importChatPrompt asks for a chat JSON export file and imports it. JSON
// session exports are the only import format: configs are never imported.
func importChatPrompt(oc string, env []string, root string) error {
	p := askPath("Путь к JSON чата (session export, перетащите файл): ")
	if p == "" {
		return errors.New("путь не указан")
	}
	// Refuse absurdly large files before reading them fully into memory.
	if st, err := os.Stat(p); err != nil {
		return err
	} else if st.Size() > 50*1024*1024 {
		return fmt.Errorf("%s слишком большой для импорта (>50 МБ)", p)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	if !isSessionExport(data) {
		return fmt.Errorf("%s — это не экспорт чата OpenCode (нужны поля info и messages)", p)
	}
	return importChatFile(oc, env, root, p)
}

func importChatFile(oc string, env []string, root, p string) error {
	workdir := root
	if st := loadState(root); st.WorkDir != "" {
		workdir = st.WorkDir
	}
	// The import CLI auto-starts the managed service if needed. Point it at
	// a random free port first, otherwise a fresh portable config defaults
	// to port 28894 and collides with the host's own OpenCode service.
	if _, err := configureService(oc, env, workdir); err != nil {
		return err
	}
	out, e, err := runCmd(oc, env, workdir, "session", "import", p, "--directory", workdir)
	stopService(oc, env, workdir)
	if err != nil {
		return fmt.Errorf("%v %s", err, strings.TrimSpace(out+e))
	}
	fmt.Println("Чат импортирован в сессии OpenCode.")
	if strings.TrimSpace(out) != "" {
		fmt.Println(strings.TrimSpace(out))
	}
	return nil
}

// chooseWorkDir never asks the user to pick a folder. Priority: --work,
// then the folder used last time, then the mode default (home:
// <root>\work, USB: OpenCodeWork next to the exe, temp: OpenCodeWork on
// the Desktop).
func chooseWorkDir(opts options, st portableState, portable bool, home bool, exeDir string, root string) string {
	if opts.work != "" {
		if p, err := filepath.Abs(opts.work); err == nil {
			if isDir(p) {
				return p
			}
			// Explicit path requested: create it instead of silently falling back.
			if err := ensureDir(p); err == nil {
				return p
			}
		}
	}
	if st.WorkDir != "" && isDir(st.WorkDir) {
		return st.WorkDir
	}
	def := ""
	switch {
	case home:
		def = filepath.Join(root, "work")
	case portable:
		def = filepath.Join(exeDir, "OpenCodeWork")
	default:
		def = filepath.Join(desktopDir(), "OpenCodeWork")
	}
	_ = ensureDir(def)
	return def
}
func printMenu(portable bool, home bool, root, workdir string) {
	fmt.Println()
	fmt.Println("------------------------------------------------------------")
	if home {
		fmt.Println(" Режим: ДОМАШНИЙ (C:\\Arsebor100\\opencode-ars)")
	} else if portable {
		fmt.Println(" Режим: ФЛЕШКА (данные рядом с exe)")
	} else {
		fmt.Println(" Режим: ВРЕМЕННЫЙ (данные лаунчера удаляются при выходе)")
	}
	fmt.Println(" Данные: ", root)
	fmt.Println(" Проект: ", workdir)
	fmt.Println("------------------------------------------------------------")
	fmt.Println("  1) CMD / TUI   — новый чат в терминале")
	fmt.Println("  2) GUI / Web   — новый чат в браузере")
	fmt.Println("  3) Импорт чата (JSON)")
	fmt.Println("  4) Сохранить все чаты (JSON + Markdown)")
	fmt.Println("  5) Продолжить последний чат (терминал)")
	fmt.Println("  0) Выход")
	fmt.Println("------------------------------------------------------------")
}

func runExportAll(oc string, env []string, workdir, root string, portable bool) error {
	if _, err := configureService(oc, env, workdir); err != nil {
		return err
	}
	if err := startService(oc, env, workdir); err != nil {
		return err
	}
	dest := chatsDest(portable, root)
	n, runDir, err := exportSessions(oc, env, workdir, 0, dest)
	stopService(oc, env, workdir)
	if err != nil {
		return err
	}
	if n == 0 {
		fmt.Println("Чатов не найдено.")
		return nil
	}
	fmt.Printf("Сохранено чатов: %d\nПапка: %s\n", n, runDir)
	if confirm("Открыть папку с чатами?", true) {
		_ = exec.Command("explorer.exe", runDir).Start()
	}
	return nil
}

func runPrompt(oc string, env []string, workdir, root string, portable bool, st portableState, opts options) error {
	start := time.Now().UnixMilli()
	if _, err := configureService(oc, env, workdir); err != nil {
		return err
	}
	cmd := exec.Command(oc, "run", opts.prompt, "--auto")
	cmd.Env = env
	cmd.Dir = workdir
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	runErr := cmd.Run()

	env = portableEnv(root)
	_ = startService(oc, env, workdir)
	if !opts.noSave {
		offerSaveChats(oc, env, workdir, start, portable, root)
	}
	stopService(oc, env, workdir)
	st.LastMode = "run"
	saveState(root, st)
	// Propagate the child's failure (including ExitError) instead of
	// reporting success - callers/scripts must see a failed run.
	return runErr
}

func runSession(oc string, env []string, workdir, root string, portable bool, st portableState, mode string, opts options) error {	start := time.Now().UnixMilli()
	if _, err := configureService(oc, env, workdir); err != nil {
		return err
	}

	var sessionErr error
	if mode == "gui" {
		created, err := runGUI(oc, env, workdir, opts.noBrowser)
		if err != nil {
			stopService(oc, env, workdir)
			return err
		}
		// The fresh (still empty) chat must not be offered as a chat to save;
		// once the user writes in it, its updated time moves past this point.
		if created+1 > start {
			start = created + 1
		}
	} else {
		fmt.Println()
		fmt.Println("Запуск OpenCode TUI. Для выхода используйте меню/кнопку внутри OpenCode.")
		fmt.Println()
		if err := runTUI(oc, env, workdir, opts.continueChat); err != nil {
			fmt.Println("OpenCode завершился с ошибкой:", err)
			sessionErr = err
		}
	}

	// The managed server may have been left running. Bring it up so we can
	// query sessions through the server, then export and stop it.
	env = portableEnv(root)
	_ = startService(oc, env, workdir)
	if !opts.noSave {
		offerSaveChats(oc, env, workdir, start, portable, root)
	}
	stopService(oc, env, workdir)

	st.LastMode = mode
	saveState(root, st)
	// Propagate a TUI failure after the save-chats offer and cleanup above,
	// so menu/direct launches no longer report a crashed session as success.
	return sessionErr
}
