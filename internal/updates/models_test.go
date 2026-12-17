package updates

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"narutotimer/internal/neural"
)

func makeDummyDesktopTarGz(t *testing.T, modelVer string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	files := map[string][]byte{
		"model-manifest.json":                   []byte(`{"schema_version":1,"model_version":"` + modelVer + `","desktop_format":"onnx-v1","min_app_version":"0.4.0"}`),
		"m0_scene/hud_scene_int8.onnx":          []byte("m0-bytes"),
		"m0_scene/hud_scene_classes.json":       []byte("{}"),
		"m1_beads/hud_beads_int8.onnx":          []byte("m1-bytes"),
		"m3_avatar/avatar_emb_int8.onnx":        []byte("m3-bytes"),
		"m3_avatar/avatar_gallery_128d.bin":     []byte("gal-bin"),
		"m3_avatar/avatar_gallery_128d.json":    []byte(`{"dim":128,"count":1,"classes":[]}`),
	}
	for name, data := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestModelVersionParsingAndComparison(t *testing.T) {
	if !neural.IsValidModelVersion("m2026.12.18") || !neural.IsValidModelVersion("m2026.12.18.2") {
		t.Fatal("expected valid date-based model versions")
	}
	for _, bad := range []string{"v0.4.0", "2026.12.18", "m2026.13.01", "m2026.12.18.0", "m2026.1.1"} {
		if neural.IsValidModelVersion(bad) {
			t.Fatalf("expected invalid model version %q", bad)
		}
	}
	cases := [][3]any{
		{"m2026.12.20", "m2026.12.18", 1},
		{"m2026.12.18.2", "m2026.12.18", 1},
		{"m2026.12.18.2", "m2026.12.18.1", 1},
		{"m2026.12.18", "m2026.12.18", 0},
		{"m2026.12.17", "m2026.12.18", -1},
	}
	for _, tc := range cases {
		got, err := neural.CompareModelVersion(tc[0].(string), tc[1].(string))
		if err != nil || got != tc[2].(int) {
			t.Fatalf("CompareModelVersion(%s,%s)=%d,%v want %d", tc[0], tc[1], got, err, tc[2])
		}
	}
}

func TestModelStoreInstallActivateAndPreserveHistory(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmp)

	v1 := makeDummyDesktopTarGz(t, "m2026.12.18")
	v2 := makeDummyDesktopTarGz(t, "m2026.12.20")

	if _, err := neural.InstallModelArchive("m2026.12.18", v1); err != nil {
		t.Fatalf("install v1: %v", err)
	}
	if _, err := neural.InstallModelArchive("m2026.12.20", v2); err != nil {
		t.Fatalf("install v2: %v", err)
	}
	if err := neural.ActivateModelVersion("m2026.12.20"); err != nil {
		t.Fatalf("activate v2: %v", err)
	}
	ver, isBuiltin := neural.ActiveModelVersion()
	if ver != "m2026.12.20" || isBuiltin {
		t.Fatalf("expected active m2026.12.20 non-builtin, got %q builtin=%v", ver, isBuiltin)
	}
	installed := neural.InstalledModelVersions()
	if len(installed) != 2 || installed[0].Version != "m2026.12.20" || installed[1].Version != "m2026.12.18" {
		t.Fatalf("expected both historical versions preserved newest-first, got %+v", installed)
	}

	// Roll back to historical version m2026.12.18
	if err := neural.ActivateModelVersion("m2026.12.18"); err != nil {
		t.Fatalf("rollback v1: %v", err)
	}
	if ver, isBuiltin = neural.ActiveModelVersion(); ver != "m2026.12.18" || isBuiltin {
		t.Fatalf("expected rollback m2026.12.18, got %q builtin=%v", ver, isBuiltin)
	}

	// Restore built-in baseline
	if err := neural.ActivateModelVersion(neural.BuiltinModelLabel); err != nil {
		t.Fatalf("restore builtin: %v", err)
	}
	if ver, isBuiltin = neural.ActiveModelVersion(); ver != neural.BuiltinModelVersion || !isBuiltin {
		t.Fatalf("expected builtin restored, got %q builtin=%v", ver, isBuiltin)
	}
}

