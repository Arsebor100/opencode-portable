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
	cli          bool
	gui          bool
	forcePortable bool
	forceTemp    bool
	work         string
	importConfig string
	importChat   string
	prompt       string
	exportAll    bool
	noSave       bool
	keep         bool
	noBrowser    bool
	version      bool
	help         bool
}

type portableState struct {
	WorkDir   string `json:"workdir,omitempty"`
	Onboarded bool   `json:"onboarded,omitempty"`
	LastMode  string `json:"lastMode,omitempty"`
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
		case a == "--portable":
			o.forcePortable = true
		case a == "--temp":
			o.forceTemp = true
		case a == "--no-save":
			o.noSave = true
		case a == "--keep":
			o.keep = true
		case a == "--no-browser":
			o.noBrowser = true
		case a == "--work":
			o.work = next()
		case strings.HasPrefix(a, "--work="):
			o.work = strings.TrimPrefix(a, "--work=")
		case a == "--import-config":
			o.importConfig = next()
		case strings.HasPrefix(a, "--import-config="):
			o.importConfig = strings.TrimPrefix(a, "--import-config=")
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
		case !strings.HasPrefix(a, "-") && o.work == "":
			o.work = a
		}
	}
	return o
}

func main() {
	restore := enableUTF8Console()
	defer restore()

	opts := parseArgs()
	if opts.version {
		fmt.Printf("OpenCode Portable %s\n", buildVersion)
		return
	}
	if opts.help {
		printHelp()
		return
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
	fmt.Print(`OpenCode Portable — один exe, который несёт внутри OpenCode.

Использование:
  OpenCodePortable.exe                 меню (CMD / GUI / импорт)
  OpenCodePortable.exe --cli           сразу терминальный интерфейс
  OpenCodePortable.exe --gui           сразу веб-интерфейс в браузере
  OpenCodePortable.exe --work D:\proj  рабочая папка
  OpenCodePortable.exe --portable      данные рядом с exe (для флешки)
  OpenCodePortable.exe --temp          временный режим без следов
  OpenCodePortable.exe --import-config file.json
  OpenCodePortable.exe --import-chat session.json
  OpenCodePortable.exe --run "сделай что-то"   один запрос без TUI
  OpenCodePortable.exe --export-all    выгрузить все чаты в папку
  --no-save      не предлагать сохранять чаты
  --no-browser   не открывать браузер в GUI
  --keep         не удалять временные данные (отладка)
  --version, --help

Если exe лежит на съёмном диске, портативный режим включается сам.
`)
}

func run(opts options) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exeDir := filepath.Dir(exe)

	portable, reason := detectPortable(exeDir, opts)
	root, actualPortable, err := prepareRoot(exeDir, portable, opts)
	if err != nil {
		return err
	}
	portable = actualPortable
	env := portableEnv(root)

	ocPath := ""
	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			if ocPath != "" {
				stopService(ocPath, portableEnv(root), root)
			}
			if !portable && !opts.keep {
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

	oc, err := resolveOpenCode(exeDir, root)
	if err != nil {
		return err
	}
	ocPath = oc

	cleanupStaleTemp(root)

	fmt.Println()
	fmt.Println("============================================================")
	fmt.Printf("  OpenCode Portable %s\n", buildVersion)
	if portable {
		fmt.Println("  Режим: ФЛЕШКА / съёмный диск — данные рядом с exe")
	} else {
		fmt.Println("  Режим: ВРЕМЕННЫЙ — на компьютере не остаётся данных")
	}
	if reason != "" {
		fmt.Println("  " + reason)
	}
	fmt.Printf("  Данные: %s\n", root)
	fmt.Println("============================================================")

	st := loadState(root)
	if !st.Onboarded && configLooksConfigured(configDir) {
		st.Onboarded = true
		saveState(root, st)
	}

	// In temp mode, offer to restore an opt-in profile from the Desktop.
	if !portable && !st.Onboarded {
		if profileExists() && confirm("Найден профиль OpenCode Portable на Рабочем столе. Загрузить конфиг и ключи?", true) {
			if err := loadProfile(oc, env, root, configDir); err != nil {
				fmt.Println("Профиль не загружен:", err)
			} else {
				st.Onboarded = true
			}
		}
	}

	if opts.importConfig != "" {
		res, err := importConfigFile(opts.importConfig, configDir)
		if err != nil {
			return err
		}
		printImportResult(res)
		st.Onboarded = true
		saveState(root, st)
		return nil
	}
	if opts.importChat != "" {
		if err := importChatFile(oc, env, root, opts.importChat); err != nil {
			return err
		}
		return nil
	}

	if !st.Onboarded {
		if err := onboarding(oc, env, root, configDir); err != nil {
			return err
		}
		st.Onboarded = true
	}

	workdir := chooseWorkDir(opts, st, portable, exeDir)
	st.WorkDir = workdir
	saveState(root, st)

	if opts.prompt != "" {
		return runPrompt(oc, env, workdir, root, portable, st, opts)
	}
	if opts.exportAll {
		return runExportAll(oc, env, workdir, root, portable)
	}
	if opts.cli {
		return runSession(oc, env, workdir, root, portable, st, "tui", opts)
	}
	if opts.gui {
		return runSession(oc, env, workdir, root, portable, st, "gui", opts)
	}

	for {
		printMenu(portable, root, workdir, st)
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
			if err := importAnyJSON(oc, env, root, configDir, "config"); err != nil {
				fmt.Println("Ошибка:", err)
			}
		case "4":
			if err := importAnyJSON(oc, env, root, configDir, "chat"); err != nil {
				fmt.Println("Ошибка:", err)
			}
		case "5":
			credentialsMenu(oc, env, workdir, configDir)
		case "6":
			workdir = promptWorkDir(workdir)
			st.WorkDir = workdir
			saveState(root, st)
		case "7":
			profileMenu(oc, env, root, configDir)
		case "8":
			_ = exec.Command("explorer.exe", root).Start()
		case "0", "q", "exit", "выход":
			if !portable && !opts.keep {
				if !confirm("Временные данные будут удалены. Выйти?", true) {
					continue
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

func detectPortable(exeDir string, opts options) (bool, string) {
	if opts.forceTemp {
		return false, "Принудительно включён временный режим."
	}
	if opts.forcePortable {
		return true, "Принудительно включён портативный режим."
	}
	if exists(filepath.Join(exeDir, ".portable")) || exists(filepath.Join(exeDir, "OpenCodePortableData")) {
		return true, "Найден маркер портативного режима."
	}
	switch getDriveType(exeDir) {
	case driveRemovable:
		return true, "Съёмный диск определён автоматически."
	case driveRemote:
		return true, "Сетевой диск определён автоматически."
	}
	return false, ""
}

func prepareRoot(exeDir string, portable bool, opts options) (string, bool, error) {
	if portable {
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

func cleanupStaleTemp(current string) {
	tmp := os.TempDir()
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-24 * time.Hour)
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "opencode-portable-") {
			continue
		}
		p := filepath.Join(tmp, e.Name())
		if samePath(p, current) {
			continue
		}
		if st, err := os.Stat(p); err == nil && st.ModTime().Before(cutoff) {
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

func configLooksConfigured(configDir string) bool {
	p := configFilePath(configDir)
	data, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	a := strings.TrimSpace(string(data))
	b := strings.TrimSpace(defaultConfig)
	return a != "" && a != b
}

func findInstalledConfig() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	for _, name := range []string{"opencode.json", "opencode.jsonc"} {
		p := filepath.Join(home, ".config", "opencode", name)
		if exists(p) {
			return p
		}
	}
	return ""
}

func onboarding(oc string, env []string, root, configDir string) error {
	fmt.Println()
	fmt.Println("=== Первый запуск ===")
	fmt.Println("Модель по умолчанию: Big Pickle — бесплатная, API-ключ не нужен.")
	fmt.Println("Нажмите Enter, чтобы сразу работать. Остальное — по желанию:")
	fmt.Println()
	installed := findInstalledConfig()
	opts := []string{
		"Продолжить с Big Pickle (по умолчанию, без ключа)",
	}
	if installed != "" {
		opts = append(opts, "Импортировать конфиг с этого компьютера ("+installed+")")
	} else {
		opts = append(opts, "Импортировать конфиг с этого компьютера — не найден")
	}
	opts = append(opts,
		"Импортировать JSON вручную (opencode.json / session export)",
		"Ввести API-ключ провайдера (если нужна другая модель)",
		"Выход",
	)
	start := 1
	for i, o := range opts {
		fmt.Printf("  %d) %s\n", i+start, o)
	}
	fmt.Println()
	choice := ask("Выбор [1]: ")
	if choice == "" {
		choice = "1"
	}
	switch choice {
	case "1":
		fmt.Println("Хорошо: работаем на Big Pickle без ключа. Каждый запуск — новый чат.")
		return nil
	case "2":
		if installed == "" {
			fmt.Println("Конфиг не найден. Выберите другой пункт.")
			return onboarding(oc, env, root, configDir)
		}
		res, err := importConfigFile(installed, configDir)
		if err != nil {
			fmt.Println("Ошибка импорта:", err)
			return onboarding(oc, env, root, configDir)
		}
		printImportResult(res)
		return nil
	case "3":
		if err := importAnyJSON(oc, env, root, configDir, ""); err != nil {
			fmt.Println("Ошибка:", err)
			return onboarding(oc, env, root, configDir)
		}
		return nil
	case "4":
		if err := setupAPIKey(configDir); err != nil {
			fmt.Println("Ошибка:", err)
			return onboarding(oc, env, root, configDir)
		}
		return nil
	case "5", "0":
		return errUserExit
	}
	fmt.Println("Не понял выбор.")
	return onboarding(oc, env, root, configDir)
}

func printImportResult(res *configImportResult) {
	fmt.Println()
	fmt.Println("Конфиг импортирован в портативную папку.")
	if res.Rewritten > 0 {
		fmt.Printf("  • переписано путей: %d\n", res.Rewritten)
	}
	if len(res.CopiedSecrets) > 0 {
		fmt.Printf("  • скопировано ключей/файлов: %d\n", len(res.CopiedSecrets))
	}
	if len(res.Removed) > 0 {
		fmt.Println("  • убрано несовместимое с этой машиной:")
		for _, r := range res.Removed {
			fmt.Println("      -", r)
		}
	}
	if res.Backup != "" {
		fmt.Println("  • бэкап старого конфига:", res.Backup)
	}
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

func importAnyJSON(oc string, env []string, root, configDir, kind string) error {
	p := askPath("Путь к JSON (перетащите файл сюда): ")
	if p == "" {
		return errors.New("путь не указан")
	}
	if isDir(p) {
		res, err := importConfigFile(p, configDir)
		if err != nil {
			return err
		}
		printImportResult(res)
		return nil
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	session := isSessionExport(data)
	if kind == "chat" {
		session = true
	}
	if kind == "config" {
		session = false
	}
	if session {
		return importChatFile(oc, env, root, p)
	}
	res, err := importConfigFile(p, configDir)
	if err != nil {
		return err
	}
	printImportResult(res)
	return nil
}

func importChatFile(oc string, env []string, root, p string) error {
	workdir := root
	if st := loadState(root); st.WorkDir != "" {
		workdir = st.WorkDir
	}
	out, e, err := runCmd(oc, env, workdir, "session", "import", p, "--directory", workdir)
	if err != nil {
		return fmt.Errorf("%v %s", err, strings.TrimSpace(out+e))
	}
	fmt.Println("Чат импортирован в сессии OpenCode.")
	if strings.TrimSpace(out) != "" {
		fmt.Println(strings.TrimSpace(out))
	}
	return nil
}

func chooseWorkDir(opts options, st portableState, portable bool, exeDir string) string {
	if opts.work != "" {
		p, err := filepath.Abs(opts.work)
		if err == nil && isDir(p) {
			return p
		}
	}
	if st.WorkDir != "" && isDir(st.WorkDir) {
		return st.WorkDir
	}
	// Default workspace: the launcher's own folder on the Desktop. Created
	// automatically; the user can still pick anything else (or --work).
	def := filepath.Join(desktopDir(), "OpenCodeWork")
	if err := ensureDir(def); err != nil {
		def, _ = os.UserHomeDir()
	}
	fmt.Println()
	fmt.Println("Папка проекта — где OpenCode будет работать с файлами.")
	fmt.Println("По умолчанию: своя папка на Рабочем столе (OpenCodeWork).")
	return promptWorkDir(def)
}

func promptWorkDir(def string) string {
	for {
		p := askPath(fmt.Sprintf("Папка проекта (Enter = %s): ", def))
		if p == "" {
			p = def
		}
		p = strings.Trim(p, `"'`)
		if p == "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if err == nil && isDir(abs) {
			return abs
		}
		fmt.Println("Папка не найдена:", p)
		if !confirm("Попробовать снова?", true) {
			return def
		}
	}
}

func printMenu(portable bool, root, workdir string, st portableState) {
	fmt.Println()
	fmt.Println("------------------------------------------------------------")
	if portable {
		fmt.Println(" Режим: ФЛЕШКА (данные на съёмном диске)")
	} else {
		fmt.Println(" Режим: ВРЕМЕННЫЙ (после выхода данных не останется)")
	}
	fmt.Println(" Данные: ", root)
	fmt.Println(" Проект: ", workdir)
	fmt.Println("------------------------------------------------------------")
	fmt.Println("  1) CMD / TUI   — терминальный интерфейс")
	fmt.Println("  2) GUI / Web   — открыть в браузере")
	fmt.Println("  3) Импорт конфига (opencode.json)")
	fmt.Println("  4) Импорт чата (session export JSON)")
	fmt.Println("  5) Ключи / подключения")
	fmt.Println("  6) Сменить папку проекта")
	fmt.Println("  7) Профиль на Рабочий стол (сохранить/загрузить)")
	fmt.Println("  8) Открыть папку данных")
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
	if runErr != nil {
		if _, ok := runErr.(*exec.ExitError); ok {
			return nil
		}
	}
	return runErr
}

func runSession(oc string, env []string, workdir, root string, portable bool, st portableState, mode string, opts options) error {	start := time.Now().UnixMilli()
	if _, err := configureService(oc, env, workdir); err != nil {
		return err
	}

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
		if err := runTUI(oc, env, workdir); err != nil {
			fmt.Println("OpenCode завершился с ошибкой:", err)
		}
	}

	// The managed server may have been left running. Bring it up so we can
	// query sessions through the API, then export and stop it.
	env = portableEnv(root)
	_ = startService(oc, env, workdir)
	if !opts.noSave {
		offerSaveChats(oc, env, workdir, start, portable, root)
	}
	stopService(oc, env, workdir)

	st.LastMode = mode
	saveState(root, st)
	return nil
}

func profileExists() bool {
	return isDir(filepath.Join(desktopDir(), "OpenCodePortable", "profile"))
}

func profileDir() string {
	return filepath.Join(desktopDir(), "OpenCodePortable", "profile")
}

func profileMenu(oc string, env []string, root, configDir string) {
	for {
		fmt.Println()
		fmt.Println("=== Профиль на Рабочем столе ===")
		fmt.Println("Профиль хранит конфиг и ключи, чтобы не вводить их каждый раз.")
		fmt.Println("Внимание: в профиле лежат секреты в открытом виде.")
		fmt.Println("  1) Сохранить текущий конфиг в профиль")
		fmt.Println("  2) Загрузить профиль (перезапишет текущий конфиг)")
		fmt.Println("  3) Показать путь профиля")
		fmt.Println("  0) Назад")
		switch ask("Выбор: ") {
		case "1":
			if err := saveProfile(oc, env, root, configDir); err != nil {
				fmt.Println("Ошибка:", err)
			} else {
				fmt.Println("Профиль сохранён:", profileDir())
			}
		case "2":
			if err := loadProfile(oc, env, root, configDir); err != nil {
				fmt.Println("Ошибка:", err)
			} else {
				fmt.Println("Профиль загружен.")
			}
		case "3":
			fmt.Println(profileDir())
		case "0", "":
			return
		}
	}
}

func saveProfile(oc string, env []string, root, configDir string) error {
	dst := profileDir()
	if err := ensureDir(dst); err != nil {
		return err
	}
	if err := copyDirContents(configDir, dst); err != nil {
		return err
	}
	out, _, err := runCmd(oc, env, root, "auth", "export")
	if err == nil && strings.TrimSpace(out) != "" && strings.TrimSpace(out) != "[]" {
		_ = os.WriteFile(filepath.Join(dst, "auth.json"), []byte(out), 0o600)
	}
	return nil
}

func loadProfile(oc string, env []string, root, configDir string) error {
	src := profileDir()
	if !isDir(src) {
		return errors.New("профиль не найден")
	}
	if err := ensureDir(configDir); err != nil {
		return err
	}
	if err := copyDirContents(src, configDir); err != nil {
		return err
	}
	authFile := filepath.Join(src, "auth.json")
	if exists(authFile) {
		out, e, err := runCmd(oc, env, root, "auth", "import", authFile)
		if err != nil {
			return fmt.Errorf("auth import: %v %s", err, strings.TrimSpace(out+e))
		}
	}
	return nil
}
