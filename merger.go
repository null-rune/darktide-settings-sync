package main

import (
	"fmt"
	"os"
	"sort"
	"strings"
)

type ModSettingsService struct{}

func NewModSettingsService() *ModSettingsService {
	return &ModSettingsService{}
}

// GetMods extracts all mods configured in mods_settings
func (s *ModSettingsService) GetMods(cfg *ConfigFile) map[string]Node {
	mods := make(map[string]Node)
	if cfg == nil {
		return mods
	}

	for _, entry := range cfg.Entries {
		if entry.Key == "mods_settings" {
			if obj, ok := entry.Value.(*ObjectNode); ok {
				for _, modEntry := range obj.Entries {
					mods[modEntry.Key] = modEntry.Value
				}
			}
		}
	}
	return mods
}

// GetSortedModNames returns mod names sorted alphabetically
func (s *ModSettingsService) GetSortedModNames(mods map[string]Node) []string {
	keys := make([]string, 0, len(mods))
	for k := range mods {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// CheckMissingMods returns which selected mods do not exist in the active config
func (s *ModSettingsService) CheckMissingMods(activeCfg *ConfigFile, selectedMods []string) []string {
	activeMods := s.GetMods(activeCfg)
	var missing []string

	for _, modName := range selectedMods {
		if _, exists := activeMods[modName]; !exists {
			missing = append(missing, modName)
		}
	}
	return missing
}

// MergeModSettings copies the selected mods' settings from sourceCfg into activeCfg,
// replacing each mod's whole block. Everything outside mods_settings is untouched.
func (s *ModSettingsService) MergeModSettings(activeCfg, sourceCfg *ConfigFile, selectedMods []string) error {
	if activeCfg == nil || sourceCfg == nil {
		return fmt.Errorf("active and source configs cannot be nil")
	}

	sourceMods := s.GetMods(sourceCfg)

	var modsSection *ObjectNode
	for _, entry := range activeCfg.Entries {
		if entry.Key == "mods_settings" {
			if obj, ok := entry.Value.(*ObjectNode); ok {
				modsSection = obj
				break
			}
		}
	}
	if modsSection == nil {
		modsSection = &ObjectNode{}
		activeCfg.Entries = append(activeCfg.Entries, ObjectEntry{Key: "mods_settings", Value: modsSection})
	}

	done := make(map[string]bool, len(selectedMods))
	for _, modName := range selectedMods {
		srcNode, ok := sourceMods[modName]
		if !ok || done[modName] {
			continue
		}
		done[modName] = true

		replaced := false
		for i, entry := range modsSection.Entries {
			if entry.Key == modName {
				modsSection.Entries[i].Value = srcNode.Clone()
				replaced = true
				break
			}
		}
		if !replaced {
			modsSection.Entries = append(modsSection.Entries, ObjectEntry{
				Key:       modName,
				KeyQuoted: needsQuoting(modName),
				Value:     srcNode.Clone(),
			})
		}
	}
	return nil
}

// ImportMods backs up the settings file at activePath, merges the selected mods
// from source into it and saves it. It returns the backup's path.
func ImportMods(activePath string, source *ConfigFile, selected []string) (string, error) {
	active, err := LoadConfigFile(activePath)
	if err != nil {
		return "", fmt.Errorf("could not read your settings: %w", err)
	}
	backup, err := CreateAutoBackup(activePath)
	if err != nil {
		return "", err
	}
	if err := NewModSettingsService().MergeModSettings(active, source, selected); err != nil {
		return backup, err
	}
	if err := SaveConfigFile(activePath, active); err != nil {
		return backup, fmt.Errorf("could not save your settings: %w", err)
	}
	return backup, nil
}

func LoadConfigFile(path string) (*ConfigFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseConfigFile(strings.TrimPrefix(string(data), "\ufeff"))
}

func SaveConfigFile(path string, cfg *ConfigFile) error {
	return writeFileAtomic(path, []byte(cfg.Serialize()))
}