func TestModelClientCheckCompatibilityAndDigestVerification(t *testing.T) {
	tar20 := makeDummyDesktopTarGz(t, "m2026.12.20")
	tar18 := makeDummyDesktopTarGz(t, "m2026.12.18")
	h20 := sha256.Sum256(tar20)
	h18 := sha256.Sum256(tar18)

	manifest20, _ := json.Marshal(ModelManifest{
		SchemaVersion: 1,
		ModelVersion:  "m2026.12.20",
		MinAppVersion: "0.4.0",
		DesktopFormat: "onnx-v1",
		MobileFormat:  "ntm1",
		Packages: map[string]ModelPackageMeta{
			"desktop": {File: ModelDesktopArchiveName, Size: int64(len(tar20)), SHA256: hex.EncodeToString(h20[:])},
		},
	})
	mh20 := sha256.Sum256(manifest20)
	sums20 := hex.EncodeToString(mh20[:]) + "  model-manifest.json\n" +
		hex.EncodeToString(h20[:]) + "  naruto-models-desktop.tar.gz\n"

	manifest18, _ := json.Marshal(ModelManifest{
		SchemaVersion: 1,
		ModelVersion:  "m2026.12.18",
		MinAppVersion: "0.9.0", // intentionally incompatible with v0.4.0 to test compatibility gate
		DesktopFormat: "onnx-v1",
		Packages: map[string]ModelPackageMeta{
			"desktop": {File: ModelDesktopArchiveName, Size: int64(len(tar18)), SHA256: hex.EncodeToString(h18[:])},
		},
	})
	mh18 := sha256.Sum256(manifest18)
	sums18 := hex.EncodeToString(mh18[:]) + "  model-manifest.json\n" +
		hex.EncodeToString(h18[:]) + "  naruto-models-desktop.tar.gz\n"

	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			_ = json.NewEncoder(w).Encode([]ModelRelease{
				{
					Tag:       "m2026.12.18",
					Name:      "AI 模型包 m2026.12.18",
					Body:      "historical",
					Published: time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
					URL:       ModelRepositoryURL + "/releases/tag/m2026.12.18",
					Assets: []Asset{
						{Name: ModelManifestName, URL: srv.URL + "/dl/18/manifest", Size: int64(len(manifest18)), State: "uploaded"},
						{Name: "SHA256SUMS.txt", URL: srv.URL + "/dl/18/sums", Size: int64(len(sums18)), State: "uploaded"},
						{Name: ModelDesktopArchiveName, URL: srv.URL + "/dl/18/desktop", Size: int64(len(tar18)), State: "uploaded"},
					},
				},
				{
					Tag:       "m2026.12.20",
					Name:      "AI 模型包 m2026.12.20",
					Body:      "latest",
					Published: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC),
					URL:       ModelRepositoryURL + "/releases/tag/m2026.12.20",
					Assets: []Asset{
						{Name: ModelManifestName, URL: srv.URL + "/dl/20/manifest", Size: int64(len(manifest20)), State: "uploaded"},
						{Name: "SHA256SUMS.txt", URL: srv.URL + "/dl/20/sums", Size: int64(len(sums20)), State: "uploaded"},
						{Name: ModelDesktopArchiveName, URL: srv.URL + "/dl/20/desktop", Size: int64(len(tar20)), Digest: "sha256:" + hex.EncodeToString(h20[:]), State: "uploaded"},
					},
				},
			})
		case "/dl/20/manifest":
			_, _ = w.Write(manifest20)
		case "/dl/20/sums":
			_, _ = w.Write([]byte(sums20))
		case "/dl/20/desktop":
			_, _ = w.Write(tar20)
		case "/dl/18/manifest":
			_, _ = w.Write(manifest18)
		case "/dl/18/sums":
			_, _ = w.Write([]byte(sums18))
		case "/dl/18/desktop":
			_, _ = w.Write(tar18)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &ModelClient{HTTP: srv.Client(), Base: srv.URL, Source: GitHub}
	feed, err := c.Check(context.Background(), "v0.4.0")
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if len(feed.Releases) != 2 || feed.Latest.Tag != "m2026.12.20" || !feed.Latest.Compatible {
		t.Fatalf("unexpected feed: %+v", feed)
	}

	raw, manifest, err := c.DownloadDesktopArchive(context.Background(), feed.Latest, "v0.4.0", nil)
	if err != nil {
		t.Fatalf("DownloadDesktopArchive latest failed: %v", err)
	}
	if !bytes.Equal(raw, tar20) || manifest.ModelVersion != "m2026.12.20" {
		t.Fatal("downloaded payload or manifest mismatch")
	}

	// Historical release requiring v0.9.0 must be cleanly rejected on v0.4.0.
	_, _, err = c.DownloadDesktopArchive(context.Background(), feed.Releases[1], "v0.4.0", nil)
	if err == nil || !strings.Contains(err.Error(), "0.9.0") {
		t.Fatalf("expected min_app_version incompatibility error, got %v", err)
	}
}

func TestLiveGitHubModelFeedIfRequested(t *testing.T) {
	if os.Getenv("NARUTO_LIVE_MODEL_CHECK") != "1" {
		t.Skip("set NARUTO_LIVE_MODEL_CHECK=1 to run live GitHub model release E2E test")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c := NewModelClientForSource(GitHub)
	feed, err := c.Check(ctx, "v0.4.0")
	if err != nil {
		t.Fatalf("live GitHub model Check failed: %v", err)
	}
	if len(feed.Releases) == 0 || !feed.Latest.Compatible {
		t.Fatalf("unexpected live GitHub model feed: %+v", feed.Latest)
	}
	raw, manifest, err := c.DownloadDesktopArchive(ctx, feed.Latest, "v0.4.0", nil)
	if err != nil {
		t.Fatalf("live GitHub model DownloadDesktopArchive failed: %v", err)
	}
	dir, err := neural.InstallModelArchive(feed.Latest.Tag, raw)
	if err != nil {
		t.Fatalf("InstallModelArchive failed: %v", err)
	}
	if err := neural.ActivateModelVersion(feed.Latest.Tag); err != nil {
		t.Fatalf("ActivateModelVersion failed: %v", err)
	}
	ver, isB := neural.ActiveModelVersion()
	if ver != feed.Latest.Tag || isB {
		t.Fatalf("expected active %s non-builtin, got %s builtin=%v", feed.Latest.Tag, ver, isB)
	}
	t.Logf("LIVE GITHUB E2E PASS: tag=%s format=%s bytes=%d dir=%s", ver, manifest.DesktopFormat, len(raw), dir)
}
