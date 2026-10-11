package engine

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// The engine is Google's Chrome for Testing, downloaded from Google into
// gpttui's own folder. If amtui already installed one, that copy is reused.

type enginePlatform struct {
	cft string // Chrome for Testing platform name
	exe string // browser executable inside the unpacked zip
}

func currentEnginePlatform() (enginePlatform, error) {
	if runtime.GOOS == "linux" {
		if m, _ := filepath.Glob("/lib/ld-musl-*"); len(m) > 0 {
			return enginePlatform{}, errors.New("Chrome needs glibc; musl systems such as Alpine cannot run the engine")
		}
	}
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "linux/amd64":
		return enginePlatform{"linux64", "chrome-linux64/chrome"}, nil
	case "linux/arm64":
		return enginePlatform{"linux-arm64", "chrome-linux-arm64/chrome"}, nil
	case "darwin/arm64":
		return enginePlatform{"mac-arm64", "chrome-mac-arm64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing"}, nil
	case "darwin/amd64":
		return enginePlatform{"mac-x64", "chrome-mac-x64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing"}, nil
	}
	return enginePlatform{}, fmt.Errorf("no engine for %s/%s", runtime.GOOS, runtime.GOARCH)
}

var dlClient = &http.Client{Timeout: 15 * time.Minute}

func httpGet(url string) ([]byte, error) {
	resp, err := dlClient.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// latestChrome returns the stable Chrome for Testing version and zip URL.
func latestChrome(p enginePlatform) (version, url string, err error) {
	data, err := httpGet("https://googlechromelabs.github.io/chrome-for-testing/last-known-good-versions-with-downloads.json")
	if err != nil {
		return "", "", err
	}
	var doc struct {
		Channels map[string]struct {
			Version   string `json:"version"`
			Downloads struct {
				Chrome []struct{ Platform, URL string } `json:"chrome"`
			} `json:"downloads"`
		} `json:"channels"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return "", "", err
	}
	st := doc.Channels["Stable"]
	for _, d := range st.Downloads.Chrome {
		if d.Platform == p.cft {
			return st.Version, d.URL, nil
		}
	}
	return "", "", fmt.Errorf("Chrome for Testing %s has no %s build", st.Version, p.cft)
}

// installChrome unpacks Chrome for Testing into dir/chrome-<version> and
// returns the browser executable and the version.
func installChrome(dir string, p enginePlatform, progress func(string)) (string, string, error) {
	version, url, err := latestChrome(p)
	if err != nil {
		return "", "", err
	}
	dest := filepath.Join(dir, "chrome-"+version)
	exe := filepath.Join(dest, p.exe)
	if _, err := os.Stat(exe); err == nil {
		return exe, version, nil
	}
	progress("downloading Chrome for Testing " + version)
	data, err := httpGet(url)
	if err != nil {
		return "", "", err
	}
	tmp := dest + ".partial"
	os.RemoveAll(tmp)
	if err := unzip(data, tmp); err != nil {
		return "", "", err
	}
	if err := os.Rename(tmp, dest); err != nil {
		return "", "", err
	}
	return exe, version, nil
}

// unzip keeps file modes and symlinks (the macOS app bundle needs both).
func unzip(data []byte, dest string) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	for _, f := range zr.File {
		path := filepath.Join(dest, f.Name)
		if !strings.HasPrefix(path, filepath.Clean(dest)+string(os.PathSeparator)) {
			return fmt.Errorf("bad path in archive: %s", f.Name)
		}
		mode := f.Mode()
		if mode.IsDir() {
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		body, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return err
		}
		if mode&os.ModeSymlink != 0 {
			if err := os.Symlink(string(body), path); err != nil {
				return err
			}
			continue
		}
		if err := os.WriteFile(path, body, mode.Perm()|0o200); err != nil {
			return err
		}
	}
	return nil
}

// engineState records which Chrome to launch, so a normal start needs no
// network at all.
type engineState struct {
	Chrome        string `json:"chrome"`
	ChromeVersion string `json:"chrome_version"`
}

func engineDir() string { return filepath.Join(dataDir(), "engine") }

func readState(file string) (engineState, bool) {
	var st engineState
	data, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(data, &st) != nil {
		return st, false
	}
	if _, err := os.Stat(st.Chrome); err != nil {
		return st, false
	}
	return st, true
}

func writeState(st engineState) error {
	if err := os.MkdirAll(engineDir(), 0o755); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(st, "", "  ")
	return os.WriteFile(filepath.Join(engineDir(), "engine.json"), data, 0o644)
}

func loadEngineState() (engineState, bool) {
	return readState(filepath.Join(engineDir(), "engine.json"))
}

func amtuiState() (engineState, bool) {
	return readState(filepath.Join(amtuiDataDir(), "engine", "engine.json"))
}

// Setup makes sure a Chrome for Testing is in place. Without update it keeps
// the one it has, or borrows amtui's; with update it fetches the newest.
func Setup(update bool, progress func(string)) error {
	_, err := setupEngine(update, progress)
	return err
}

func setupEngine(update bool, progress func(string)) (engineState, error) {
	if progress == nil {
		progress = func(string) {}
	}
	if st, ok := loadEngineState(); ok && !update {
		return st, nil
	}
	if st, ok := amtuiState(); ok && !update {
		return st, writeState(st)
	}
	p, err := currentEnginePlatform()
	if err != nil {
		return engineState{}, err
	}
	if _, ok := loadEngineState(); !ok {
		progress("first run: getting the engine from Google (Chrome for Testing, about 170 MB, once)")
	}
	exe, version, err := installChrome(engineDir(), p, progress)
	if err != nil {
		return engineState{}, fmt.Errorf("could not get Chrome for Testing: %w", err)
	}
	if err := ensureLibs(exe, progress); err != nil {
		return engineState{}, err
	}
	st := engineState{Chrome: exe, ChromeVersion: version}
	if err := writeState(st); err != nil {
		return st, err
	}
	pruneOld(engineDir(), "chrome-", "chrome-"+version)
	return st, nil
}

// pruneOld removes the directories in dir that start with prefix, except keep.
func pruneOld(dir, prefix, keep string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), prefix) && e.Name() != keep {
			os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}

// platformFlags are the Chrome switches every launch needs here.
func platformFlags() []string {
	var f []string
	// Chrome refuses to start as root unless its sandbox is off (containers,
	// CI). A normal user keeps the sandbox.
	if os.Geteuid() == 0 {
		f = append(f, "--no-sandbox")
	}
	// On macOS Chrome asks for the login Keychain on its first start; a hidden
	// browser cannot show that prompt. The mock keychain keeps the profile's
	// own key instead.
	if runtime.GOOS == "darwin" {
		f = append(f, "--use-mock-keychain")
	}
	return f
}

// userAgent is the normal Chrome string for this platform. Headless Chrome
// announces "HeadlessChrome", which Cloudflare turns away. Since the user
// agent reduction real Chrome says "X11; Linux x86_64" on every Linux
// architecture, so arm64 must too.
func userAgent(goos, version string) string {
	major := version
	if i := strings.Index(version, "."); i >= 0 {
		major = version[:i]
	}
	if major == "" {
		major = "130"
	}
	plat := "X11; Linux x86_64"
	if goos == "darwin" {
		plat = "Macintosh; Intel Mac OS X 10_15_7"
	}
	return "Mozilla/5.0 (" + plat + ") AppleWebKit/537.36 (KHTML, like Gecko) Chrome/" + major + ".0.0.0 Safari/537.36"
}
