package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testActive = `
adapter_index = 0
mods_settings = {
	ModAlpha = {
		enabled = false
		color = [
			255
			0
			0
		]
		only_mine = 1
	}
	ModBeta = {
		volume = 5
	}
	ModDelta = {
		x = 1
	}
}
`

const testSource = `
adapter_index = 7
mods_settings = {
	ModAlpha = {
		enabled = true
		color = [
			0
			255
			0
		]
		only_theirs = "hi"
	}
	ModBeta = {
		volume = 5
	}
	ModGamma = {
		hud = {
			scale = 1.2
		}
	}
}
`

func mustParse(t *testing.T, s string) *ConfigFile {
	t.Helper()
	cfg, err := ParseConfigFile(s)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestCompareMods(t *testing.T) {
	got := CompareMods(mustParse(t, testActive), mustParse(t, testSource))
	if len(got) != 3 {
		t.Fatalf("want 3 mods, got %d", len(got))
	}
	byName := map[string]*ModComparison{}
	for _, c := range got {
		byName[c.Name] = c
	}

	alpha := byName["ModAlpha"]
	if alpha.Status != StatusChanged {
		t.Fatalf("ModAlpha status %v", alpha.Status)
	}
	kinds := map[string]ChangeKind{}
	for _, ch := range alpha.Changes {
		kinds[ch.Path] = ch.Kind
	}
	want := map[string]ChangeKind{
		"enabled": ChangeModified, "color": ChangeModified,
		"only_theirs": ChangeAdded, "only_mine": ChangeRemoved,
	}
	if len(kinds) != len(want) {
		t.Fatalf("ModAlpha changes %+v", alpha.Changes)
	}
	for p, k := range want {
		if kinds[p] != k {
			t.Errorf("%s: kind %v, want %v", p, kinds[p], k)
		}
	}
	for _, ch := range alpha.Changes {
		if ch.Path == "color" && (ch.Yours != "[255, 0, 0]" || ch.Theirs != "[0, 255, 0]") {
			t.Errorf("color shown as %q -> %q", ch.Yours, ch.Theirs)
		}
	}

	if byName["ModBeta"].Status != StatusSame {
		t.Errorf("ModBeta should be same")
	}
	g := byName["ModGamma"]
	if g.Status != StatusNotInstalled || len(g.Changes) != 1 || g.Changes[0].Path != "hud.scale" {
		t.Errorf("ModGamma: %+v", g)
	}
}

func TestImportModsAndRestore(t *testing.T) {
	dir := t.TempDir()
	active := filepath.Join(dir, settingsFileName)
	if err := os.WriteFile(active, []byte(testActive), 0644); err != nil {
		t.Fatal(err)
	}

	bak, err := ImportMods(active, mustParse(t, testSource), []string{"ModAlpha", "ModGamma"})
	if err != nil {
		t.Fatal(err)
	}

	after, err := LoadConfigFile(active)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range CompareMods(after, mustParse(t, testSource)) {
		if c.Status != StatusSame {
			t.Errorf("%s should match the source after import, is %v", c.Name, c.Status)
		}
	}
	if NewModSettingsService().GetMods(after)["ModDelta"] == nil {
		t.Error("ModDelta (not selected, not in source) was lost")
	}
	if after.Entries[0].Value.Serialize(0) != "0" {
		t.Error("adapter_index was changed by the import")
	}

	backups, err := ListBackups(active)
	if err != nil || len(backups) != 1 || backups[0].Path != bak {
		t.Fatalf("ListBackups = %v, %v", backups, err)
	}

	safety, err := RestoreBackup(bak, active)
	if err != nil {
		t.Fatal(err)
	}
	restored, _ := os.ReadFile(active)
	if string(restored) != testActive {
		t.Error("restore did not bring back the original file")
	}
	if !fileExists(safety) {
		t.Error("restore did not back up the file it replaced")
	}
	if _, err := os.Stat(active + ".tmp"); !os.IsNotExist(err) {
		t.Error("temp file left behind")
	}
}

func TestModsOnlyConfig(t *testing.T) {
	cfg, ok := ModsOnlyConfig(mustParse(t, testSource))
	if !ok || len(cfg.Entries) != 1 || cfg.Entries[0].Key != "mods_settings" {
		t.Fatalf("got %+v", cfg)
	}
	back := mustParse(t, cfg.Serialize())
	if len(NewModSettingsService().GetMods(back)) != 3 {
		t.Error("exported file does not contain all mods")
	}
}

func TestRealFileRoundTrip(t *testing.T) {
	data, err := os.ReadFile("user_settings - raph.config")
	if err != nil {
		t.Skip("sample not found")
	}
	cfg := mustParse(t, string(data))
	for _, c := range CompareMods(cfg, cfg) {
		if c.Status != StatusSame {
			t.Fatalf("%s differs from itself", c.Name)
		}
	}
	// Apart from the blank first line the game writes, saving must reproduce the file exactly.
	if cfg.Serialize() != strings.TrimLeft(string(data), "\r\n") {
		t.Fatal("serializing the sample does not reproduce it")
	}
}
