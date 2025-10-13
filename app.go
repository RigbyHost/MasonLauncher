package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"io/ioutil"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// App struct
type App struct {
	ctx context.Context
}

const (
	macGeometryDashURL     = "https://cdn.rigby.host/GeometryDash.app.zip"
	windowsGeometryDashURL = "https://cdn.rigby.host/GeometryDash.zip"
)

var (
	errWalkFound    = errors.New("found target file")
	serverIDPattern = regexp.MustCompile(`^[A-Za-z0-9]{4}$`)
	serverIDFinder  = regexp.MustCompile(`[A-Za-z0-9]{4}`)

	installedStoreOnce sync.Once
	installedStore     *installedServerStore
	installedStoreErr  error
)

type installedServerStore struct {
	path string
	mu   sync.Mutex
}

type installedServersFile struct {
	Servers []string `json:"servers"`
}

// NewApp creates a new App application struct
func NewApp() *App {
	return &App{}
}

// startup is called when the app starts. The context is saved
// so we can call the runtime methods
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
}

func (*App) DoINeedToInstall() string {
	return GDPS_ID
}

// ListServers returns list of installed GDPS server IDs
func (a *App) ListServers() []string {
	store, err := getInstalledServerStore()
	if err != nil {
		fmt.Printf("installed server store unavailable: %v\n", err)
		return []string{}
	}

	servers, err := store.List()
	if err != nil {
		fmt.Printf("installed server list read error: %v\n", err)
		return []string{}
	}

	if len(servers) == 0 {
		return []string{}
	}

	return servers
}

// Read reads console output/logs
func (a *App) Read() string {
	// This should read from a log file or buffer
	// For now returning empty string, you can implement actual logging
	return ""
}

// StartGDPS launches Geometry Dash with specified GDPS
func (a *App) StartGDPS(srvid, srvname string) error {
	normalized := extractServerID(srvid)
	if normalized == "" {
		normalized = normalizeServerID(srvid)
	}

	if normalized != "" {
		if patchedLocation, err := findPatchedGDPSLocation(normalized); err == nil {
			return launchGeometryDash(patchedLocation)
		} else if !errors.Is(err, os.ErrNotExist) {
			fmt.Printf("failed to locate patched build for %s: %v\n", normalized, err)
		}
	}

	location, attempts, err := findGeometryDashLocation()
	if err != nil {
		return fmt.Errorf("failed to locate Geometry Dash: %w (searched: %s)", err, formatSearchPaths(attempts))
	}

	return launchGeometryDash(location)
}

func launchGeometryDash(location geometryDashLocation) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		target := location.Bundle
		if target == "" {
			target = location.Binary
		}
		cmd = exec.Command("open", target)
	case "windows":
		cmd = exec.Command(location.Binary)
		cmd.Dir = filepath.Dir(location.Binary)
	default:
		cmd = exec.Command(location.Binary)
		cmd.Dir = filepath.Dir(location.Binary)
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start Geometry Dash: %v", err)
	}
	return nil
}

