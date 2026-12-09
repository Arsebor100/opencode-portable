package main

import (
	"os"
	"path/filepath"
)

// Default model is the free Big Pickle model: it works immediately, with no
// setup at all. Nothing is imported from the host machine.
const defaultConfig = `{
  "$schema": "https://opencode.ai/config.json",
  "model": "opencode/big-pickle",
  "update": "disable",
  "snapshots": false
}
`

// defaultAgentsMD is written into every fresh portable config. Keep it in
// sync with the launcher behaviour: Big Pickle by default, a new chat per
// launch, JSON as the canonical chat format, and agent-desktop may only be
// installed into the portable temp/tools area.
const defaultAgentsMD = `# OpenCode Portable — правила

- Модель по умолчанию: ` + "`opencode/big-pickle`" + ` (бесплатная, настройка не нужна). Не предлагай другие модели, пока пользователь сам не попросит.
- Каждый запуск создаёт новый чат. Продолжай старый только если пользователь явно попросит.
- Рабочая папка уже выбрана лаунчером (по умолчанию — своя папка). Не спрашивай, какую папку выбрать, если пользователь не сказал сам.
- Формат чатов: JSON-экспорт OpenCode (` + "`session export`" + `) — главный формат; Markdown для чтения делает лаунчер.

## agent-desktop (инструменты рабочего стола)

Если задача требует agent-desktop, а его нет в PATH или MCP не подключён:

- Ставь его ТОЛЬКО в портативную папку: ` + "`%TMP%\\agent-desktop`" + ` или ` + "`<корень данных лаунчера>\\tools\\agent-desktop`" + `.
- Способ: ` + "`pip install --target <папка> agent-desktop`" + `, ` + "`npm install --prefix <папка> agent-desktop`" + ` или скачай готовый бинарник в эту папку.
- Никаких глобальных установок, никаких прав администратора, ничего в систему и в домашние папки обычного OpenCode.
- После установки пропиши путь к исполняемому файлу в MCP-конфиг (` + "`mcp.servers.agent-desktop.command`" + `) и используй дальше.
- Если поставить не получилось (нет сети и т.п.) — честно скажи пользователю и продолжай без него.
`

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
	// Portable rules for the agent. Never overwrite an existing AGENTS.md.
	agentsPath := filepath.Join(configDir, "AGENTS.md")
	if !exists(agentsPath) {
		_ = os.WriteFile(agentsPath, []byte(defaultAgentsMD), 0o644)
	}
	return nil
}
