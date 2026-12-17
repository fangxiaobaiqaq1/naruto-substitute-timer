package updates

import (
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
	"sort"
	"strings"
	"time"

	"narutotimer/internal/neural"
)

const (
	ModelRepository         = "fangxiaobaiqaq1/naruto-substitute-models"
	ModelRepositoryURL      = "https://github.com/" + ModelRepository
	ModelAPIBase            = "https://api.github.com/repos/" + ModelRepository
	GiteeModelRepository    = "xiaobaiqaq/naruto-substitute-models"
	GiteeModelRepositoryURL = "https://gitee.com/" + GiteeModelRepository
	GiteeModelAPIBase       = "https://gitee.com/api/v5/repos/" + GiteeModelRepository

	ModelDesktopArchiveName = "naruto-models-desktop.tar.gz"
	ModelMobileArchiveName  = "naruto-models-mobile.tar.gz"
	ModelManifestName       = "model-manifest.json"
	MaxModelDownload        = 100 << 20 // 100 MiB hard ceiling
)

// ModelPackageMeta describes one platform archive entry inside model-manifest.json.
type ModelPackageMeta struct {
	File   string `json:"file"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// ModelManifest mirrors model-manifest.json published alongside every model release.
type ModelManifest struct {
	SchemaVersion int                         `json:"schema_version"`
	ModelVersion  string                      `json:"model_version"`
	PublishedAt   string                      `json:"published_at,omitempty"`
	MinAppVersion string                      `json:"min_app_version,omitempty"`
	DesktopFormat string                      `json:"desktop_format,omitempty"`
	MobileFormat  string                      `json:"mobile_format,omitempty"`
	Summary       string                      `json:"summary,omitempty"`
	Packages      map[string]ModelPackageMeta `json:"packages,omitempty"`
}

// ModelRelease represents one independent model version from GitHub or Gitee Releases.
type ModelRelease struct {
	Source         Source        `json:"source,omitempty"`
	ID             int64         `json:"id,omitempty"`
	Tag            string        `json:"tag_name"`
	Name           string        `json:"name"`
	Body           string        `json:"body"`
	Published      time.Time     `json:"published_at"`
	URL            string        `json:"html_url"`
	Draft          bool          `json:"draft"`
	Prerelease     bool          `json:"prerelease"`
	Assets         []Asset       `json:"assets"`
	Manifest       ModelManifest `json:"manifest,omitempty"`
	Resolved       bool          `json:"resolved,omitempty"`
	Compatible     bool          `json:"compatible,omitempty"`
	IncompatReason string        `json:"incompat_reason,omitempty"`
}

func (r ModelRelease) UpdateSource() Source {
	if r.Source.Valid() {
		return r.Source
	}
	return GitHub
}

// ModelFeed holds the latest model release plus all historical model releases (newest first).
type ModelFeed struct {
	Source   Source         `json:"source,omitempty"`
	Latest   ModelRelease   `json:"latest"`
	Releases []ModelRelease `json:"releases"`
	Checked  time.Time      `json:"checked"`
}

// ModelClient fetches and verifies independent model releases from GitHub or Gitee.
type ModelClient struct {
	HTTP   *http.Client
	Base   string
	Source Source
}

func NewModelClientForSource(source Source) *ModelClient {
	if source == Gitee {
		return &ModelClient{
			HTTP:   &http.Client{Timeout: 20 * time.Second},
			Base:   GiteeModelAPIBase,
			Source: Gitee,
		}
	}
	return &ModelClient{
		HTTP:   &http.Client{Timeout: 20 * time.Second},
		Base:   ModelAPIBase,
		Source: GitHub,
	}
}

func (s Source) ModelRepositoryURL() string {
	if s == Gitee {
		return GiteeModelRepositoryURL
	}
	return ModelRepositoryURL
}

func (c *ModelClient) getJSON(ctx context.Context, path string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", c.Base+path, nil)
	if err != nil {
		return err
	}
	if c.Source != Gitee {
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	}
	req.Header.Set("User-Agent", "Naruto-Substitute-Timer")
	name := "GitHub"
	if c.Source == Gitee {
		name = "Gitee"
	}
	client := *c.HTTP
	client.CheckRedirect = metadataRedirect(c.Base)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("无法连接 %s 模型仓库，请检查网络后重试: %w", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 403 || resp.StatusCode == 429 {
		return fmt.Errorf("%s 模型接口请求限流，请稍后重试", name)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s 模型接口返回 HTTP %d", name, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if err != nil {
		return err
	}
	if len(data) > 2<<20 {
		return errors.New("模型更新信息超过大小限制")
	}
	return json.Unmarshal(data, dst)
}

func (c *ModelClient) fetchSmallAsset(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	if err := c.validateAssetURL(rawURL); err != nil {
		return nil, err
	}
	client := *c.HTTP
	client.CheckRedirect = assetRedirect(c.Source)
	req, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Naruto-Substitute-Timer")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("模型元数据下载返回 HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, errors.New("模型元数据文件超过大小限制")
	}
	return data, nil
}

func (c *ModelClient) validateAssetURL(rawURL string) error {
	// Allow local httptest servers ONLY when Base is overridden in tests (never on production bases).
	if c.Base != ModelAPIBase && c.Base != GiteeModelAPIBase {
		u, err1 := url.Parse(rawURL)
		bu, err2 := url.Parse(c.Base)
		if err1 == nil && err2 == nil && u.Scheme == "https" && u.User == nil && strings.EqualFold(u.Host, bu.Host) {
			return nil
		}
	}
	u, ok := trustedURL(rawURL)
	if !ok {
		return errors.New("模型附件地址不安全")
	}
	if c.Source == Gitee {
		if u.Host != "gitee.com" && u.Host != "foruda.gitee.com" {
			return errors.New("Gitee 模型附件域名不匹配")
		}
		if u.Host == "gitee.com" && !strings.HasPrefix(u.Path, "/api/v5/repos/"+GiteeModelRepository+"/releases/") &&
			!strings.HasPrefix(u.Path, "/"+GiteeModelRepository+"/releases/") {
			return errors.New("Gitee 模型附件路径不属于官方模型仓库")
		}
		return nil
	}
	if u.Host != "github.com" {
		return errors.New("GitHub 模型附件域名不匹配")
	}
	if !strings.HasPrefix(u.Path, "/"+ModelRepository+"/releases/download/") {
		return errors.New("GitHub 模型附件路径不属于官方模型仓库")
	}
	return nil
}

func validModelRelease(r ModelRelease) bool {
	if !neural.IsValidModelVersion(r.Tag) || r.Draft || r.Prerelease || r.Published.IsZero() {
		return false
	}
	u, err := url.Parse(r.URL)
	if err != nil || u.Scheme != "https" {
		return false
	}
	if r.UpdateSource() == Gitee {
		return u.Host == "gitee.com" && u.Path == "/"+GiteeModelRepository+"/releases/tag/"+r.Tag
	}
	return u.Host == "github.com" && strings.HasPrefix(u.Path, "/"+ModelRepository+"/releases/tag/")
}

func giteeModelDownloadURL(base string, releaseID, assetID int64) string {
	if releaseID <= 0 || assetID <= 0 {
		return ""
	}
	return fmt.Sprintf("%s/releases/%d/attach_files/%d/download", strings.TrimRight(base, "/"), releaseID, assetID)
}

// Check fetches all available model releases (latest + full historical archive) from the chosen source.
func (c *ModelClient) Check(ctx context.Context, currentAppVersion string) (ModelFeed, error) {
	var feed ModelFeed
	feed.Source = c.Source
	if c.Source == Gitee {
		var raw []giteeRelease
		if err := c.getJSON(ctx, "/releases?per_page=100&direction=desc", &raw); err != nil {
			return feed, err
		}
		for _, item := range raw {
			r := ModelRelease{
				Source:     Gitee,
				ID:         item.ID,
				Tag:        item.Tag,
				Name:       item.Name,
				Body:       item.Body,
				Published:  item.Created,
				Draft:      item.Draft,
				Prerelease: item.Prerelease,
				URL:        GiteeModelRepositoryURL + "/releases/tag/" + item.Tag,
			}
			if !validModelRelease(r) {
				continue
			}
			feed.Releases = append(feed.Releases, r)
		}
	} else {
		var raw []ModelRelease
		if err := c.getJSON(ctx, "/releases?per_page=100", &raw); err != nil {
			return feed, err
		}
		for _, item := range raw {
			item.Source = GitHub
			if !validModelRelease(item) {
				continue
			}
			feed.Releases = append(feed.Releases, item)
		}
	}
	if len(feed.Releases) == 0 {
		return feed, errors.New("当前更新源尚无可用的模型发行版")
	}
	sort.SliceStable(feed.Releases, func(i, j int) bool {
		cmp, _ := neural.CompareModelVersion(feed.Releases[i].Tag, feed.Releases[j].Tag)
		if cmp != 0 {
			return cmp > 0
		}
		return feed.Releases[i].Published.After(feed.Releases[j].Published)
	})

	// Eagerly resolve Latest so compatibility and checksum metadata are ready immediately;
	// historical releases are resolved on demand when selected to stay gentle on Gitee API quotas.
	resolvedLatest, err := c.ResolveRelease(ctx, feed.Releases[0], currentAppVersion)
	if err == nil {
		feed.Releases[0] = resolvedLatest
	}
	feed.Latest = feed.Releases[0]
	feed.Checked = time.Now()
	return feed, nil
}

// ResolveRelease fetches attachments (on Gitee), SHA256SUMS.txt, and model-manifest.json
// for a specific model release (latest OR any historical version) and checks compatibility.
func (c *ModelClient) ResolveRelease(ctx context.Context, r ModelRelease, currentAppVersion string) (ModelRelease, error) {
	if r.Source == "" {
		r.Source = c.Source
	}
	if c.Source == Gitee {
		if r.ID <= 0 {
			return r, errors.New("Gitee 模型版本 ID 无效")
		}
		var atts []Asset
		if err := c.getJSON(ctx, fmt.Sprintf("/releases/%d/attach_files?per_page=100", r.ID), &atts); err != nil {
			return r, err
		}
		var normalized []Asset
		for _, a := range atts {
			if a.ID <= 0 || a.Name == "" {
				continue
			}
			a.URL = giteeModelDownloadURL(c.Base, r.ID, a.ID)
			a.State = "uploaded"
			normalized = append(normalized, a)
		}
		r.Assets = normalized
	}

	sumsAsset, hasSums := findNamedAsset(r.Assets, "SHA256SUMS.txt")
	if !hasSums {
		return r, errors.New("模型版本缺少 SHA256SUMS.txt 校验清单")
	}
	sumsRaw, err := c.fetchSmallAsset(ctx, sumsAsset.URL, 64<<10)
	if err != nil {
		return r, fmt.Errorf("下载模型校验清单失败: %w", err)
	}
	sumsMap, err := parseSHA256Sums(sumsRaw)
	if err != nil {
		return r, err
	}

	// Verify and attach SHA-256 digests onto desktop/manifest assets.
	for i := range r.Assets {
		if h, ok := sumsMap[r.Assets[i].Name]; ok {
			if r.Assets[i].Digest != "" {
				if existing, derr := assetHash(r.Assets[i]); derr == nil && existing != h {
					return r, fmt.Errorf("模型附件 %s 的 GitHub digest 与 SHA256SUMS.txt 不一致", r.Assets[i].Name)
				}
			}
			r.Assets[i].Digest = "sha256:" + h
		}
	}

	manifestAsset, hasManifest := findNamedAsset(r.Assets, ModelManifestName)
	if !hasManifest {
		return r, errors.New("模型版本缺少 model-manifest.json")
	}
	manifestHash, err := assetHash(manifestAsset)
	if err != nil {
		return r, errors.New("校验清单缺少 model-manifest.json 的 SHA-256")
	}
	manifestRaw, err := c.fetchSmallAsset(ctx, manifestAsset.URL, 256<<10)
	if err != nil {
		return r, fmt.Errorf("下载模型清单失败: %w", err)
	}
	gotManifestHash := sha256Hex(manifestRaw)
	if gotManifestHash != manifestHash {
		return r, errors.New("model-manifest.json SHA-256 校验失败")
	}
	var m ModelManifest
	if err := json.Unmarshal(manifestRaw, &m); err != nil {
		return r, fmt.Errorf("解析 model-manifest.json 失败: %w", err)
	}
	if m.ModelVersion != r.Tag {
		return r, fmt.Errorf("模型清单版本(%s)与发布标签(%s)不符", m.ModelVersion, r.Tag)
	}
	r.Manifest = m
	r.Resolved = true
	r.Compatible, r.IncompatReason = CheckDesktopModelCompatibility(m, currentAppVersion)
	return r, nil
}

// CheckDesktopModelCompatibility checks whether a model manifest can safely run on currentAppVersion.
func CheckDesktopModelCompatibility(m ModelManifest, currentAppVersion string) (bool, string) {
	if m.SchemaVersion != 1 {
		return false, fmt.Sprintf("模型清单协议版本（v%d）高于当前程序支持范围，请先更新软件", m.SchemaVersion)
	}
	if m.DesktopFormat != "" && m.DesktopFormat != "onnx-v1" {
		return false, fmt.Sprintf("模型格式（%s）与当前桌面端不兼容，请先更新软件", m.DesktopFormat)
	}
	if m.MinAppVersion != "" && IsReleaseVersion(currentAppVersion) {
		cmp, err := Compare(currentAppVersion, m.MinAppVersion)
		if err == nil && cmp < 0 {
			return false, fmt.Sprintf("该模型版本需要软件 v%s 及以上（当前 %s），请先更新软件或选择其他历史模型版本",
				strings.TrimPrefix(m.MinAppVersion, "v"), currentAppVersion)
		}
	}
	return true, ""
}

// DownloadDesktopArchive downloads and strictly verifies naruto-models-desktop.tar.gz for release r.
func (c *ModelClient) DownloadDesktopArchive(ctx context.Context, r ModelRelease, currentAppVersion string, progress func(done, total int64)) ([]byte, ModelManifest, error) {
	if !r.Resolved {
		resolved, err := c.ResolveRelease(ctx, r, currentAppVersion)
		if err != nil {
			return nil, ModelManifest{}, err
		}
		r = resolved
	}
	if !r.Compatible {
		reason := r.IncompatReason
		if reason == "" {
			reason = "该模型版本与当前软件不兼容"
		}
		return nil, r.Manifest, errors.New(reason)
	}
	asset, ok := findNamedAsset(r.Assets, ModelDesktopArchiveName)
	if !ok {
		return nil, r.Manifest, errors.New("该模型版本缺少桌面端模型包 naruto-models-desktop.tar.gz")
	}
	expectedHash, err := assetHash(asset)
	if err != nil {
		return nil, r.Manifest, errors.New("桌面端模型包缺少 SHA-256 校验值")
	}
	if pkg, ok := r.Manifest.Packages["desktop"]; ok {
		if pkg.SHA256 != "" && strings.ToLower(pkg.SHA256) != expectedHash {
			return nil, r.Manifest, errors.New("模型清单中的桌面端 SHA-256 与校验文件不一致")
		}
		if pkg.Size > 0 && asset.Size > 0 && pkg.Size != asset.Size {
			return nil, r.Manifest, errors.New("模型清单中的桌面端大小与附件大小不一致")
		}
	}
	if asset.Size > MaxModelDownload {
		return nil, r.Manifest, errors.New("模型包超过最大允许体积（100 MB）")
	}
	if err := c.validateAssetURL(asset.URL); err != nil {
		return nil, r.Manifest, err
	}

	client := *c.HTTP
	client.Timeout = 10 * time.Minute
	client.CheckRedirect = assetRedirect(c.Source)
	req, err := http.NewRequestWithContext(ctx, "GET", asset.URL, nil)
	if err != nil {
		return nil, r.Manifest, err
	}
	req.Header.Set("User-Agent", "Naruto-Substitute-Timer")
	resp, err := client.Do(req)
	if err != nil {
		return nil, r.Manifest, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, r.Manifest, fmt.Errorf("模型包下载返回 HTTP %d", resp.StatusCode)
	}

	total := asset.Size
	if total <= 0 && resp.ContentLength > 0 {
		total = resp.ContentLength
	}
	if total > MaxModelDownload {
		return nil, r.Manifest, errors.New("模型包响应体积超过最大限制")
	}

	var out []byte
	if total > 0 {
		out = make([]byte, 0, total)
	}
	h := sha256.New()
	buf := make([]byte, 64<<10)
	var done int64
	lastReport := time.Time{}
	for {
		if err := ctx.Err(); err != nil {
			return nil, r.Manifest, err
		}
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			done += int64(n)
			if done > MaxModelDownload {
				return nil, r.Manifest, errors.New("模型包下载超过 100 MB 安全上限")
			}
			out = append(out, buf[:n]...)
			h.Write(buf[:n])
			if progress != nil && total > 0 && (time.Since(lastReport) >= 100*time.Millisecond || done >= total) {
				lastReport = time.Now()
				progress(done, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, r.Manifest, rerr
		}
	}
	if asset.Size > 0 && done != asset.Size {
		return nil, r.Manifest, fmt.Errorf("模型包大小不符（收到 %d B，预期 %d B）", done, asset.Size)
	}
	if pkg, ok := r.Manifest.Packages["desktop"]; ok && pkg.Size > 0 && done != pkg.Size {
		return nil, r.Manifest, fmt.Errorf("模型包大小与清单不符（收到 %d B，预期 %d B）", done, pkg.Size)
	}
	gotHash := hex.EncodeToString(h.Sum(nil))
	if gotHash != expectedHash {
		return nil, r.Manifest, errors.New("模型包 SHA-256 校验失败，已拒绝应用")
	}
	return out, r.Manifest, nil
}

func findNamedAsset(assets []Asset, name string) (Asset, bool) {
	for _, a := range assets {
		if a.Name == name {
			return a, true
		}
	}
	return Asset{}, false
}

func parseSHA256Sums(b []byte) (map[string]string, error) {
	out := make(map[string]string)
	for _, line := range strings.Split(strings.TrimPrefix(string(b), "\ufeff"), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		digest := strings.ToLower(fields[0])
		name := strings.TrimPrefix(fields[1], "*")
		if len(digest) != 64 {
			return nil, errors.New("模型 SHA256SUMS.txt 格式无效")
		}
		if _, err := hex.DecodeString(digest); err != nil {
			return nil, errors.New("模型 SHA256SUMS.txt 含非法十六进制摘要")
		}
		if prev, exists := out[name]; exists && prev != digest {
			return nil, fmt.Errorf("模型 SHA256SUMS.txt 存在冲突摘要: %s", name)
		}
		out[name] = digest
	}
	if len(out) == 0 {
		return nil, errors.New("模型 SHA256SUMS.txt 为空")
	}
	return out, nil
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func modelFeedCachePath(source Source) string {
	d := Directory()
	if d == "" {
		return ""
	}
	if !source.Valid() {
		source = GitHub
	}
	return filepath.Join(d, "models-feed-"+string(source)+".json")
}

// SaveModelFeedForSource persists the fetched model feed locally so historical notes remain viewable offline.
func SaveModelFeedForSource(source Source, f ModelFeed) error {
	p := modelFeedCachePath(source)
	if p == "" {
		return errors.New("无法获取模型更新缓存目录")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".models-feed-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, p)
}

// CachedModelFeedForSource loads the previously saved model feed for source.
func CachedModelFeedForSource(source Source) (ModelFeed, error) {
	p := modelFeedCachePath(source)
	if p == "" {
		return ModelFeed{}, errors.New("无法获取模型更新缓存目录")
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return ModelFeed{}, err
	}
	var f ModelFeed
	if err := json.Unmarshal(raw, &f); err != nil {
		return ModelFeed{}, err
	}
	if len(f.Releases) == 0 {
		return ModelFeed{}, errors.New("模型更新缓存为空")
	}
	return f, nil
}