// PatchGDPS patches Geometry Dash with custom GDPS URL
func (a *App) PatchGDPS(gdpsURL string) (string, error) {
	originalURL := "https://www.boomlings.com/database/"

	// Validate URL length
	if len(gdpsURL) != len(originalURL) {
		return "", fmt.Errorf("URLs must have the same length! Original: %d, New: %d", len(originalURL), len(gdpsURL))
	}

	baseLocation, attempts, err := findGeometryDashLocation()
	if err != nil {
		return "", fmt.Errorf("Geometry Dash not found! Tried paths: %s", formatSearchPaths(attempts))
	}

	srvid := extractServerID(gdpsURL)
	folderName := srvid
	if folderName == "" {
		folderName = sanitizeFolderName(gdpsURL)
	}
	if folderName == "" {
		folderName = "default"
	}

	patchedLocation, targetRoot, err := preparePatchedGeometryDash(baseLocation, folderName)
	if err != nil {
		return "", fmt.Errorf("failed to prepare patched build: %w", err)
	}

	gdPath := patchedLocation.Binary
	displayPath := gdPath
	if abs, err := filepath.Abs(gdPath); err == nil {
		displayPath = abs
	}

	result := ""
	if baseDisplay, err := filepath.Abs(baseLocation.Binary); err == nil {
		result += fmt.Sprintf("Base Geometry Dash located at: %s\n", baseDisplay)
	} else {
		result += fmt.Sprintf("Base Geometry Dash located at: %s\n", baseLocation.Binary)
	}
	if baseLocation.Bundle != "" {
		if bundleAbs, err := filepath.Abs(baseLocation.Bundle); err == nil {
			result += fmt.Sprintf("Base bundle: %s\n", bundleAbs)
		} else {
			result += fmt.Sprintf("Base bundle: %s\n", baseLocation.Bundle)
		}
	}

	if targetRoot != "" {
		if targetAbs, err := filepath.Abs(targetRoot); err == nil {
			result += fmt.Sprintf("Prepared patched build under: %s\n", targetAbs)
		} else {
			result += fmt.Sprintf("Prepared patched build under: %s\n", targetRoot)
		}
	}

	result += fmt.Sprintf("Patched binary: %s\n", displayPath)

	// Generate hex versions
	originalBytes := []byte(originalURL)
	newBytes := []byte(gdpsURL)
	originalB64 := []byte(base64.StdEncoding.EncodeToString(originalBytes))
	newB64 := []byte(base64.StdEncoding.EncodeToString(newBytes))

	result += fmt.Sprintf("Hex versions:\nOriginal URL: %x\nNew URL: %x\nOriginal B64: %x\nNew B64: %x\n",
		originalBytes, newBytes, originalB64, newB64)

	// Read file
	data, err := ioutil.ReadFile(gdPath)
	if err != nil {
		return "", fmt.Errorf("failed to read GD file: %v", err)
	}

	result += fmt.Sprintf("File size: %d bytes\n", len(data))

	// Find all positions
	urlPositions := findAllPositions(data, originalBytes)
	b64Positions := findAllPositions(data, originalB64)

	result += fmt.Sprintf("URL occurrences found at positions: %v\n", urlPositions)
	result += fmt.Sprintf("Base64 occurrences found at positions: %v\n", b64Positions)
	result += fmt.Sprintf("Total URL: %d, Total B64: %d\n", len(urlPositions), len(b64Positions))

	// Replace all except last for URL
	if len(urlPositions) > 1 {
		positionsToReplace := urlPositions[:len(urlPositions)-1]
		result += fmt.Sprintf("Will replace URL at positions: %v\n", positionsToReplace)
		result += fmt.Sprintf("Skipping last URL at position: %d\n", urlPositions[len(urlPositions)-1])

		// Replace in reverse order to not mess up positions
		for i := len(positionsToReplace) - 1; i >= 0; i-- {
			pos := positionsToReplace[i]
			copy(data[pos:pos+len(originalBytes)], newBytes)
		}
	} else if len(urlPositions) == 1 {
		result += "Only one URL found, skipping replacement for safety\n"
	} else {
		result += "No URL occurrences found!\n"
	}

	// Replace all except last for Base64
	if len(b64Positions) > 1 {
		b64PositionsToReplace := b64Positions[:len(b64Positions)-1]
		result += fmt.Sprintf("Will replace Base64 at positions: %v\n", b64PositionsToReplace)
		result += fmt.Sprintf("Skipping last Base64 at position: %d\n", b64Positions[len(b64Positions)-1])

		for i := len(b64PositionsToReplace) - 1; i >= 0; i-- {
			pos := b64PositionsToReplace[i]
			copy(data[pos:pos+len(originalB64)], newB64)
		}
	} else if len(b64Positions) == 1 {
		result += "Only one Base64 found, skipping replacement for safety\n"
	} else {
		result += "No Base64 occurrences found!\n"
	}

	// Create backup
	backupPath := gdPath + ".backup"
	if _, err := os.Stat(backupPath); os.IsNotExist(err) {
		originalData, err := ioutil.ReadFile(gdPath)
		if err != nil {
			return result, fmt.Errorf("failed to read original file for backup: %v", err)
		}
		if err := ioutil.WriteFile(backupPath, originalData, 0644); err != nil {
			return result, fmt.Errorf("failed to create backup: %v", err)
		}
		result += fmt.Sprintf("Backup created: %s\n", backupPath)
	}

	// Write patched file
	if err := ioutil.WriteFile(gdPath, data, 0644); err != nil {
		return result, fmt.Errorf("failed to write patched file: %v", err)
	}

	// Code signing
	if runtime.GOOS == "darwin" && patchedLocation.Bundle != "" {
		result += a.resignApp(patchedLocation.Bundle)
	}

	result += "Patching complete!\n"
	result += "Run the game to test. If it crashes, restore from backup.\n"

	if srvid, err := rememberInstalledServer(gdpsURL); err != nil {
		if srvid == "" {
			result += fmt.Sprintf("Failed to store installed server: %v\n", err)
		} else {
			result += fmt.Sprintf("Failed to store installed server %s: %v\n", srvid, err)
		}
	} else if srvid != "" {
		result += fmt.Sprintf("Recorded installed server: %s\n", srvid)
	}

	return result, nil
}

