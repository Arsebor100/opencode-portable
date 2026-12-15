package main

// Self-update: on an interactive launch, ask GitHub for the latest release.
// When a newer version exists, download it next to the current exe as
// "<exe>.new" (resumable, SHA256-verified). The swap itself happens at the
// very start of the next launch (see applyPendingUpdate), or right away
// when launched through opencode-ars.cmd which knows the same trick.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	updateRepo     = "Arsebor100/opencode-portable"
	updateAPIBase  = "https://api.github.com/repos/" + updateRepo + "/releases/latest"
	updateDLBase   = "https://github.com/" + updateRepo + "/releases/download/"
	updateAsset    = "OpenCodePortable.exe"
	updateChecksum = "OpenCodePortable.exe.sha256"
)

type ghLatest struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	} `json:"assets"`
}

// parseVersion turns "v0.2.10" into [0,2,10]; unparseable parts count as 0.
func parseVersion(s string) [3]int {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	parts := strings.Split(s, ".")
	var v [3]int
	for i := 0; i < len(parts) && i < 3; i++ {
		n, _ := strconv.Atoi(parts[i])
		v[i] = n
	}
	return v
}

func compareVersions(a, b string) int {
	va, vb := parseVersion(a), parseVersion(b)
	for i := 0; i < 3; i++ {
		if va[i] != vb[i] {
			if va[i] < vb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func isDevBuild() bool {
	return buildVersion == "" || buildVersion == "dev"
}

// restoreOldExe puts the previous exe back after a failed swap/restart.
// Rename first, copy as fallback; errors are reported via the bool result
// instead of being silently ignored (a missing exe would brick the install).
func restoreOldExe(exe, oldPath string) bool {
	if exists(exe) {
		_ = os.Remove(exe)
	}
	if !exists(exe) {
		if err := os.Rename(oldPath, exe); err == nil {
			return true
		}
	}
	if err := copyFile(oldPath, exe); err == nil {
		_ = os.Remove(oldPath)
		return true
	}
	return false
}

// applyPendingUpdate swaps a previously downloaded "<exe>.new" into place
// and re-executes the new binary with the same arguments. Returns true when
// this process should simply exit (the child continues the run).
func applyPendingUpdate() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	_ = os.Remove(exe + ".old") // stale cleanup, best effort
	newPath := exe + ".new"
	st, err := os.Stat(newPath)
	if err != nil || st.IsDir() {
		return false
	}
	if st.Size() < 1024*1024 {
		fmt.Println("⚠️ Найдено слишком маленькое обновление — удаляю его, запускаю текущую версию.")
		_ = os.Remove(newPath)
		_ = os.Remove(newPath + ".sha256")
		return false
	}
	// Fail closed: a staged update must carry its SHA256 sidecar and match
	// it. checkForUpdate and promoteToHome both write the sidecar; deleting
	// it must not bypass verification.
	sumBytes, err := os.ReadFile(newPath + ".sha256")
	fields := strings.Fields(string(sumBytes))
	if err != nil || len(fields) == 0 {
		fmt.Println("⚠️ У обновления нет контрольной суммы — удаляю его, запускаю текущую версию.")
		_ = os.Remove(newPath)
		_ = os.Remove(newPath + ".sha256")
		return false
	}
	got, err := sha256Of(newPath)
	if err != nil || !strings.EqualFold(got, fields[0]) {
		fmt.Println("⚠️ Найдено обновление, но контрольная сумма не совпала — удаляю его.")
		_ = os.Remove(newPath)
		_ = os.Remove(newPath + ".sha256")
		return false
	}
	oldPath := exe + ".old"
	_ = os.Remove(oldPath)
	if err := os.Rename(exe, oldPath); err != nil {
		fmt.Printf("⚠️ Не удалось подготовить обновление (rename exe: %v). Запускаю текущую версию.\n", err)
		return false
	}
	if err := os.Rename(newPath, exe); err != nil {
		if !restoreOldExe(exe, oldPath) {
			fmt.Printf("⚠️ Не удалось вернуть старую версию: она сохранена как %s\n", oldPath)
		}
		return false
	}
	_ = os.Remove(newPath + ".sha256")
	typeLine("✨ Обновление применено, перезапускаюсь...")
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = os.Environ()
	if err := cmd.Start(); err != nil {
		// Roll back to the old exe so next launch is consistent.
		if restoreOldExe(exe, oldPath) {
			fmt.Println("Не удалось перезапуститься:", err)
			fmt.Println("Старая версия восстановлена. Запустите", filepath.Base(exe), "ещё раз вручную.")
		} else {
			fmt.Println("Не удалось перезапуститься:", err)
			fmt.Printf("⚠️ Старая версия сохранена как %s — переименуйте её в %s вручную.\n", oldPath, filepath.Base(exe))
		}
		return false
	}
	os.Exit(0)
	return true
}

// checkForUpdate asks GitHub about the newest release and, when this build
// is older and the user confirms, downloads the new exe next to the current
// one as ".new" for the next launch to swap in.
func checkForUpdate() {
	if isDevBuild() || os.Getenv("OPENCODE_PORTABLE_NO_UPDATE") == "1" {
		return
	}
	if !stdinIsTTY() {
		return // never consume scripted stdin or download unexpectedly
	}
	sp := startSpinner("Проверка обновлений...")
	latest, expectedSize, err := fetchLatest()
	sp.stop("")
	if err != nil || latest == "" {
		return
	}
	if compareVersions(latest, buildVersion) <= 0 {
		return
	}
	fmt.Printf("🔄 Доступна новая версия %s (у вас %s)\n", latest, buildVersion)
	if !confirm("Обновить сейчас? Скачается (~280 МБ) и применится при следующем запуске", true) {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	dst := exe + ".new"
	_ = os.Remove(dst)
	_ = os.Remove(dst + ".part")
	sp2 := startSpinner("Проверка файла обновления...")
	shaHex, err := fetchChecksum(latest)
	sp2.stop("")
	if err != nil || shaHex == "" {
		fmt.Println("Не удалось получить контрольную сумму, обновление отменено.")
		return
	}
	url := updateDLBase + latest + "/" + updateAsset
	fmt.Printf("Скачивание %s ...\n", latest)
	if err := downloadResumable(url, dst, expectedSize); err != nil {
		fmt.Println("Скачивание не удалось:", err)
		_ = os.Remove(dst)
		_ = os.Remove(dst + ".part")
		return
	}
	got, err := sha256Of(dst)
	if err != nil || !strings.EqualFold(got, shaHex) {
		fmt.Println("Контрольная сумма не совпала, обновление отменено.")
		_ = os.Remove(dst)
		_ = os.Remove(dst + ".part")
		return
	}
	// Sidecar lets the next launch re-verify before swapping.
	_ = os.WriteFile(dst+".sha256", []byte(shaHex+"  "+updateAsset+"\n"), 0o644)
	fmt.Println("✅ Обновление готово и проверено. Закройте программу и запустите снова — новая версия применится сама.")
}

func fetchLatest() (tag string, assetSize int64, err error) {
	client := &http.Client{Timeout: 8 * time.Second}
	req, err := http.NewRequest("GET", updateAPIBase, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "OpenCodePortable")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", 0, fmt.Errorf("http %d", resp.StatusCode)
	}
	var rel ghLatest
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return "", 0, err
	}
	for _, a := range rel.Assets {
		if a.Name == updateAsset {
			assetSize = a.Size
		}
	}
	return rel.TagName, assetSize, nil
}

func fetchChecksum(tag string) (string, error) {
	client := &http.Client{Timeout: 15 * time.Second}
	url := updateDLBase + tag + "/" + updateChecksum
	resp, err := client.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("http %d", resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return "", fmt.Errorf("empty checksum file")
	}
	return fields[0], nil
}

func sha256Of(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type progressWriter struct {
	total int64
	done  int64
	text  string
}

func (w *progressWriter) Write(p []byte) (int, error) {
	n := len(p)
	w.done += int64(n)
	if w.total > 0 {
		progressBar(float64(w.done)/float64(w.total), w.text)
	}
	return n, nil
}

// downloadResumable downloads url to dst, resuming partial transfers across
// retries (the same flaky-network problem run.ps1 solves with curl -C -).
func downloadResumable(url string, dst string, expectedSize int64) error {
	part := dst + ".part"
	client := &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 30 * time.Second}}
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(1<<uint(attempt-1)) * time.Second)
		}
		var offset int64
		if st, err := os.Stat(part); err == nil {
			offset = st.Size()
		}
		req, err := http.NewRequest("GET", url, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "OpenCodePortable")
		if offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != 200 && resp.StatusCode != 206 {
			lastErr = fmt.Errorf("http %d", resp.StatusCode)
			resp.Body.Close()
			continue
		}
		if resp.StatusCode == 206 {
			if cr := resp.Header.Get("Content-Range"); cr != "" && !strings.HasPrefix(cr, fmt.Sprintf("bytes %d-", offset)) {
				lastErr = fmt.Errorf("bad Content-Range %q for offset %d", cr, offset)
				resp.Body.Close()
				continue
			}
		}
		flags := os.O_CREATE | os.O_WRONLY
		startAt := offset
		if resp.StatusCode == 200 {
			flags |= os.O_TRUNC
			startAt = 0
		} else {
			flags |= os.O_APPEND
		}
		f, err := os.OpenFile(part, flags, 0o644)
		if err != nil {
			resp.Body.Close()
			return err
		}
		pw := &progressWriter{total: expectedSize, done: startAt, text: "Скачивание"}
		// Write to the file AND the progress counter. Copying only to pw
		// would discard the payload (found by external audit; the size
		// check below then refused every update download).
		_, copyErr := io.Copy(io.MultiWriter(f, pw), resp.Body)
		resp.Body.Close()
		_ = f.Close()
		finishProgress("Скачивание")
		if copyErr != nil {
			lastErr = copyErr
			continue
		}
		if expectedSize > 0 {
			st, err := os.Stat(part)
			if err != nil {
				return err
			}
			if st.Size() != expectedSize {
				lastErr = fmt.Errorf("got %d of %d bytes", st.Size(), expectedSize)
				continue
			}
		}
		return os.Rename(part, dst)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("download failed")
	}
	return lastErr
}
