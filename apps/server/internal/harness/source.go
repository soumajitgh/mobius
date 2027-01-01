package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	sourceTimeout = 30 * time.Second
	// maxSourceBytes bounds a version list. The largest is about 2 MB today.
	maxSourceBytes = 32 << 20
)

// Release is one published stable version of a harness.
type Release struct {
	Version   string
	Published time.Time
	// URL and SHA256 locate and verify the archive of a GitHub release. npm
	// finds and verifies its packages itself.
	URL, SHA256 string
}

// Source lists the stable versions of a harness, newest first.
type Source interface {
	Releases(ctx context.Context, origin Origin, arch string) ([]Release, error)
}

// registries reads versions from npm and GitHub.
type registries struct {
	client      *http.Client
	npm, github string
}

func newRegistries() registries {
	return registries{client: &http.Client{Timeout: sourceTimeout}, npm: "https://registry.npmjs.org", github: "https://api.github.com"}
}

func (r registries) Releases(ctx context.Context, origin Origin, arch string) ([]Release, error) {
	var out []Release
	var err error
	if origin.Type == sourceNPM {
		out, err = r.npmReleases(ctx, origin.Package)
	} else {
		out, err = r.githubReleases(ctx, origin.Repository, strings.ReplaceAll(origin.Asset, "{arch}", nodeArch(arch)))
	}
	slices.SortFunc(out, func(a, b Release) int {
		if newer(a.Version, b.Version) {
			return -1
		}
		return 1
	})
	return out, err
}

// npmReleases lists the versions up to the package's latest tag, so a version
// its authors withdrew or have not promoted is not installed.
func (r registries) npmReleases(ctx context.Context, name string) ([]Release, error) {
	var doc struct {
		Tags     map[string]string `json:"dist-tags"`
		Versions map[string]struct {
			// Deprecated is a message, or false in some old packages.
			Deprecated any `json:"deprecated"`
		} `json:"versions"`
		Time map[string]time.Time `json:"time"`
	}
	if err := r.get(ctx, r.npm+"/"+url.PathEscape(name), &doc); err != nil {
		return nil, err
	}
	latest := doc.Tags["latest"]
	var out []Release
	for version, meta := range doc.Versions {
		deprecated := meta.Deprecated != nil && meta.Deprecated != false && meta.Deprecated != ""
		if published := doc.Time[version]; stable(version) && !deprecated && !published.IsZero() && !newer(version, latest) {
			out = append(out, Release{Version: version, Published: published})
		}
	}
	return out, nil
}

func (r registries) githubReleases(ctx context.Context, repository, asset string) ([]Release, error) {
	var docs []struct {
		Tag         string    `json:"tag_name"`
		Draft       bool      `json:"draft"`
		Prerelease  bool      `json:"prerelease"`
		PublishedAt time.Time `json:"published_at"`
		Assets      []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := r.get(ctx, r.github+"/repos/"+repository+"/releases?per_page=100", &docs); err != nil {
		return nil, err
	}
	var out []Release
	for _, doc := range docs {
		// Projects tag a release with or without the "v".
		version := strings.TrimPrefix(doc.Tag, "v")
		if doc.Draft || doc.Prerelease || doc.PublishedAt.IsZero() || !stable(version) {
			continue
		}
		for _, a := range doc.Assets {
			// Without a digest the download cannot be verified.
			if digest, ok := strings.CutPrefix(a.Digest, "sha256:"); a.Name == asset && ok {
				out = append(out, Release{Version: version, Published: doc.PublishedAt, URL: a.URL, SHA256: digest})
			}
		}
	}
	return out, nil
}

func (r registries) get(ctx context.Context, address string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := r.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxSourceBytes)).Decode(into); err != nil {
		return fmt.Errorf("read versions from %s: %w", req.URL.Host, err)
	}
	return nil
}

// nodeArch converts a Go architecture name to the one Node projects use in
// their file names.
func nodeArch(arch string) string {
	if arch == "amd64" {
		return "x64"
	}
	return arch
}
