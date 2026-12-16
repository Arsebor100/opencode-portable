package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type SessionInfo struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	ParentID string `json:"parentID"`
	Time     struct {
		Created int64 `json:"created"`
		Updated int64 `json:"updated"`
	} `json:"time"`
	Location struct {
		Directory string `json:"directory"`
	} `json:"location"`
}

type sessionsResponse struct {
	Data   []SessionInfo `json:"data"`
	Cursor struct {
		Next     string `json:"next"`
		Previous string `json:"previous"`
	} `json:"cursor"`
}

// listSessions walks every page of the session list. The server paginates
// via query-string cursor (verified live: `?limit=5&cursor=...` advances),
// while the older `--param limit=1000` form was silently ignored - which
// meant exports could truncate at the server's default page size. Pages
// are deduped by ID so a server that ignores the cursor cannot loop or
// duplicate-export the first page.
func listSessions(oc string, env []string, workdir string) ([]SessionInfo, error) {
	var all []SessionInfo
	seen := map[string]bool{}
	cursor := ""
	complete := false
	for page := 0; page < 1000; page++ {
		path := "/api/session?limit=200&order=desc"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		out, e, err := runCmd(oc, env, workdir, "api", "get", path)
		if err != nil {
			return nil, fmt.Errorf("%v: %s", err, strings.TrimSpace(e))
		}
		out = stripANSI(out)
		start := strings.IndexByte(out, '{')
		end := strings.LastIndexByte(out, '}')
		if start < 0 || end <= start {
			return nil, fmt.Errorf("сервер вернул не JSON: %s", strings.TrimSpace(out))
		}
		var resp sessionsResponse
		if err := json.Unmarshal([]byte(out[start:end+1]), &resp); err != nil {
			return nil, fmt.Errorf("не удалось разобрать список сессий: %w", err)
		}
		fresh := 0
		for _, s := range resp.Data {
			if !seen[s.ID] {
				seen[s.ID] = true
				all = append(all, s)
				fresh++
			}
		}
		if fresh == 0 || len(resp.Data) < 200 || resp.Cursor.Next == "" || resp.Cursor.Next == cursor {
			complete = true
			break
		}
		cursor = resp.Cursor.Next
	}
	if !complete {
		return nil, fmt.Errorf("экспорт сессий неполный: достигнут лимит пагинации (1000 страниц x 200 сессий)")
	}
	return all, nil
}

func filterSessions(infos []SessionInfo, since int64) []SessionInfo {
	if since <= 0 {
		return infos
	}
	out := make([]SessionInfo, 0, len(infos))
	for _, s := range infos {
		last := s.Time.Updated
		if last < s.Time.Created {
			last = s.Time.Created
		}
		if last >= since {
			out = append(out, s)
		}
	}
	return out
}

type sessionExport struct {
	Info struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Agent string `json:"agent"`
		Model struct {
			ID         string `json:"id"`
			ProviderID string `json:"providerID"`
		} `json:"model"`
		Time struct {
			Created int64 `json:"created"`
			Updated int64 `json:"updated"`
		} `json:"time"`
		Location struct {
			Directory string `json:"directory"`
		} `json:"location"`
	} `json:"info"`
	Messages []exportMessage `json:"messages"`
}

type exportMessage struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Time struct {
		Created int64 `json:"created"`
	} `json:"time"`
	Metadata struct {
		DisplayText string `json:"displayText"`
	} `json:"metadata"`
	Model struct {
		ID         string `json:"id"`
		ProviderID string `json:"providerID"`
	} `json:"model"`
	Content []exportPart `json:"content"`
}

type exportPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Name string `json:"name"`
}

func deriveTitle(ex *sessionExport) string {
	if strings.TrimSpace(ex.Info.Title) != "" {
		return ex.Info.Title
	}
	for _, m := range ex.Messages {
		if m.Type != "user" {
			continue
		}
		t := strings.TrimSpace(m.Text)
		if t == "" {
			t = strings.TrimSpace(m.Metadata.DisplayText)
		}
		if t == "" {
			continue
		}
		t = strings.ReplaceAll(t, "\n", " ")
		t = strings.Join(strings.Fields(t), " ")
		r := []rune(t)
		if len(r) > 60 {
			r = r[:60]
		}
		return strings.TrimSpace(string(r))
	}
	return "Без названия"
}

