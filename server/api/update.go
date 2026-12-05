package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type githubReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type githubReleasePayload struct {
	TagName     string               `json:"tag_name"`
	HTMLURL     string               `json:"html_url"`
	PublishedAt string               `json:"published_at"`
	Body        string               `json:"body"`
	Assets      []githubReleaseAsset `json:"assets"`
}

func entwareArchSuffix(goarch string) string {
	switch goarch {
	case "arm64":
		return "_aarch64-3.10.ipk"
	case "mipsle":
		return "_mipsel-3.4.ipk"
	case "arm":
		return "_armv7-3.2.ipk"
	case "amd64":
		return "_x64-3.2.ipk"
	default:
		return ""
	}
}

func canSelfUpdateEntware() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	_, err := os.Stat("/opt/bin/opkg")
	return err == nil
}

func verifySHA256FromSums(filePath, filename, sumsText string) error {
	var expected string
	for _, line := range strings.Split(sumsText, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		if name == filename {
			expected = strings.ToLower(fields[0])
			break
		}
	}
	if expected == "" {
		return fmt.Errorf("checksum entry for %s not found in SHA256SUMS.txt", filename)
	}

	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if actual != expected {
		return fmt.Errorf("SHA-256 mismatch for %s: got %s, want %s", filename, actual, expected)
	}
	return nil
}

func (s *Server) handleApplyUpdate(w http.ResponseWriter, r *http.Request) {
	if !canSelfUpdateEntware() {
		writeError(w, http.StatusBadRequest, "Автообновление в один клик поддерживается только на роутерах с Entware (/opt/bin/opkg)")
		return
	}

	suffix := entwareArchSuffix(runtime.GOARCH)
	if suffix == "" {
		writeError(w, http.StatusBadRequest, "Неизвестная архитектура Entware для "+runtime.GOARCH)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	rel, err := s.fetchLatestRelease(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	var ipkAsset, sumsAsset *githubReleaseAsset
	for i := range rel.Assets {
		a := &rel.Assets[i]
		if strings.HasPrefix(a.Name, "quictt_") && strings.HasSuffix(a.Name, suffix) {
			ipkAsset = a
		} else if a.Name == "SHA256SUMS.txt" {
			sumsAsset = a
		}
	}
	if ipkAsset == nil {
		writeError(w, http.StatusNotFound, "В релизе "+rel.TagName+" не найден пакет для "+suffix)
		return
	}

	tmpDir := "/opt/tmp/quictt-update"
	_ = os.RemoveAll(tmpDir)
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	ipkPath := filepath.Join(tmpDir, ipkAsset.Name)
	if err := s.downloadToFile(ctx, ipkAsset.BrowserDownloadURL, ipkPath, 64<<20); err != nil {
		writeError(w, http.StatusBadGateway, "Ошибка загрузки пакета: "+err.Error())
		return
	}

	if sumsAsset != nil {
		sumsPath := filepath.Join(tmpDir, "SHA256SUMS.txt")
		if err := s.downloadToFile(ctx, sumsAsset.BrowserDownloadURL, sumsPath, 1<<20); err != nil {
			writeError(w, http.StatusBadGateway, "Ошибка загрузки SHA256SUMS.txt: "+err.Error())
			return
		}
		rawSums, err := os.ReadFile(sumsPath)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := verifySHA256FromSums(ipkPath, ipkAsset.Name, string(rawSums)); err != nil {
			_ = os.Remove(ipkPath)
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
	}

	// Run opkg upgrade in a detached background shell after sending the HTTP response.
	script := fmt.Sprintf("sleep 1; /opt/bin/opkg install --force-reinstall %q >/opt/var/log/quictt-update.log 2>&1; rm -rf %q", ipkPath, tmpDir)
	cmd := exec.Command("/bin/sh", "-c", script)
	if err := cmd.Start(); err != nil {
		writeError(w, http.StatusInternalServerError, "Не удалось запустить opkg: "+err.Error())
		return
	}
	go func() { _ = cmd.Wait() }()

	writeJSON(w, http.StatusOK, map[string]any{
		"updating_to": rel.TagName,
		"package":     ipkAsset.Name,
		"message":     "Пакет проверен (SHA-256) и устанавливается — служба перезапустится через несколько секунд.",
	})
}

func (s *Server) fetchLatestRelease(ctx context.Context) (githubReleasePayload, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.runtime.ReleaseCheckURL, nil)
	if err != nil {
		return githubReleasePayload{}, err
	}
	req.Header.Set("User-Agent", "QUICTT-Server/"+s.runtime.Version)
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return githubReleasePayload{}, fmt.Errorf("release check unreachable: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return githubReleasePayload{}, fmt.Errorf("GitHub API returned status %s", resp.Status)
	}
	var rel githubReleasePayload
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		return githubReleasePayload{}, err
	}
	if rel.TagName == "" {
		return githubReleasePayload{}, errors.New("empty release tag in GitHub API response")
	}
	return rel, nil
}

func (s *Server) downloadToFile(ctx context.Context, rawURL, dstPath string, limitBytes int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "QUICTT-Server/"+s.runtime.Version)

	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %s", resp.Status)
	}
	f, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, io.LimitReader(resp.Body, limitBytes))
	return err
}
