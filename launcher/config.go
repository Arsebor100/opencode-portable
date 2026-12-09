package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const defaultConfig = `{
  "$schema": "https://opencode.ai/config.json",
  "model": "opencode/big-pickle",
  "update": "disable",
  "snapshots": false
}
`

// defaultAgentsMD is written into every fresh portable config. Keep it in
// sync with the launcher behaviour: free Big Pickle model by default, a new
// chat per launch, JSON as the canonical chat format, Desktop work folder,
// and agent-desktop may only be installed into the portable temp/tools area.
const defaultAgentsMD = `# OpenCode Portable — правила

- Модель по умолчанию: ` + "`opencode/big-pickle`" + ` (бесплатная, API-ключ не нужен). Не спрашивай ключи и не предлагай платные провайдеры, пока пользователь сам не попросит другую модель.
- Каждый запуск создаёт новый чат. Продолжай старый только если пользователь явно попросит.
- Рабочая папка по умолчанию: папка ` + "`OpenCodeWork`" + ` на Рабочем столе (можно сменить через ` + "`--work`" + ` или меню лаунчера, пункт 6).
- Формат чатов: JSON-экспорт OpenCode (` + "`session export`" + `) — главный формат; Markdown для чтения делает лаунчер.

## agent-desktop (инструменты рабочего стола)

Если задача требует agent-desktop, а его нет в PATH или MCP не подключён:

- Ставь его ТОЛЬКО в портативную папку: ` + "`%TMP%\\agent-desktop`" + ` или ` + "`<корень портативного режима>\\tools\\agent-desktop`" + `.
- Способ: ` + "`pip install --target <папка> agent-desktop`" + `, ` + "`npm install --prefix <папка> agent-desktop`" + ` или скачай готовый бинарник в эту папку.
- Никаких глобальных установок, никаких прав администратора, ничего в систему и в домашние папки обычного OpenCode.
- После установки пропиши путь к исполняемому файлу в MCP-конфиг (` + "`mcp.servers.agent-desktop.command`" + `) и используй дальше.
- Если поставить не получилось (нет сети и т.п.) — честно скажи пользователю и продолжай без него.
`

var fileRefRe = regexp.MustCompile(`\{file:([^}]+)\}`)

func ensureConfig(configDir string) error {
	if err := ensureDir(configDir); err != nil {
		return err
	}
	jsonPath := filepath.Join(configDir, "opencode.json")
	jsoncPath := filepath.Join(configDir, "opencode.jsonc")
	if !exists(jsonPath) && !exists(jsoncPath) {
		if err := os.WriteFile(jsonPath, []byte(defaultConfig), 0o644); err != nil {
			return err
		}
	}
	// Portable rules for the agent (Big Pickle default, agent-desktop only
	// into the portable temp/tools folder, etc.). Never overwrite a user's
	// own AGENTS.md from an imported config.
	agentsPath := filepath.Join(configDir, "AGENTS.md")
	if !exists(agentsPath) {
		_ = os.WriteFile(agentsPath, []byte(defaultAgentsMD), 0o644)
	}
	return nil
}

func configFilePath(configDir string) string {
	p := filepath.Join(configDir, "opencode.json")
	if exists(p) {
		return p
	}
	return filepath.Join(configDir, "opencode.jsonc")
}

func loadConfigMap(configDir string) (map[string]any, string, error) {
	p := configFilePath(configDir)
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{}, p, nil
		}
		return nil, p, err
	}
	var cfg map[string]any
	if err := json.Unmarshal(stripJSONC(data), &cfg); err != nil {
		return nil, p, fmt.Errorf("не удалось разобрать %s: %w", p, err)
	}
	return cfg, p, nil
}

func saveConfigMap(configDir string, cfg map[string]any) error {
	if err := ensureDir(configDir); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	p := filepath.Join(configDir, "opencode.json")
	if err := writeFileAtomic(p, data, 0o644); err != nil {
		return err
	}
	// Remove the JSONC twin so OpenCode does not pick the stale one.
	_ = os.Remove(filepath.Join(configDir, "opencode.jsonc"))
	return nil
}