func getInstalledServerStore() (*installedServerStore, error) {
	installedStoreOnce.Do(func() {
		dir, err := rigbyConfigDir()
		if err != nil {
			installedStoreErr = err
			return
		}

		if err := os.MkdirAll(dir, 0o755); err != nil {
			installedStoreErr = err
			return
		}

		installedStore = &installedServerStore{path: filepath.Join(dir, "servers.json")}
	})

	return installedStore, installedStoreErr
}

func rigbyConfigDir() (string, error) {
	if configDir, err := os.UserConfigDir(); err == nil && configDir != "" {
		return filepath.Join(configDir, "RigbyLauncher"), nil
	}

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".rigbylauncher"), nil
	}

	return "", fmt.Errorf("unable to determine RigbyLauncher config directory")
}

func (s *installedServerStore) List() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) || len(data) == 0 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var payload installedServersFile
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, err
	}

	unique := make([]string, 0, len(payload.Servers))
	seen := make(map[string]struct{}, len(payload.Servers))
	for _, raw := range payload.Servers {
		id := normalizeServerID(raw)
		if id == "" {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}

	if len(unique) != len(payload.Servers) {
		payload.Servers = unique
		if err := s.saveLocked(payload); err != nil {
			return unique, err
		}
	}

	return unique, nil
}

func (s *installedServerStore) Add(id string) error {
	normalized := normalizeServerID(id)
	if normalized == "" {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var payload installedServersFile
	if data, err := os.ReadFile(s.path); err == nil && len(data) > 0 {
		if err := json.Unmarshal(data, &payload); err != nil {
			return err
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	filtered := make([]string, 0, len(payload.Servers)+1)
	filtered = append(filtered, normalized)
	seen := map[string]struct{}{normalized: {}}

	for _, existing := range payload.Servers {
		existingID := normalizeServerID(existing)
		if existingID == "" {
			continue
		}
		if _, ok := seen[existingID]; ok {
			continue
		}
		seen[existingID] = struct{}{}
		filtered = append(filtered, existingID)
	}

	payload.Servers = filtered
	return s.saveLocked(payload)
}

func (s *installedServerStore) saveLocked(payload installedServersFile) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}

	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(s.path, data, 0o644)
}

func normalizeServerID(value string) string {
	trimmed := strings.ToUpper(strings.TrimSpace(value))
	if trimmed == "" {
		return ""
	}

	if serverIDPattern.MatchString(trimmed) {
		return trimmed
	}
	return ""
}

func extractServerID(value string) string {
	if value == "" {
		return ""
	}

	if id := normalizeServerID(value); id != "" {
		return id
	}

	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}

	if parsed, err := url.Parse(trimmed); err == nil && parsed.Host != "" {
		segments := strings.FieldsFunc(parsed.Path, func(r rune) bool {
			return r == '/' || r == '\\'
		})
		for _, segment := range segments {
			if id := normalizeServerID(segment); id != "" {
				return id
			}
		}
	}

	matches := serverIDFinder.FindAllString(trimmed, -1)
	for _, match := range matches {
		if id := normalizeServerID(match); id != "" {
			return id
		}
	}

	return ""
}

func rememberInstalledServer(source string) (string, error) {
	srvid := extractServerID(source)
	if srvid == "" {
		return "", nil
	}

	store, err := getInstalledServerStore()
	if err != nil {
		return srvid, err
	}

	if err := store.Add(srvid); err != nil {
		return srvid, err
	}

	return srvid, nil
}

// findAllPositions finds all positions of pattern in data
func findAllPositions(data []byte, pattern []byte) []int {
	var positions []int
	start := 0
	for {
		pos := bytes.Index(data[start:], pattern)
		if pos == -1 {
			break
		}
		positions = append(positions, start+pos)
		start = start + pos + 1
	}
	return positions
}

