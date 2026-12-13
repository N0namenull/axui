// Package update coordinates stable release checks and supervised managed updates.
package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

const (
	latestReleaseURL = "https://api.github.com/repos/ordo-systems/keen-proxy/releases/latest"
	releaseTagURL    = "https://api.github.com/repos/ordo-systems/keen-proxy/releases/tags/"
)

var stable = regexp.MustCompile(`^v(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

func newer(candidate, current string) bool {
	if !stable.MatchString(candidate) || !stable.MatchString(current) {
		return false
	}
	parts := strings.Split(candidate, ".")
	for i, old := range strings.Split(current, ".") {
		if len(parts[i]) != len(old) {
			return len(parts[i]) > len(old)
		}
		if parts[i] != old {
			return parts[i] > old
		}
	}
	return false
}

// releaseReady verifies the sole supported build variant payload. Full and
// Lite releases were retired; their differently named assets are never offered.
func releaseReady(tag string, names []string, arch, platform string) bool {
	if !stable.MatchString(tag) {
		return false
	}
	binary := "keenproxy-micro-linux-" + arch
	if !slices.Contains(names, binary) || !slices.Contains(names, "SHA256SUMS") {
		return false
	}
	switch platform {
	case "", "entware":
		return slices.Contains(names, "S99keenproxy") && slices.Contains(names, "install.sh")
	case "openwrt":
		return slices.Contains(names, "keenproxy.openwrt")
	default:
		return false
	}
}

// fetchLatest accepts only complete, stable releases from the official repository.
func fetchLatest(ctx context.Context, client *http.Client, arch, platform string) (string, error) {
	return fetchRelease(ctx, client, latestReleaseURL, arch, platform)
}

func fetchTagged(ctx context.Context, client *http.Client, tag, arch, platform string) (string, error) {
	if !stable.MatchString(tag) {
		return "", fmt.Errorf("invalid release tag")
	}
	return fetchRelease(ctx, client, releaseTagURL+tag, arch, platform)
}

func fetchRelease(ctx context.Context, client *http.Client, releaseURL, arch, platform string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releaseURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("release check returned HTTP %d", resp.StatusCode)
	}
	return decodeRelease(resp.Body, arch, platform)
}

func decodeRelease(body io.Reader, arch, platform string) (string, error) {
	var release struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name  string `json:"name"`
			State string `json:"state"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(body, 1<<20)).Decode(&release); err != nil {
		return "", err
	}
	names := make([]string, 0, len(release.Assets))
	for _, asset := range release.Assets {
		if asset.State == "uploaded" {
			names = append(names, asset.Name)
		}
	}
	if release.Draft || release.Prerelease || !releaseReady(release.Tag, names, arch, platform) {
		return "", fmt.Errorf("latest stable release does not have the required assets")
	}
	return release.Tag, nil
}