func expandHome(p string) string {
	p = strings.TrimSpace(p)
	p = strings.ReplaceAll(p, `\\`, `\`)
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		home, err := os.UserHomeDir()
		if err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	if strings.HasPrefix(p, "$HOME/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, p[6:])
	}
	return p
}

// copySecretRefs copies every {file:...} target into the portable config
// folder and rewrites the reference to a relative path.
func copySecretRefs(raw, srcDir, configDir string) (string, []string) {
	var copied []string
	seen := map[string]string{} // source path -> portable name
	used := map[string]bool{}

	raw = fileRefRe.ReplaceAllStringFunc(raw, func(m string) string {
		sub := fileRefRe.FindStringSubmatch(m)
		if len(sub) != 2 {
			return m
		}
		p := expandHome(sub[1])
		if !filepath.IsAbs(p) {
			p = filepath.Join(srcDir, p)
		}
		p = filepath.Clean(p)
		st, err := os.Stat(p)
		if err != nil || st.IsDir() {
			return m
		}
		if name, ok := seen[p]; ok {
			return "{file:./secrets/" + name + "}"
		}
		base := filepath.Base(p)
		name := base
		for i := 2; used[name]; i++ {
			name = fmt.Sprintf("%s-%d%s", strings.TrimSuffix(base, filepath.Ext(base)), i, filepath.Ext(base))
		}
		seen[p] = name
		used[name] = true
		dst := filepath.Join(configDir, "secrets", name)
		if err := copyFile(p, dst); err != nil {
			fmt.Printf("  ! не удалось скопировать ключ %s: %v\n", p, err)
			return m
		}
		copied = append(copied, dst)
		return "{file:./secrets/" + name + "}"
	})
	return raw, copied
}

func rewriteHomePaths(s, configDir string) (string, int) {
	target := filepath.ToSlash(configDir)
	candidates := []string{
		`~/.config/opencode`,
		`~\.config\opencode`,
		`%USERPROFILE%\.config\opencode`,
		`%USERPROFILE%/.config/opencode`,
		`$HOME/.config/opencode`,
	}
	home, _ := os.UserHomeDir()
	if home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".config", "opencode"),
			strings.ReplaceAll(filepath.Join(home, ".config", "opencode"), `\`, `\\`),
		)
	}
	n := 0
	for _, c := range candidates {
		if c == "" {
			continue
		}
		n += strings.Count(s, c)
		s = strings.ReplaceAll(s, c, target)
	}
	return s, n
}

type configImportResult struct {
	Path          string
	Removed       []string
	CopiedSecrets []string
	Rewritten     int
	Backup        string
}

func importConfigFile(src, configDir string) (*configImportResult, error) {
	if isDir(src) {
		found := ""
		for _, name := range []string{"opencode.json", "opencode.jsonc", "config.json"} {
			p := filepath.Join(src, name)
			if exists(p) {
				found = p
				break
			}
		}
		if found == "" {
			return nil, fmt.Errorf("в папке %s нет opencode.json / opencode.jsonc", src)
		}
		src = found
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return nil, err
	}
	srcDir := filepath.Dir(src)

	res := &configImportResult{Path: src}
	raw := string(data)
	raw, res.CopiedSecrets = copySecretRefs(raw, srcDir, configDir)
	raw, res.Rewritten = rewriteHomePaths(raw, configDir)

	var cfg map[string]any
	if err := json.Unmarshal(stripJSONC([]byte(raw)), &cfg); err != nil {
		return nil, fmt.Errorf("это не корректный JSON/JSONC: %w", err)
	}

	res.Removed = sanitizeConfig(cfg)

	// Preserve extra secret files and agent instructions from the source
	// config folder, but never overwrite what we already copied.
	if d := filepath.Join(srcDir, "secrets"); isDir(d) {
		copyDirMissing(d, filepath.Join(configDir, "secrets"))
	}
	if p := filepath.Join(srcDir, "AGENTS.md"); exists(p) {
		// An explicit config import wins over the generated portable rules.
		_ = copyFile(p, filepath.Join(configDir, "AGENTS.md"))
	}

	if err := ensureDir(configDir); err != nil {
		return nil, err
	}
	old := configFilePath(configDir)
	if exists(old) {
		res.Backup = old + ".bak-" + timestamp()
		_ = copyFile(old, res.Backup)
	}
	if err := saveConfigMap(configDir, cfg); err != nil {
		return nil, err
	}
	return res, nil
}

func copyDirMissing(src, dst string) {
	entries, err := os.ReadDir(src)
	if err != nil {
		return
	}
	_ = ensureDir(dst)
	for _, e := range entries {
		s := filepath.Join(src, e.Name())
		d := filepath.Join(dst, e.Name())
		if e.IsDir() {
			copyDirMissing(s, d)
			continue
		}
		if !exists(d) {
			_ = copyFile(s, d)
		}
	}
}

// sanitizeMCPServers deletes local MCP servers whose command executable
// does not exist on this machine. Remote servers are kept as-is.
func sanitizeMCPServers(servers map[string]any) []string {
	var removed []string
	for name, v := range servers {
		sm, ok := v.(map[string]any)
		if !ok {
			continue
		}
		typ, _ := sm["type"].(string)
		if typ != "" && typ != "local" {
			continue
		}
		if _, hasURL := sm["url"]; hasURL {
			continue
		}
		exe := ""
		switch c := sm["command"].(type) {
		case []any:
			if len(c) > 0 {
				exe, _ = c[0].(string)
			}
		case []string:
			if len(c) > 0 {
				exe = c[0]
			}
		case string:
			exe = c
		}
		// Also drop servers pinned to a missing working directory.
		cwd, _ := sm["cwd"].(string)
		if exe != "" && !commandExists(exe) {
			delete(servers, name)
			removed = append(removed, "MCP "+name+" (нет "+exe+")")
			continue
		}
		if cwd != "" && !exists(expandHome(cwd)) {
			delete(servers, name)
			removed = append(removed, "MCP "+name+" (нет папки "+cwd+")")
		}
	}
	return removed
}

// sanitizeConfig removes local MCP servers and plugins whose executables or
// paths do not exist on this machine. This is what makes an imported desktop
// config survive on a fresh PC.
func sanitizeConfig(cfg map[string]any) []string {
	var removed []string

	if _, ok := cfg["update"]; !ok {
		cfg["update"] = "disable"
	}
	if _, ok := cfg["snapshots"]; !ok {
		cfg["snapshots"] = false
	}

	if mcp, ok := cfg["mcp"].(map[string]any); ok {
		if servers, ok := mcp["servers"].(map[string]any); ok {
			removed = append(removed, sanitizeMCPServers(servers)...)
			if len(servers) == 0 {
				delete(mcp, "servers")
			}
		}
		// Older configs used a flat map: "mcp": {"name": {...}}.
		for name, v := range mcp {
			if name == "servers" || name == "timeout" {
				continue
			}
			sm, ok := v.(map[string]any)
			if !ok {
				continue
			}
			one := map[string]any{name: sm}
			removed = append(removed, sanitizeMCPServers(one)...)
			if len(one) == 0 {
				delete(mcp, name)
			}
		}
		if len(mcp) == 0 {
			delete(cfg, "mcp")
		}
	}

	if plugins, ok := cfg["plugins"].([]any); ok {
		kept := make([]any, 0, len(plugins))
		for _, p := range plugins {
			switch v := p.(type) {
			case string:
				if strings.HasPrefix(v, ".") || filepath.IsAbs(v) {
					if !exists(v) {
						removed = append(removed, "plugin "+v)
						continue
					}
				}
			case map[string]any:
				pkg, _ := v["package"].(string)
				if pkg != "" && (strings.HasPrefix(pkg, ".") || filepath.IsAbs(pkg)) && !exists(pkg) {
					removed = append(removed, "plugin "+pkg)
					continue
				}
			}
			kept = append(kept, p)
		}
		cfg["plugins"] = kept
	}
	return removed
}

var providerChoices = []struct {
	ID   string
	Name string
}{
	{"google", "Google Gemini"},
	{"anthropic", "Anthropic Claude"},
	{"openai", "OpenAI"},
	{"groq", "Groq"},
	{"cerebras", "Cerebras"},
	{"openrouter", "OpenRouter"},
	{"xai", "xAI Grok"},
	{"deepseek", "DeepSeek"},
	{"mistral", "Mistral"},
}

func setupAPIKey(configDir string) error {
	fmt.Println()
	for i, p := range providerChoices {
		fmt.Printf("  %d) %s (%s)\n", i+1, p.Name, p.ID)
	}
	fmt.Printf("  %d) Другой provider ID\n", len(providerChoices)+1)
	choiceStr := ask("Провайдер: ")
	n, err := strconv.Atoi(strings.TrimSpace(choiceStr))
	if err != nil || n < 1 || n > len(providerChoices)+1 {
		return fmt.Errorf("неверный выбор")
	}
	provider := ""
	if n == len(providerChoices)+1 {
		provider = strings.TrimSpace(ask("Введите provider ID (например google, openai, anthropic): "))
	} else {
		provider = providerChoices[n-1].ID
	}
	if provider == "" {
		return fmt.Errorf("provider не указан")
	}

	key, err := readPassword("API ключ (ввод скрыт): ")
	if err != nil {
		return err
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return fmt.Errorf("ключ не введён")
	}

	if err := ensureDir(filepath.Join(configDir, "secrets")); err != nil {
		return err
	}
	keyFile := filepath.Join(configDir, "secrets", provider+"-key")
	if err := os.WriteFile(keyFile, []byte(key), 0o600); err != nil {
		return err
	}

	cfg, _, err := loadConfigMap(configDir)
	if err != nil {
		return err
	}
	providers, _ := cfg["providers"].(map[string]any)
	if providers == nil {
		providers = map[string]any{}
		cfg["providers"] = providers
	}
	prov, _ := providers[provider].(map[string]any)
	if prov == nil {
		prov = map[string]any{}
		providers[provider] = prov
	}
	settings, _ := prov["settings"].(map[string]any)
	if settings == nil {
		settings = map[string]any{}
		prov["settings"] = settings
	}
	settings["apiKey"] = "{file:./secrets/" + provider + "-key}"

	if err := saveConfigMap(configDir, cfg); err != nil {
		return err
	}
	fmt.Printf("Ключ сохранён: %s\n", keyFile)
	return nil
}

func setDefaultModel(configDir string) error {
	cfg, _, err := loadConfigMap(configDir)
	if err != nil {
		return err
	}
	cur, _ := cfg["model"].(string)
	m := askDefault("Модель по умолчанию (provider/model)", cur)
	if m == "" || m == cur {
		return nil
	}
	cfg["model"] = m
	if err := saveConfigMap(configDir, cfg); err != nil {
		return err
	}
	fmt.Println("Модель сохранена:", m)
	return nil
}

func credentialsMenu(oc string, env []string, workdir, configDir string) {
	for {
		fmt.Println()
		fmt.Println("=== Ключи и подключения ===")
		fmt.Println("  1) Ввести API-ключ провайдера")
		fmt.Println("  2) Импортировать auth JSON (opencode auth export)")
		fmt.Println("  3) Экспортировать auth JSON (с секретами!)")
		fmt.Println("  4) Показать подключённые интеграции")
		fmt.Println("  5) Задать модель по умолчанию")
		fmt.Println("  0) Назад")
		switch ask("Выбор: ") {
		case "1":
			if err := setupAPIKey(configDir); err != nil {
				fmt.Println("Ошибка:", err)
			}
		case "2":
			p := askPath("Путь к auth JSON (перетащите файл): ")
			if p == "" {
				continue
			}
			out, e, err := runCmd(oc, env, workdir, "auth", "import", p)
			if err != nil {
				fmt.Printf("Ошибка: %v\n%s\n", err, strings.TrimSpace(out+e))
			} else {
				fmt.Println("Импортировано.")
			}
		case "3":
			out, e, err := runCmd(oc, env, workdir, "auth", "export")
			if err != nil {
				fmt.Printf("Ошибка: %v\n%s\n", err, strings.TrimSpace(e))
				continue
			}
			dst := filepath.Join(configDir, "auth-export-"+timestamp()+".json")
			if err := os.WriteFile(dst, []byte(out), 0o600); err != nil {
				fmt.Println("Ошибка записи:", err)
			} else {
				fmt.Println("Сохранено (там секреты!):", dst)
			}
		case "4":
			out, e, err := runCmd(oc, env, workdir, "auth", "list")
			if err != nil && strings.TrimSpace(out) == "" {
				fmt.Println("Ошибка:", err, strings.TrimSpace(e))
			} else {
				fmt.Print(out)
			}
		case "5":
			if err := setDefaultModel(configDir); err != nil {
				fmt.Println("Ошибка:", err)
			}
		case "0", "":
			return
		}
	}
}