// resignApp removes quarantine and resigns the app
func (a *App) resignApp(appPath string) string {
	result := ""

	if runtime.GOOS != "darwin" {
		return result
	}

	if output, err := runCommandWithPrivileges("xattr", "-rd", "com.apple.quarantine", appPath); err != nil {
		result += fmt.Sprintf("Quarantine removal error: %v\nOutput: %s\n", err, strings.TrimSpace(output))
	} else {
		if trimmed := strings.TrimSpace(output); trimmed != "" {
			result += fmt.Sprintf("Quarantine output: %s\n", trimmed)
		}
		result += "Quarantine removed\n"
	}

	// Remove signature
	cmd := exec.Command("codesign", "--remove-signature", appPath)
	if output, err := cmd.CombinedOutput(); err != nil {
		result += fmt.Sprintf("Signature removal error: %v\nOutput: %s\n", err, string(output))
	} else {
		result += "Signature removed\n"
	}

	// Re-sign with ad-hoc signature
	cmd = exec.Command("codesign", "--force", "--deep", "--sign", "-", appPath)
	if output, err := cmd.CombinedOutput(); err != nil {
		result += fmt.Sprintf("Re-signing error: %v\nOutput: %s\n", err, string(output))
	} else {
		result += "App re-signed\n"
	}

	// Verify signature
	cmd = exec.Command("codesign", "-v", appPath)
	if output, err := cmd.CombinedOutput(); err != nil {
		result += fmt.Sprintf("Verification error: %v\nOutput: %s\n", err, string(output))
	} else {
		result += "Signature verified\n"
	}

	return result
}

type geometryDashLocation struct {
	Binary string
	Bundle string
}

func findGeometryDashLocation() (geometryDashLocation, []string, error) {
	attempts := make([]string, 0, 8)
	seen := make(map[string]struct{})

	recordAttempt := func(path string) {
		if path == "" {
			return
		}
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
		if _, ok := seen[path]; ok {
			return
		}
		seen[path] = struct{}{}
		attempts = append(attempts, path)
	}

	if location, found := tryLocateGeometryDash(recordAttempt); found {
		return location, attempts, nil
	}

	switch runtime.GOOS {
	case "darwin":
		if err := downloadGeometryDashDarwin(recordAttempt); err != nil {
			return geometryDashLocation{}, attempts, fmt.Errorf("failed to download Geometry Dash for macOS: %w", err)
		}
	case "windows":
		if err := downloadGeometryDashWindows(recordAttempt); err != nil {
			return geometryDashLocation{}, attempts, fmt.Errorf("failed to download Geometry Dash for Windows: %w", err)
		}
	default:
		return geometryDashLocation{}, attempts, fmt.Errorf("geometry dash executable not found")
	}

	if location, found := tryLocateGeometryDash(recordAttempt); found {
		return location, attempts, nil
	}

	return geometryDashLocation{}, attempts, fmt.Errorf("geometry dash executable not found")
}

func tryLocateGeometryDash(recordAttempt func(string)) (geometryDashLocation, bool) {
	for _, candidate := range geometryDashCandidates() {
		if candidate == "" {
			continue
		}

		absCandidate := candidate
		if abs, err := filepath.Abs(candidate); err == nil {
			absCandidate = abs
		}

		recordAttempt(absCandidate)

		info, err := os.Stat(absCandidate)
		if err != nil || info.IsDir() {
			continue
		}

		bundle := ""
		if runtime.GOOS == "darwin" {
			bundle = deriveAppBundle(absCandidate)
			if bundle != "" {
				recordAttempt(bundle)
			}
		}

		return geometryDashLocation{Binary: absCandidate, Bundle: bundle}, true
	}

	return geometryDashLocation{}, false
}

func geometryDashCandidates() []string {
	switch runtime.GOOS {
	case "darwin":
		return darwinGeometryDashCandidates()
	case "windows":
		return windowsGeometryDashCandidates()
	default:
		return []string{
			"Geometry Dash.exe",
			"GeometryDash.exe",
		}
	}
}

func darwinGeometryDashCandidates() []string {
	var paths []string
	if binaryPath, _, err := macGeometryDashInstallPaths(); err == nil {
		paths = append(paths, binaryPath)
	}

	paths = append(paths,
		"Geometry Dash.app/Contents/MacOS/Geometry Dash",
		"./Geometry Dash.app/Contents/MacOS/Geometry Dash",
	)

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		paths = append(paths,
			filepath.Join(home, "Applications", "Geometry Dash.app", "Contents", "MacOS", "Geometry Dash"),
			filepath.Join(home, "Library", "Application Support", "Steam", "steamapps", "common", "Geometry Dash", "Geometry Dash.app", "Contents", "MacOS", "Geometry Dash"),
		)
	}

	paths = append(paths,
		filepath.Join("/Applications", "Geometry Dash.app", "Contents", "MacOS", "Geometry Dash"),
	)

	return paths
}

