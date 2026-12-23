package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	DefaultGitHubRepo           = "Bexx1107/Unjess-Go"
	DefaultGitHubReleasesAPIURL = "https://api.github.com/repos/Bexx1107/Unjess-Go/releases?per_page=30"
	releasesCacheTTL            = 10 * time.Minute
)

var (
	releasesMu           sync.Mutex
	releasesAPIOverride  string
	cachedReleases       []ReleaseInfo
	cachedReleasesKey    string
	cachedReleasesExpiry time.Time
)

// ReleaseAsset describes a single downloadable asset attached to a GitHub Release.
type ReleaseAsset struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256,omitempty"`
	ContentType string `json:"content_type,omitempty"`
}

// ReleaseInfo summarizes a published Unjess release and its compatibility with the current platform.
type ReleaseInfo struct {
	Tag                  string         `json:"tag"`
	Version              string         `json:"version"`
	Name                 string         `json:"name"`
	PublishedAt          string         `json:"published_at"`
	Body                 string         `json:"body,omitempty"`
	IsCurrent            bool           `json:"is_current"`
	HasLocalBackup       bool           `json:"has_local_backup"`
	Compatible           bool           `json:"compatible"`
	IncompatibleReason   string         `json:"incompatible_reason,omitempty"`
	DesktopAvailable     bool           `json:"desktop_available"`
	DaemonAvailable      bool           `json:"daemon_available"`
	CLIAvailable         bool           `json:"cli_available"`
	PortableZipAvailable bool           `json:"portable_zip_available"`
	Assets               []ReleaseAsset `json:"assets"`
}

type githubReleasePayload struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
	PublishedAt string `json:"published_at"`
	Body        string `json:"body"`
	Assets      []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Size               int64  `json:"size"`
		ContentType        string `json:"content_type"`
		Digest             string `json:"digest"`
	} `json:"assets"`
}

// SetGitHubReleasesAPIURL overrides the GitHub Releases API endpoint (used by tests or mirrors).
// Pass an empty string to restore the default endpoint.
func SetGitHubReleasesAPIURL(url string) {
	releasesMu.Lock()
	defer releasesMu.Unlock()
	releasesAPIOverride = strings.TrimSpace(url)
	cachedReleases = nil
	cachedReleasesExpiry = time.Time{}
}

// ClearReleasesCache clears the in-memory GitHub releases cache.
func ClearReleasesCache() {
	releasesMu.Lock()
	defer releasesMu.Unlock()
	cachedReleases = nil
	cachedReleasesKey = ""
	cachedReleasesExpiry = time.Time{}
}

func resolveReleasesAPIURL() string {
	releasesMu.Lock()
	override := releasesAPIOverride
	releasesMu.Unlock()
	if override != "" {
		return override
	}
	if env := strings.TrimSpace(os.Getenv("UNJESS_GITHUB_RELEASES_API_URL")); env != "" {
		return env
	}
	return DefaultGitHubReleasesAPIURL
}

// parseGitHubDigest parses GitHub's native asset digest field (e.g. "sha256:<64 hex chars>").
// Returns empty string if absent or invalid.
func parseGitHubDigest(digest string) string {
	d, err := normalizeSHA256(digest)
	if err != nil {
		return ""
	}
	return d
}

// evaluateReleaseCompatibility inspects a release's assets for the given OS/arch and reports
// platform availability plus compatibility reason if required binaries are absent.
func evaluateReleaseCompatibility(goos, goarch string, assets []ReleaseAsset) (compatible bool, reason string, desktopOK, daemonOK, cliOK, portableOK bool) {
	byName := make(map[string]ReleaseAsset, len(assets))
	for _, a := range assets {
		byName[a.Name] = a
	}

	has := func(name string) bool {
		a, ok := byName[name]
		return ok && a.URL != ""
	}

	_, portableOK = byName["Unjess-Portable-win64.zip"]
	if portableOK && byName["Unjess-Portable-win64.zip"].URL == "" {
		portableOK = false
	}

	switch goos {
	case "windows":
		desktopOK = has("Unjess.exe")
		daemonOK = has("unjessd.exe")
		cliOK = has("unjess-cli.exe")
		if goarch != "amd64" {
			return false, fmt.Sprintf("Unsupported Windows architecture: %s", goarch), desktopOK, daemonOK, cliOK, portableOK
		}
		var missing []string
		if !desktopOK {
			missing = append(missing, "Unjess.exe")
		}
		if !daemonOK {
			missing = append(missing, "unjessd.exe")
		}
		if !cliOK {
			missing = append(missing, "unjess-cli.exe")
		}
		if len(missing) > 0 {
			return false, "Missing " + strings.Join(missing, ", "), desktopOK, daemonOK, cliOK, portableOK
		}
		return true, "", desktopOK, daemonOK, cliOK, portableOK

	case "linux":
		switch goarch {
		case "amd64":
			desktopOK = has("unjess-linux-desktop-amd64")
			daemonOK = has("unjessd-linux-amd64")
			cliOK = has("unjess-linux-amd64")
			if !daemonOK || !cliOK {
				var missing []string
				if !daemonOK {
					missing = append(missing, "unjessd-linux-amd64")
				}
				if !cliOK {
					missing = append(missing, "unjess-linux-amd64")
				}
				return false, "Missing " + strings.Join(missing, ", "), desktopOK, daemonOK, cliOK, portableOK
			}
			if !desktopOK {
				return false, "Missing unjess-linux-desktop-amd64", desktopOK, daemonOK, cliOK, portableOK
			}
			return true, "", desktopOK, daemonOK, cliOK, portableOK

		case "arm64":
			desktopOK = false
			daemonOK = has("unjessd-linux-arm64")
			cliOK = has("unjess-linux-arm64")
			if !daemonOK || !cliOK {
				var missing []string
				if !daemonOK {
					missing = append(missing, "unjessd-linux-arm64")
				}
				if !cliOK {
					missing = append(missing, "unjess-linux-arm64")
				}
				return false, "Missing " + strings.Join(missing, ", "), desktopOK, daemonOK, cliOK, portableOK
			}
			return true, "", desktopOK, daemonOK, cliOK, portableOK

		default:
			return false, fmt.Sprintf("Unsupported Linux architecture: %s", goarch), false, false, false, portableOK
		}

	default:
		return false, fmt.Sprintf("Unsupported platform: %s/%s", goos, goarch), false, false, false, portableOK
	}
}