func renderMarkdown(data []byte) (string, error) {
	var ex sessionExport
	if err := json.Unmarshal(data, &ex); err != nil {
		return "", err
	}
	var b strings.Builder
	title := deriveTitle(&ex)
	fmt.Fprintf(&b, "# %s\n\n", title)
	provider, modelID := ex.Info.Model.ProviderID, ex.Info.Model.ID
	if provider == "" && modelID == "" {
		for _, m := range ex.Messages {
			if m.Type == "assistant" && (m.Model.ProviderID != "" || m.Model.ID != "") {
				provider, modelID = m.Model.ProviderID, m.Model.ID
				break
			}
		}
	}
	model := strings.Trim(strings.TrimPrefix(provider+"/"+modelID, "/"), " ")
	if model == "" {
		model = "—"
	}
	fmt.Fprintf(&b, "- **Модель:** `%s`\n", model)
	if ex.Info.Agent != "" {
		fmt.Fprintf(&b, "- **Агент:** `%s`\n", ex.Info.Agent)
	}
	fmt.Fprintf(&b, "- **Создано:** %s\n", formatMillis(ex.Info.Time.Created))
	fmt.Fprintf(&b, "- **ID:** `%s`\n", ex.Info.ID)
	if ex.Info.Location.Directory != "" {
		fmt.Fprintf(&b, "- **Папка:** `%s`\n", ex.Info.Location.Directory)
	}
	fmt.Fprintf(&b, "\n_Экспортировано OpenCode Portable %s_\n\n---\n", timestamp())

	for _, m := range ex.Messages {
		switch m.Type {
		case "user":
			text := m.Text
			if strings.TrimSpace(text) == "" {
				text = m.Metadata.DisplayText
			}
			if strings.TrimSpace(text) == "" {
				continue
			}
			fmt.Fprintf(&b, "\n## 🧑 Пользователь · %s\n\n%s\n", formatMillis(m.Time.Created), normalizeNL(text))
		case "assistant":
			var texts []string
			var tools []string
			for _, p := range m.Content {
				switch p.Type {
				case "text":
					if strings.TrimSpace(p.Text) != "" {
						texts = append(texts, p.Text)
					}
				case "tool":
					if p.Name != "" {
						tools = append(tools, p.Name)
					}
				}
			}
			if len(texts) == 0 && len(tools) == 0 {
				continue
			}
			fmt.Fprintf(&b, "\n## 🤖 Ассистент · %s\n\n", formatMillis(m.Time.Created))
			if len(texts) > 0 {
				fmt.Fprintf(&b, "%s\n", normalizeNL(strings.Join(texts, "\n\n")))
			}
			if len(tools) > 0 {
				fmt.Fprintf(&b, "\n<sub>🔧 инструменты: %s</sub>\n", strings.Join(tools, ", "))
			}
		}
	}
	return b.String(), nil
}

func normalizeNL(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.TrimSpace(s)
}

func shortID(id string) string {
	if len(id) <= 6 {
		return id
	}
	return id[len(id)-6:]
}

// exportSessions writes every session updated at/after `since` into a fresh
// timestamped folder. Returns the number of chats and the folder path.
func exportSessions(oc string, env []string, workdir string, since int64, destRoot string) (int, string, error) {
	infos, err := listSessions(oc, env, workdir)
	if err != nil {
		return 0, "", err
	}
	infos = filterSessions(infos, since)
	if len(infos) == 0 {
		return 0, "", nil
	}
	runDir := filepath.Join(destRoot, timestamp())
	if err := ensureDir(runDir); err != nil {
		return 0, "", err
	}
	saved := 0
	var firstErr error
	for _, s := range infos {
		out, e, err := runCmd(oc, env, workdir, "session", "export", s.ID)
		if err != nil {
			fmt.Printf("  ! не удалось экспортировать %s: %v %s\n", s.ID, err, strings.TrimSpace(e))
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		// opencode may print logs/ANSI before the JSON payload.
		clean := stripANSI(out)
		jsonBytes := []byte(clean)
		start := strings.IndexByte(clean, '{')
		end := strings.LastIndexByte(clean, '}')
		if start >= 0 && end > start {
			jsonBytes = []byte(clean[start : end+1])
		}
		title := s.Title
		var ex sessionExport
		parsed := json.Unmarshal(jsonBytes, &ex) == nil
		if parsed && len(ex.Messages) == 0 {
			// Fresh empty chat created at GUI launch — nothing to save.
			continue
		}
		if parsed {
			title = deriveTitle(&ex)
		}
		if strings.TrimSpace(title) == "" {
			title = "chat"
		}
		base := slugify(title, 60) + "_" + shortID(s.ID)
		if err := os.WriteFile(filepath.Join(runDir, base+".json"), jsonBytes, 0o600); err != nil {
			fmt.Println("  ! запись JSON:", err)
			continue
		}
		if md, err := renderMarkdown(jsonBytes); err == nil {
			_ = os.WriteFile(filepath.Join(runDir, base+".md"), []byte(md), 0o600)
		} else {
			fmt.Println("  ! markdown:", err)
		}
		fmt.Printf("  ✓ %s\n", base)
		saved++
	}
	return saved, runDir, firstErr
}

func chatsDest(portable bool, root string) string {
	if portable {
		return filepath.Join(root, "Chats")
	}
	return filepath.Join(desktopDir(), "OpenCodeChats")
}

// offerSaveChats asks the user and exports the sessions touched in this run.
func offerSaveChats(oc string, env []string, workdir string, since int64, portable bool, root string) {
	infos, err := listSessions(oc, env, workdir)
	if err != nil {
		fmt.Println("Не удалось получить список чатов для сохранения:", err)
		if !portable {
			fmt.Println("Данные этой сессии ещё в папке:", root)
		}
		return
	}
	if len(infos) == 0 {
		return
	}
	infos = filterSessions(infos, since)
	if len(infos) == 0 {
		return
	}
	fmt.Printf("\nВ этой сессии чатов: %d\n", len(infos))
	for i, s := range infos {
		if i >= 8 {
			fmt.Printf("  ... и ещё %d\n", len(infos)-8)
			break
		}
		fmt.Printf("  • %s\n", s.Title)
	}
	if !confirm("Сохранить чаты перед выходом?", true) {
		if !portable {
			if confirm("Временные данные будут удалены. Точно не сохранять?", false) {
				return
			}
			// User changed their mind — save.
		} else {
			return
		}
	}
	dest := chatsDest(portable, root)
	n, runDir, err := exportSessions(oc, env, workdir, since, dest)
	if err != nil {
		fmt.Println("Ошибка экспорта:", err)
	}
	if n > 0 {
		fmt.Printf("Сохранено чатов: %d\nПапка: %s\n", n, runDir)
		if confirm("Открыть папку с чатами?", true) {
			_ = exec.Command("explorer.exe", runDir).Start()
		}
	}
}