func windowsGeometryDashCandidates() []string {
	var paths []string

	if installDir, err := windowsGeometryDashInstallDir(); err == nil && installDir != "" {
		paths = append(paths, windowsBinaryCandidates(installDir)...)

		if entries, err := os.ReadDir(installDir); err == nil {
			for _, entry := range entries {
				if !entry.IsDir() {
					continue
				}
				subDir := filepath.Join(installDir, entry.Name())
				paths = append(paths,
					filepath.Join(subDir, "GeometryDash.exe"),
					filepath.Join(subDir, "Geometry Dash.exe"),
				)
			}
		}
	}

	paths = append(paths,
		"Geometry Dash.exe",
		"GeometryDash.exe",
		filepath.Join(".", "Geometry Dash.exe"),
		filepath.Join(".", "GeometryDash.exe"),
		filepath.Join("Geometry Dash", "GeometryDash.exe"),
	)

	if base := os.Getenv("ProgramFiles(x86)"); base != "" {
		paths = append(paths, filepath.Join(base, "Steam", "steamapps", "common", "Geometry Dash", "GeometryDash.exe"))
	}
	if base := os.Getenv("ProgramFiles"); base != "" {
		paths = append(paths, filepath.Join(base, "Steam", "steamapps", "common", "Geometry Dash", "GeometryDash.exe"))
	}
	if base := os.Getenv("LOCALAPPDATA"); base != "" {
		paths = append(paths, filepath.Join(base, "Programs", "Geometry Dash", "GeometryDash.exe"))
	}

	return paths
}

func downloadGeometryDashDarwin(recordAttempt func(string)) error {
	binaryPath, bundlePath, err := macGeometryDashInstallPaths()
	if err != nil {
		return err
	}

	if abs, err := filepath.Abs(bundlePath); err == nil {
		bundlePath = abs
	}
	if abs, err := filepath.Abs(binaryPath); err == nil {
		binaryPath = abs
	}

	recordAttempt(bundlePath)

	if info, err := os.Stat(binaryPath); err == nil && !info.IsDir() {
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(bundlePath), 0o755); err != nil {
		return fmt.Errorf("failed to create cache directory: %w", err)
	}

	resp, err := http.Get(macGeometryDashURL)
	if err != nil {
		return fmt.Errorf("failed to download Geometry Dash app: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected response downloading Geometry Dash app: %s", resp.Status)
	}

	tmp, err := os.CreateTemp("", "geometry-dash-macos-*.zip")
	if err != nil {
		return fmt.Errorf("failed to create temp file: %w", err)
	}
	defer os.Remove(tmp.Name())

	if _, err := io.Copy(tmp, resp.Body); err != nil {
		tmp.Close()
		return fmt.Errorf("failed to save Geometry Dash app: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("failed to close temp file: %w", err)
	}

	if err := os.RemoveAll(bundlePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to remove existing bundle: %w", err)
	}

	if err := extractZipToDir(tmp.Name(), filepath.Dir(bundlePath)); err != nil {
		if errors.Is(err, zip.ErrFormat) {
			return fmt.Errorf("downloaded Geometry Dash app is not a zip archive: %w", err)
		}
		return fmt.Errorf("failed to extract Geometry Dash app: %w", err)
	}

	if info, err := os.Stat(binaryPath); err != nil || info.IsDir() {
		return fmt.Errorf("downloaded Geometry Dash app does not contain executable")
	}

	if err := os.Chmod(binaryPath, 0o755); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to set executable permissions: %w", err)
	}

	recordAttempt(binaryPath)

	return nil
}

func downloadGeometryDashWindows(recordAttempt func(string)) error {
	installDir, err := windowsGeometryDashInstallDir()
	if err != nil {
		return err
	}

	if abs, err := filepath.Abs(installDir); err == nil {
		installDir = abs
	}

	recordAttempt(installDir)

	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return fmt.Errorf("failed to create install directory: %w", err)
	}

	resp, err := http.Get(windowsGeometryDashURL)
	if err != nil {
		return fmt.Errorf("failed to download Geometry Dash archive: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected response downloading Geometry Dash archive: %s", resp.Status)
	}

	tmp, err := os.CreateTemp("", "geometry-dash-windows-*.zip")
	if err != nil {
		return fmt.Errorf("failed to create temp file: %w", err)
	}
	defer os.Remove(tmp.Name())

	if _, err := io.Copy(tmp, resp.Body); err != nil {
		tmp.Close()
		return fmt.Errorf("failed to save Geometry Dash archive: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("failed to close temp file: %w", err)
	}

	if err := os.RemoveAll(installDir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to clear install directory: %w", err)
	}
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return fmt.Errorf("failed to prepare install directory: %w", err)
	}

	if err := extractZipToDir(tmp.Name(), installDir); err != nil {
		return fmt.Errorf("failed to extract Geometry Dash archive: %w", err)
	}

	binaryPath, err := findFirstFileWithNames(installDir, []string{"GeometryDash.exe", "Geometry Dash.exe"})
	if err != nil {
		return fmt.Errorf("Geometry Dash executable not found in extracted archive: %w", err)
	}

	recordAttempt(binaryPath)

	return nil
}

