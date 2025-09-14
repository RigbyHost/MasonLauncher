package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io/ioutil"
	"os"
	"os/exec"
)

// App struct
type App struct {
	ctx context.Context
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

// ListServers returns list of available GDPS servers
func (a *App) ListServers() []string {
	// This should return list of server IDs from your config or API
	// For now returning some example servers
	return []string{"GDPS", "TEST", "DEMO"}
}

// Read reads console output/logs
func (a *App) Read() string {
	// This should read from a log file or buffer
	// For now returning empty string, you can implement actual logging
	return ""
}

// StartGDPS launches Geometry Dash with specified GDPS
func (a *App) StartGDPS(srvid, srvname string) error {
	// Launch Geometry Dash app
	cmd := exec.Command("open", "Geometry Dash.app")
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
	
	// Find Geometry Dash app - try different possible locations
	possiblePaths := []string{
		"Geometry Dash.app/Contents/MacOS/Geometry Dash",
		"./Geometry Dash.app/Contents/MacOS/Geometry Dash",
	}
	
	var gdPath string
	for _, path := range possiblePaths {
		if _, err := os.Stat(path); err == nil {
			gdPath = path
			break
		}
	}
	
	if gdPath == "" {
		return "", fmt.Errorf("Geometry Dash not found! Tried paths: %v", possiblePaths)
	}
	
	result := fmt.Sprintf("Found Geometry Dash at: %s\n", gdPath)
	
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
	result += a.resignApp("Geometry Dash.app")
	
	result += "Patching complete!\n"
	result += "Run the game to test. If it crashes, restore from backup.\n"
	
	return result, nil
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
	
	// Remove quarantine
	cmd := exec.Command("sudo", "xattr", "-rd", "com.apple.quarantine", appPath)
	if output, err := cmd.CombinedOutput(); err != nil {
		result += fmt.Sprintf("Quarantine removal error: %v\nOutput: %s\n", err, string(output))
	} else {
		result += "Quarantine removed\n"
	}
	
	// Remove signature
	cmd = exec.Command("codesign", "--remove-signature", appPath)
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
