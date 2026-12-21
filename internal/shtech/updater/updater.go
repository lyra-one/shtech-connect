package updater

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultRepo        = "lyra-one/shtech-connect"
	DefaultAPIBase     = "https://api.github.com"
	DefaultWebBase     = "https://github.com"
	maxChecksumBytes   = 1 << 20
	maxArchiveBytes    = 64 << 20
	maxBinaryBytes     = 64 << 20
	defaultHTTPTimeout = 30 * time.Second
)

var (
	ErrDevVersion       = errors.New("DEV_VERSION")
	ErrChecksumMismatch = errors.New("CHECKSUM_MISMATCH")
	ErrAssetNotFound    = errors.New("ASSET_NOT_FOUND")
	ErrInsecureURL      = errors.New("INSECURE_DOWNLOAD_URL")
)

type Info struct {
	CurrentVersion string `json:"current_version"`
	LatestVersion  string `json:"latest_version"`
	ReleaseURL     string `json:"release_url"`
	AssetName      string `json:"asset_name"`
	AssetURL       string `json:"asset_url"`
	AssetSize      int64  `json:"asset_size"`
	ChecksumURL    string `json:"checksum_url"`
	HasUpdate      bool   `json:"has_update"`
}

type Client struct {
	Repo               string
	APIBase            string
	WebBase            string
	HTTPClient         *http.Client
	GOOS               string
	GOARCH             string
	AllowInsecureLocal bool // unit tests only
}

func NewClient() *Client {
	return &Client{
		Repo:       DefaultRepo,
		APIBase:    DefaultAPIBase,
		HTTPClient: &http.Client{Timeout: defaultHTTPTimeout},
		GOOS:       runtime.GOOS,
		GOARCH:     runtime.GOARCH,
	}
}

func (c *Client) defaults() (repo, apiBase, webBase, goos, goarch string, httpClient *http.Client) {
	repo = c.Repo
	if repo == "" {
		repo = DefaultRepo
	}
	apiBase = strings.TrimRight(c.APIBase, "/")
	if apiBase == "" {
		apiBase = DefaultAPIBase
	}
	webBase = strings.TrimRight(c.WebBase, "/")
	if webBase == "" {
		webBase = DefaultWebBase
	}
	goos = c.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch = c.GOARCH
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	httpClient = c.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultHTTPTimeout}
	}
	return
}

func expectedAssetName(goos, goarch string) string {
	if goos == "windows" {
		return fmt.Sprintf("shtech-connect-%s-%s.zip", goos, goarch)
	}
	return fmt.Sprintf("shtech-connect-%s-%s.tar.gz", goos, goarch)
}

func expectedBinaryName(goos string) string {
	if goos == "windows" {
		return "shtech-connect.exe"
	}
	return "shtech-connect"
}

func parseSemver(v string) ([3]int, error) {
	var out [3]int
	s := strings.TrimSpace(v)
	if s == "" || s == "dev" || strings.HasPrefix(s, "dev-") {
		return out, ErrDevVersion
	}
	s = strings.TrimPrefix(s, "v")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return out, fmt.Errorf("invalid version %q", v)
	}
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil || n < 0 {
			return out, fmt.Errorf("invalid version %q", v)
		}
		out[i] = n
	}
	return out, nil
}

func IsNewer(current, latest string) (bool, error) {
	cur, err := parseSemver(current)
	if err != nil {
		return false, err
	}
	lat, err := parseSemver(latest)
	if err != nil {
		return false, err
	}
	for i := 0; i < 3; i++ {
		if lat[i] > cur[i] {
			return true, nil
		}
		if lat[i] < cur[i] {
			return false, nil
		}
	}
	return false, nil
}

func (c *Client) validateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInsecureURL, err)
	}
	if u.Scheme == "https" {
		return nil
	}
	if c.AllowInsecureLocal && u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost") {
		return nil
	}
	return fmt.Errorf("%w: refusing non-HTTPS URL %q", ErrInsecureURL, raw)
}