func macGeometryDashInstallPaths() (string, string, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil || cacheDir == "" {
		if home, homeErr := os.UserHomeDir(); homeErr == nil && home != "" {
			cacheDir = filepath.Join(home, "Library", "Caches")
			err = nil
		} else {
			if err != nil {
				return "", "", err
			}
			return "", "", homeErr
		}
	}

	baseDir := filepath.Join(cacheDir, "RigbyLauncher")
	bundlePath := filepath.Join(baseDir, "Geometry Dash.app")
	binaryPath := filepath.Join(bundlePath, "Contents", "MacOS", "Geometry Dash")

	return binaryPath, bundlePath, nil
}

func windowsGeometryDashInstallDir() (string, error) {
	if base := os.Getenv("LOCALAPPDATA"); base != "" {
		return filepath.Join(base, "RigbyLauncher", "GeometryDash"), nil
	}
	if cacheDir, err := os.UserCacheDir(); err == nil && cacheDir != "" {
		return filepath.Join(cacheDir, "RigbyLauncher", "GeometryDash"), nil
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "AppData", "Local", "RigbyLauncher", "GeometryDash"), nil
	} else if err != nil {
		return "", err
	}
	return "", fmt.Errorf("unable to determine install directory")
}

func windowsBinaryCandidates(installDir string) []string {
	if installDir == "" {
		return nil
	}
	return []string{
		filepath.Join(installDir, "GeometryDash.exe"),
		filepath.Join(installDir, "Geometry Dash.exe"),
	}
}

func findFirstFileWithNames(root string, names []string) (string, error) {
	if root == "" {
		return "", os.ErrNotExist
	}

	lookup := make(map[string]struct{}, len(names))
	for _, name := range names {
		lookup[strings.ToLower(name)] = struct{}{}
	}

	var found string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if _, ok := lookup[strings.ToLower(d.Name())]; ok {
			if abs, err := filepath.Abs(path); err == nil {
				found = abs
			} else {
				found = path
			}
			return errWalkFound
		}
		return nil
	})

	if err != nil && !errors.Is(err, errWalkFound) {
		return "", err
	}

	if found == "" {
		return "", os.ErrNotExist
	}

	return found, nil
}

func extractZipToDir(zipPath, destDir string) error {
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer reader.Close()

	for _, file := range reader.File {
		targetPath := filepath.Join(destDir, file.Name)
		if !strings.HasPrefix(targetPath, filepath.Clean(destDir)+string(os.PathSeparator)) {
			return fmt.Errorf("zip entry outside destination: %s", file.Name)
		}

		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(targetPath, 0o755); err != nil {
				return err
			}
			continue
		}

		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			return err
		}

		src, err := file.Open()
		if err != nil {
			return err
		}

		mode := file.Mode()
		if mode == 0 {
			mode = 0o644
		}

		dst, err := os.OpenFile(targetPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
		if err != nil {
			src.Close()
			return err
		}

		if _, err := io.Copy(dst, src); err != nil {
			src.Close()
			dst.Close()
			return err
		}

		src.Close()
		dst.Close()
	}

	return nil
}

func runCommandWithPrivileges(command string, args ...string) (string, error) {
	cmdLine := shellJoin(append([]string{command}, args...))

	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		script := fmt.Sprintf("do shell script %s with administrator privileges", strconv.Quote(cmdLine))
		cmd = exec.Command("osascript", "-e", script)
	} else {
		cmd = exec.Command(command, args...)
	}

	output, err := cmd.CombinedOutput()
	return string(output), err
}

func shellJoin(parts []string) string {
	quoted := make([]string, 0, len(parts))
	for _, part := range parts {
		quoted = append(quoted, shellQuote(part))
	}
	return strings.Join(quoted, " ")
}

func shellQuote(value string) string {
	if value == "" {
		return "''"
	}
	if strings.ContainsAny(value, " \t\n\"'\\$&;<>|*?[](){}") {
		return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
	}
	return value
}