// ListReleases queries GitHub Releases API for published Unjess releases, parses native
// sha256 asset digests, annotates platform compatibility, and marks local rollback backups.
func ListReleases(ctx context.Context) ([]ReleaseInfo, error) {
	return listReleasesForPlatform(ctx, runtime.GOOS, runtime.GOARCH)
}

func listReleasesForPlatform(ctx context.Context, goos, goarch string) ([]ReleaseInfo, error) {
	apiURL := resolveReleasesAPIURL()
	cacheKey := apiURL + "|" + goos + "|" + goarch

	releasesMu.Lock()
	if len(cachedReleases) > 0 && cachedReleasesKey == cacheKey && time.Now().Before(cachedReleasesExpiry) {
		out := make([]ReleaseInfo, len(cachedReleases))
		copy(out, cachedReleases)
		releasesMu.Unlock()
		// Refresh live local backup flags and current version marker without waiting on TTL.
		for i := range out {
			out[i].IsCurrent = CompareVersions(out[i].Version, CurrentVersion) == 0
			out[i].HasLocalBackup = hasLocalBackup(out[i].Version)
		}
		return out, nil
	}
	releasesMu.Unlock()

	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, fmt.Errorf("building releases request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "unjess-updater/"+CurrentVersion)

	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching releases from GitHub: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("GitHub releases API returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		return nil, fmt.Errorf("reading releases response: %w", err)
	}

	var payloads []githubReleasePayload
	if err := json.Unmarshal(raw, &payloads); err != nil {
		return nil, fmt.Errorf("decoding releases JSON: %w", err)
	}

	releases := make([]ReleaseInfo, 0, len(payloads))
	for _, p := range payloads {
		if p.Draft {
			continue
		}
		ver := cleanVersionTag(p.TagName)
		if ver == "" {
			continue
		}
		assets := make([]ReleaseAsset, 0, len(p.Assets))
		for _, a := range p.Assets {
			assets = append(assets, ReleaseAsset{
				Name:        a.Name,
				URL:         a.BrowserDownloadURL,
				Size:        a.Size,
				SHA256:      parseGitHubDigest(a.Digest),
				ContentType: a.ContentType,
			})
		}

		compat, reason, desktopOK, daemonOK, cliOK, portableOK := evaluateReleaseCompatibility(goos, goarch, assets)
		releases = append(releases, ReleaseInfo{
			Tag:                  p.TagName,
			Version:              ver,
			Name:                 sanitizeMojibake(p.Name),
			PublishedAt:          p.PublishedAt,
			Body:                 sanitizeMojibake(p.Body),
			IsCurrent:            CompareVersions(ver, CurrentVersion) == 0,
			HasLocalBackup:       hasLocalBackup(ver),
			Compatible:           compat,
			IncompatibleReason:   reason,
			DesktopAvailable:     desktopOK,
			DaemonAvailable:      daemonOK,
			CLIAvailable:         cliOK,
			PortableZipAvailable: portableOK,
			Assets:               assets,
		})
	}

	sort.SliceStable(releases, func(i, j int) bool {
		return CompareVersions(releases[i].Version, releases[j].Version) > 0
	})

	releasesMu.Lock()
	cachedReleases = make([]ReleaseInfo, len(releases))
	copy(cachedReleases, releases)
	cachedReleasesKey = cacheKey
	cachedReleasesExpiry = time.Now().Add(releasesCacheTTL)
	releasesMu.Unlock()

	return releases, nil
}

func findReleaseByVersion(ctx context.Context, version string, goos, goarch string) (*ReleaseInfo, error) {
	targetVer := cleanVersionTag(version)
	releases, err := listReleasesForPlatform(ctx, goos, goarch)
	if err != nil {
		return nil, err
	}
	for i := range releases {
		if CompareVersions(releases[i].Version, targetVer) == 0 {
			return &releases[i], nil
		}
	}
	return nil, fmt.Errorf("release v%s not found on GitHub", targetVer)
}

func releaseAssetDigestMap(rel *ReleaseInfo) map[string]string {
	m := make(map[string]string, len(rel.Assets))
	for _, a := range rel.Assets {
		if a.SHA256 != "" {
			m[a.Name] = a.SHA256
		}
	}
	return m
}