func (c *Client) checkLatestViaWebRedirect(ctx context.Context, currentVersion, repo, webBase, goos, goarch string, baseClient *http.Client) (Info, error) {
	latestURL := fmt.Sprintf("%s/%s/releases/latest", webBase, repo)
	if err := c.validateURL(latestURL); err != nil {
		return Info{}, err
	}
	noFollow := *baseClient
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestURL, nil)
	if err != nil {
		return Info{}, err
	}
	req.Header.Set("User-Agent", "shtech-connect/"+currentVersion)
	resp, err := noFollow.Do(req)
	if err != nil {
		return Info{}, fmt.Errorf("Releases 页面跳转检查失败（%s）：%w", latestURL, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusMovedPermanently && resp.StatusCode != http.StatusTemporaryRedirect && resp.StatusCode != http.StatusSeeOther {
		return Info{}, fmt.Errorf("Releases 页面跳转检查失败：HTTP %d（%s）", resp.StatusCode, latestURL)
	}
	loc := resp.Header.Get("Location")
	const marker = "/releases/tag/"
	idx := strings.Index(loc, marker)
	if idx < 0 {
		return Info{}, fmt.Errorf("无法从跳转地址解析版本号：%q", loc)
	}
	tag := strings.TrimSpace(loc[idx+len(marker):])
	if q := strings.IndexAny(tag, "?#/"); q >= 0 {
		tag = tag[:q]
	}
	newer, err := IsNewer(currentVersion, tag)
	if err != nil {
		return Info{}, fmt.Errorf("解析最新版本号失败（%q）：%w", tag, err)
	}
	assetName := expectedAssetName(goos, goarch)
	dlBase := fmt.Sprintf("%s/%s/releases/download/%s", webBase, repo, tag)
	return Info{
		CurrentVersion: currentVersion,
		LatestVersion:  tag,
		ReleaseURL:     fmt.Sprintf("%s/%s/releases/tag/%s", webBase, repo, tag),
		AssetName:      assetName,
		AssetURL:       dlBase + "/" + assetName,
		ChecksumURL:    dlBase + "/SHA256SUMS.txt",
		HasUpdate:      newer,
	}, nil
}

func (c *Client) CheckLatest(ctx context.Context, currentVersion string) (Info, error) {
	repo, apiBase, webBase, goos, goarch, httpClient := c.defaults()
	if _, err := parseSemver(currentVersion); err != nil {
		return Info{CurrentVersion: currentVersion}, err
	}
	apiURL := fmt.Sprintf("%s/repos/%s/releases/latest", apiBase, repo)
	if err := c.validateURL(apiURL); err != nil {
		return Info{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return Info{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "shtech-connect/"+currentVersion)

	resp, err := httpClient.Do(req)
	if err != nil {
		return Info{}, fmt.Errorf("检查更新请求失败（%s）：%w", apiURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		// Shared campus/proxy exit IPs routinely hit GitHub API's 60/hr unauthenticated limit;
		// fall back to the /releases/latest 302 redirect on github.com.
		info, webErr := c.checkLatestViaWebRedirect(ctx, currentVersion, repo, webBase, goos, goarch, httpClient)
		if webErr == nil {
			return info, nil
		}
		return Info{}, fmt.Errorf("检查更新失败：GitHub API 返回 HTTP %d（%s），且网页回退也失败（%v）", resp.StatusCode, apiURL, webErr)
	}
	if resp.StatusCode != http.StatusOK {
		return Info{}, fmt.Errorf("检查更新失败：HTTP %d（%s）", resp.StatusCode, apiURL)
	}

	var rel struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
		Assets  []struct {
			Name               string `json:"name"`
			Size               int64  `json:"size"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		return Info{}, fmt.Errorf("解析 GitHub Release 响应失败（%s）：%w", apiURL, err)
	}
	newer, err := IsNewer(currentVersion, rel.TagName)
	if err != nil {
		return Info{}, fmt.Errorf("解析最新版本号失败（%q）：%w", rel.TagName, err)
	}

	assetName := expectedAssetName(goos, goarch)
	info := Info{
		CurrentVersion: currentVersion,
		LatestVersion:  rel.TagName,
		ReleaseURL:     rel.HTMLURL,
		AssetName:      assetName,
		HasUpdate:      newer,
	}
	for _, a := range rel.Assets {
		if a.Name == assetName {
			info.AssetURL = a.BrowserDownloadURL
			info.AssetSize = a.Size
		} else if a.Name == "SHA256SUMS.txt" {
			info.ChecksumURL = a.BrowserDownloadURL
		}
	}
	if info.HasUpdate {
		if info.AssetURL == "" {
			return info, fmt.Errorf("%w: Release %s 未包含 %s", ErrAssetNotFound, info.LatestVersion, assetName)
		}
		if info.ChecksumURL == "" {
			return info, fmt.Errorf("%w: Release %s 缺少 SHA256SUMS.txt（拒绝无校验更新）", ErrAssetNotFound, info.LatestVersion)
		}
		if err := c.validateURL(info.AssetURL); err != nil {
			return info, err
		}
		if err := c.validateURL(info.ChecksumURL); err != nil {
			return info, err
		}
	}
	return info, nil
}

func (c *Client) downloadBytes(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	if err := c.validateURL(rawURL); err != nil {
		return nil, err
	}
	_, _, _, _, _, httpClient := c.defaults()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "shtech-connect-updater")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载失败（%s）：%w", rawURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载失败：HTTP %d（%s）", resp.StatusCode, rawURL)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("读取下载内容失败（%s）：%w", rawURL, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("下载文件超出大小限制（>%d 字节）：%s", limit, rawURL)
	}
	return data, nil
}

func parseSHA256Sums(raw []byte, targetName string) (string, error) {
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		if filepath.Base(name) == targetName {
			return strings.ToLower(fields[0]), nil
		}
	}
	return "", fmt.Errorf("%w: SHA256SUMS.txt 中未找到 %s", ErrAssetNotFound, targetName)
}

func extractBinary(archive []byte, goos string) ([]byte, error) {
	binName := expectedBinaryName(goos)
	if goos == "windows" {
		zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return nil, fmt.Errorf("解压 zip 失败：%w", err)
		}
		for _, f := range zr.File {
			if f.FileInfo().IsDir() || filepath.Base(f.Name) != binName {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			data, err := io.ReadAll(io.LimitReader(rc, maxBinaryBytes+1))
			_ = rc.Close()
			if err != nil {
				return nil, err
			}
			if int64(len(data)) > maxBinaryBytes {
				return nil, fmt.Errorf("解压后的可执行文件超出限制")
			}
			return data, nil
		}
		return nil, fmt.Errorf("%w: 压缩包中未找到 %s", ErrAssetNotFound, binName)
	}

	gr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("解压 gzip 失败：%w", err)
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("读取 tar 失败：%w", err)
		}
		if hdr.Typeflag != tar.TypeReg || filepath.Base(hdr.Name) != binName {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxBinaryBytes+1))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > maxBinaryBytes {
			return nil, fmt.Errorf("解压后的可执行文件超出限制")
		}
		return data, nil
	}
	return nil, fmt.Errorf("%w: 压缩包中未找到 %s", ErrAssetNotFound, binName)
}

func replaceExecutable(exePath string, newBin []byte, goos string) error {
	dir := filepath.Dir(exePath)
	f, err := os.CreateTemp(dir, ".shtech-update-*.tmp")
	if err != nil {
		return fmt.Errorf("无法在程序目录写入临时文件（%s）：%w", dir, err)
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(newBin); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(0o755); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}

	if goos == "windows" {
		// Windows locks running executables against overwrite, but allows renaming them aside.
		oldPath := exePath + ".old"
		_ = os.Remove(oldPath)
		if _, err := os.Stat(exePath); err == nil {
			if err := os.Rename(exePath, oldPath); err != nil {
				return fmt.Errorf("无法移开当前可执行文件（%s）：%w", exePath, err)
			}
			if err := os.Rename(tmp, exePath); err != nil {
				_ = os.Rename(oldPath, exePath)
				return fmt.Errorf("写入新版本失败（已回滚旧版本）：%w", err)
			}
			cleanup = false
			return nil
		}
	}
	if err := os.Rename(tmp, exePath); err != nil {
		return fmt.Errorf("替换可执行文件失败（%s）：%w", exePath, err)
	}
	cleanup = false
	return nil
}

// CleanupOld removes any leftover ".old" binary left behind by a prior Windows self-update.
func CleanupOld(exePath string) {
	if exePath == "" {
		return
	}
	_ = os.Remove(exePath + ".old")
}

func (c *Client) Apply(ctx context.Context, info Info, exePath string) error {
	_, _, _, goos, _, _ := c.defaults()
	if info.AssetURL == "" || info.ChecksumURL == "" {
		return fmt.Errorf("%w: 更新元数据缺少下载地址或 SHA256SUMS.txt", ErrAssetNotFound)
	}
	sumsRaw, err := c.downloadBytes(ctx, info.ChecksumURL, maxChecksumBytes)
	if err != nil {
		return err
	}
	wantHash, err := parseSHA256Sums(sumsRaw, info.AssetName)
	if err != nil {
		return err
	}
	archiveRaw, err := c.downloadBytes(ctx, info.AssetURL, maxArchiveBytes)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(archiveRaw)
	gotHash := hex.EncodeToString(sum[:])
	if !strings.EqualFold(gotHash, wantHash) {
		return fmt.Errorf("%w: %s 期望 %s，实际 %s", ErrChecksumMismatch, info.AssetName, wantHash, gotHash)
	}
	binData, err := extractBinary(archiveRaw, goos)
	if err != nil {
		return err
	}
	if len(binData) == 0 {
		return errors.New("提取到的可执行文件为空")
	}
	return replaceExecutable(exePath, binData, goos)
}