func deriveAppBundle(binaryPath string) string {
	binaryDir := filepath.Dir(binaryPath)
	if binaryDir == "" || binaryDir == string(filepath.Separator) {
		return ""
	}
	contentsDir := filepath.Dir(binaryDir)
	if contentsDir == "" || contentsDir == string(filepath.Separator) {
		return ""
	}
	appBundle := filepath.Dir(contentsDir)
	if strings.HasSuffix(appBundle, ".app") {
		return appBundle
	}
	return ""
}

func formatSearchPaths(paths []string) string {
	if len(paths) == 0 {
		return "(none)"
	}
	formatted := make([]string, 0, len(paths))
	for _, p := range paths {
		if abs, err := filepath.Abs(p); err == nil {
			formatted = append(formatted, abs)
		} else {
			formatted = append(formatted, p)
		}
	}
	return strings.Join(formatted, ", ")
}

func rigbyGDPSRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		if err != nil {
			return "", fmt.Errorf("failed to determine user home directory: %w", err)
		}
		return "", fmt.Errorf("failed to determine user home directory")
	}

	dir := filepath.Join(home, ".rigby", "gdpses")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("failed to create GDPS directory: %w", err)
	}
	return dir, nil
}

func sanitizeFolderName(value string) string {
	if value == "" {
		return ""
	}
	sanitized := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r
		case r >= 'A' && r <= 'Z':
			return r
		case r >= '0' && r <= '9':
			return r
		case r == '-' || r == '_':
			return r
		default:
			return '_'
		}
	}, value)

	sanitized = strings.Trim(sanitized, "_")
	if sanitized == "" {
		return ""
	}
	if len(sanitized) > 32 {
		sanitized = sanitized[:32]
	}
	return sanitized
}

func preparePatchedGeometryDash(base geometryDashLocation, folderName string) (geometryDashLocation, string, error) {
	root, err := rigbyGDPSRoot()
	if err != nil {
		return geometryDashLocation{}, "", err
	}

	targetRoot := filepath.Join(root, folderName)
	if err := os.RemoveAll(targetRoot); err != nil && !errors.Is(err, os.ErrNotExist) {
		return geometryDashLocation{}, "", fmt.Errorf("failed to reset target directory: %w", err)
	}
	if err := os.MkdirAll(targetRoot, 0o755); err != nil {
		return geometryDashLocation{}, "", fmt.Errorf("failed to create target directory: %w", err)
	}

	if runtime.GOOS == "darwin" && base.Bundle != "" {
		destBundle := filepath.Join(targetRoot, filepath.Base(base.Bundle))
		if err := copyTree(base.Bundle, destBundle); err != nil {
			return geometryDashLocation{}, "", fmt.Errorf("failed to copy Geometry Dash bundle: %w", err)
		}
		destBinary := filepath.Join(destBundle, "Contents", "MacOS", filepath.Base(base.Binary))
		if _, err := os.Stat(destBinary); err != nil {
			return geometryDashLocation{}, "", fmt.Errorf("patched binary not found in bundle: %w", err)
		}
		return geometryDashLocation{Binary: destBinary, Bundle: destBundle}, targetRoot, nil
	}

	source := filepath.Dir(base.Binary)
	if source == "" || source == "." {
		source = base.Binary
	}

	info, err := os.Stat(source)
	if err != nil {
		return geometryDashLocation{}, "", fmt.Errorf("failed to inspect base install: %w", err)
	}

	if info.IsDir() {
		if err := copyTree(source, targetRoot); err != nil {
			return geometryDashLocation{}, "", fmt.Errorf("failed to copy Geometry Dash directory: %w", err)
		}
	} else {
		destBinary := filepath.Join(targetRoot, filepath.Base(base.Binary))
		if err := copyTree(source, destBinary); err != nil {
			return geometryDashLocation{}, "", fmt.Errorf("failed to copy Geometry Dash binary: %w", err)
		}
		if runtime.GOOS == "darwin" {
			if base.Bundle != "" {
				return geometryDashLocation{Binary: destBinary, Bundle: base.Bundle}, targetRoot, nil
			}
			if bundle, findErr := findAppBundle(targetRoot); findErr == nil {
				return geometryDashLocation{Binary: destBinary, Bundle: bundle}, targetRoot, nil
			}
		}
		return geometryDashLocation{Binary: destBinary}, targetRoot, nil
	}

	destBinary := filepath.Join(targetRoot, filepath.Base(base.Binary))
	if _, err := os.Stat(destBinary); err != nil {
		if runtime.GOOS == "darwin" {
			bundle, appErr := findAppBundle(targetRoot)
			if appErr == nil {
				candidate := filepath.Join(bundle, "Contents", "MacOS", filepath.Base(base.Binary))
				if _, err := os.Stat(candidate); err == nil {
					return geometryDashLocation{Binary: candidate, Bundle: bundle}, targetRoot, nil
				}
			}
		}
		return geometryDashLocation{}, "", fmt.Errorf("copied Geometry Dash binary not found: %w", err)
	}

	bundlePath := ""
	if runtime.GOOS == "darwin" {
		if base.Bundle != "" {
			bundlePath = filepath.Join(targetRoot, filepath.Base(base.Bundle))
		} else if found, err := findAppBundle(targetRoot); err == nil {
			bundlePath = found
		}
	}

	return geometryDashLocation{Binary: destBinary, Bundle: bundlePath}, targetRoot, nil
}

