package harness

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestReleases(t *testing.T) {
	published := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{name}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("name") != "@scope/adapter" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{
			"dist-tags": {"latest": "1.10.0", "next": "2.0.0"},
			"versions": {"1.9.0": {}, "1.10.0": {"deprecated": false}, "1.9.1": {"deprecated": "broken"}, "2.0.0": {}, "1.10.0-preview.1": {}, "1.8.0": {}},
			"time": {"created": "2026-01-01T00:00:00Z", "1.9.0": "2026-12-20T08:00:00.000Z", "1.10.0": "2026-12-20T08:00:00.000Z",
				"1.9.1": "2026-12-20T08:00:00.000Z", "2.0.0": "2026-12-20T08:00:00.000Z", "1.10.0-preview.1": "2026-12-20T08:00:00.000Z"}
		}`))
	})
	mux.HandleFunc("GET /repos/owner/tool/releases", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[
			{"tag_name": "cli-rs-v9.0.0", "published_at": "2026-12-20T08:00:00Z", "assets": [{"name": "tool-linux-x64.tar.gz", "digest": "sha256:aa", "browser_download_url": "https://example.com/other"}]},
			{"tag_name": "v3.0.0", "prerelease": true, "published_at": "2026-12-20T08:00:00Z", "assets": [{"name": "tool-linux-x64.tar.gz", "digest": "sha256:aa"}]},
			{"tag_name": "v2.0.2", "draft": true, "published_at": null, "assets": []},
			{"tag_name": "v2.0.1", "published_at": "2026-12-20T08:00:00Z", "assets": [{"name": "tool-linux-x64.tar.gz", "digest": null}]},
			{"tag_name": "1.9.0", "published_at": "2026-12-20T08:00:00Z", "assets": [{"name": "tool-linux-x64.tar.gz", "digest": "sha256:dd", "browser_download_url": "https://example.com/untagged"}]},
			{"tag_name": "v2.0.0", "published_at": "2026-12-20T08:00:00Z", "assets": [
				{"name": "tool-linux-arm64.tar.gz", "digest": "sha256:bb", "browser_download_url": "https://example.com/arm64"},
				{"name": "tool-linux-x64.tar.gz", "digest": "sha256:cc", "browser_download_url": "https://example.com/x64"}]}
		]`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	source := registries{client: server.Client(), npm: server.URL, github: server.URL}

	got, err := source.Releases(t.Context(), Origin{Type: sourceNPM, Package: "@scope/adapter"}, "amd64")
	if want := []Release{{Version: "1.10.0", Published: published}, {Version: "1.9.0", Published: published}}; err != nil || !slices.Equal(got, want) {
		t.Errorf("npm releases = %+v, %v; want %+v", got, err, want)
	}
	got, err = source.Releases(t.Context(), Origin{Type: sourceGitHub, Repository: "owner/tool", Asset: "tool-linux-{arch}.tar.gz"}, "amd64")
	if want := []Release{{Version: "2.0.0", Published: published, URL: "https://example.com/x64", SHA256: "cc"}, {Version: "1.9.0", Published: published, URL: "https://example.com/untagged", SHA256: "dd"}}; err != nil || !slices.Equal(got, want) {
		t.Errorf("GitHub releases = %+v, %v; want %+v", got, err, want)
	}
	if _, err := source.Releases(t.Context(), Origin{Type: sourceNPM, Package: "missing"}, "amd64"); err == nil {
		t.Error("listed the versions of a missing package")
	}
}
