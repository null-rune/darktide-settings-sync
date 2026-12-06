package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const settingsFileName = "user_settings.config"

type InstallationSource struct {
	Platform string
	Path     string
}

// DetectSettingsFiles finds the Darktide settings files of the Steam and Microsoft Store versions.
func DetectSettingsFiles() []InstallationSource {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return nil
	}
	candidates := []InstallationSource{
		{"Steam", filepath.Join(appData, "Fatshark", "Darktide", settingsFileName)},
		{"Microsoft Store / Xbox", filepath.Join(appData, "Fatshark", "MicrosoftStore", "Darktide", settingsFileName)},
	}
	var found []InstallationSource
	for _, c := range candidates {
		if fileExists(c.Path) {
			found = append(found, c)
		}
	}
	return found
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// CreateAutoBackup copies the active settings file to "<name>.<timestamp>.bak" next to it.
func CreateAutoBackup(activeFilePath string) (string, error) {
	if !fileExists(activeFilePath) {
		return "", fmt.Errorf("settings file not found: %s", activeFilePath)
	}
	dir := filepath.Dir(activeFilePath)
	base := filepath.Base(activeFilePath)
	stamp := time.Now().Format("20060102_150405")
	backupPath := filepath.Join(dir, fmt.Sprintf("%s.%s.bak", base, stamp))
	// Two backups in the same second must not overwrite each other.
	for i := 2; fileExists(backupPath); i++ {
		backupPath = filepath.Join(dir, fmt.Sprintf("%s.%s_%d.bak", base, stamp, i))
	}
	if err := CopyFile(activeFilePath, backupPath); err != nil {
		return "", fmt.Errorf("could not create backup: %w", err)
	}
	return backupPath, nil
}

// ExportBackup writes a copy of the active file to a destination of the user's choice.
func ExportBackup(activeFilePath, targetFilePath string) error {
	return CopyFile(activeFilePath, targetFilePath)
}

func CopyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Backup is a backup file sitting next to the active settings file.
type Backup struct {
	Path    string
	ModTime time.Time
	Size    int64
}

// ListBackups returns the backups of activePath (any "<name>*.bak" in its folder), newest first.
func ListBackups(activePath string) ([]Backup, error) {
	dir := filepath.Dir(activePath)
	base := strings.ToLower(filepath.Base(activePath))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []Backup
	for _, e := range entries {
		name := strings.ToLower(e.Name())
		if e.IsDir() || !strings.HasPrefix(name, base) || !strings.HasSuffix(name, ".bak") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, Backup{Path: filepath.Join(dir, e.Name()), ModTime: info.ModTime(), Size: info.Size()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModTime.After(out[j].ModTime) })
	return out, nil
}

// RestoreBackup puts a backup back in place. The current file is backed up first,
// so a restore can itself be undone; that safety backup's path is returned.
func RestoreBackup(backupPath, activePath string) (string, error) {
	if _, err := LoadConfigFile(backupPath); err != nil {
		return "", fmt.Errorf("that backup is not a readable settings file: %w", err)
	}
	safety := ""
	if fileExists(activePath) {
		var err error
		if safety, err = CreateAutoBackup(activePath); err != nil {
			return "", err
		}
	}
	data, err := os.ReadFile(backupPath)
	if err != nil {
		return "", err
	}
	return safety, writeFileAtomic(activePath, data)
}

// writeFileAtomic writes to a temp file and renames it over path, so a crash
// mid-write can never leave a half-written settings file behind.
func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// IsDarktideRunning reports whether the game is running. Darktide rewrites
// user_settings.config while running and on exit, which would undo an import.
func IsDarktideRunning() bool {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snap)

	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	for err = windows.Process32First(snap, &pe); err == nil; err = windows.Process32Next(snap, &pe) {
		if strings.EqualFold(windows.UTF16ToString(pe.ExeFile[:]), "Darktide.exe") {
			return true
		}
	}
	return false
}