func findPatchedGDPSLocation(srvid string) (geometryDashLocation, error) {
	root, err := rigbyGDPSRoot()
	if err != nil {
		return geometryDashLocation{}, err
	}

	baseDir := filepath.Join(root, srvid)
	info, err := os.Stat(baseDir)
	if err != nil {
		return geometryDashLocation{}, err
	}
	if !info.IsDir() {
		return geometryDashLocation{}, fmt.Errorf("patched path %s is not a directory", baseDir)
	}

	if runtime.GOOS == "darwin" {
		bundle := filepath.Join(baseDir, "Geometry Dash.app")
		if _, err := os.Stat(bundle); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				if found, findErr := findAppBundle(baseDir); findErr == nil {
					bundle = found
				} else {
					return geometryDashLocation{}, findErr
				}
			} else {
				return geometryDashLocation{}, err
			}
		}

		binary := filepath.Join(bundle, "Contents", "MacOS", "Geometry Dash")
		if fileInfo, err := os.Stat(binary); err != nil || fileInfo.IsDir() {
			macDir := filepath.Join(bundle, "Contents", "MacOS")
			entries, dirErr := os.ReadDir(macDir)
			if dirErr != nil {
				return geometryDashLocation{}, fmt.Errorf("failed to inspect macOS binary directory: %w", dirErr)
			}
			foundBinary := ""
			for _, entry := range entries {
				if entry.Type().IsRegular() {
					foundBinary = filepath.Join(macDir, entry.Name())
					break
				}
			}
			if foundBinary == "" {
				return geometryDashLocation{}, fmt.Errorf("patched macOS binary not found in %s", macDir)
			}
			binary = foundBinary
		}

		return geometryDashLocation{Binary: binary, Bundle: bundle}, nil
	}

	binary, err := findFirstFileWithNames(baseDir, []string{"GeometryDash.exe", "Geometry Dash.exe"})
	if err != nil {
		return geometryDashLocation{}, err
	}
	return geometryDashLocation{Binary: binary}, nil
}

func findAppBundle(root string) (string, error) {
	var bundle string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() {
			return nil
		}
		if strings.HasSuffix(d.Name(), ".app") {
			bundle = path
			return errWalkFound
		}
		return nil
	})

	if err != nil && !errors.Is(err, errWalkFound) {
		return "", err
	}
	if bundle == "" {
		return "", os.ErrNotExist
	}
	return bundle, nil
}

func copyTree(src, dest string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}

	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		if err := os.Symlink(target, dest); err != nil {
			linked := target
			if !filepath.IsAbs(linked) {
				linked = filepath.Join(filepath.Dir(src), linked)
			}
			if linkedInfo, statErr := os.Lstat(linked); statErr == nil {
				if linkedInfo.IsDir() {
					return copyTree(linked, dest)
				}
				return copyFile(linked, dest, linkedInfo.Mode())
			}
			return err
		}
		return nil
	}

	if info.IsDir() {
		perm := info.Mode().Perm()
		if perm == 0 {
			perm = 0o755
		}
		if err := os.MkdirAll(dest, perm); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := copyTree(filepath.Join(src, entry.Name()), filepath.Join(dest, entry.Name())); err != nil {
				return err
			}
		}
		return nil
	}

	perm := info.Mode()
	if perm == 0 {
		perm = 0o644
	}
	return copyFile(src, dest, perm)
}

func copyFile(src, dest string, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}

	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	if mode == 0 {
		mode = 0o644
	}

	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}

	return nil
}
