package main

import (
	"fmt"
	"sort"
	"strings"
)

// ModStatus describes how a mod in a friend's file relates to the user's own settings.
type ModStatus int

const (
	StatusChanged      ModStatus = iota // both have the mod, settings differ
	StatusNotInstalled                  // the user has no settings for this mod
	StatusSame                          // settings are identical; importing does nothing
)

func (s ModStatus) String() string {
	switch s {
	case StatusChanged:
		return "Different"
	case StatusNotInstalled:
		return "You don't have it"
	case StatusSame:
		return "Same as yours"
	}
	return "?"
}

// ChangeKind says what importing does to one setting.
type ChangeKind int

const (
	ChangeModified ChangeKind = iota // value differs
	ChangeAdded                      // only the friend has this setting
	ChangeRemoved                    // only the user has this setting; importing drops it
)

// SettingChange is one leaf setting that importing a mod would change.
type SettingChange struct {
	Path   string
	Kind   ChangeKind
	Yours  string
	Theirs string
}

// ModComparison is the result of comparing one of the friend's mods with the user's.
type ModComparison struct {
	Name     string
	Status   ModStatus
	Yours    Node // nil when StatusNotInstalled
	Theirs   Node
	Changes  []SettingChange
	Settings int // number of leaf settings in the friend's block
}

// CompareMods compares every mod in source against active, sorted by name (case-insensitive).
func CompareMods(active, source *ConfigFile) []*ModComparison {
	svc := NewModSettingsService()
	yours := svc.GetMods(active)
	theirs := svc.GetMods(source)

	out := make([]*ModComparison, 0, len(theirs))
	for name, t := range theirs {
		c := &ModComparison{Name: name, Theirs: t}
		tFlat, tOrder := flattenNode(t)
		c.Settings = len(tOrder)

		y, ok := yours[name]
		if !ok {
			c.Status = StatusNotInstalled
			for _, p := range tOrder {
				c.Changes = append(c.Changes, SettingChange{Path: p, Kind: ChangeAdded, Theirs: tFlat[p]})
			}
		} else {
			c.Yours = y
			yFlat, yOrder := flattenNode(y)
			c.Changes = diffSettings(yFlat, yOrder, tFlat, tOrder)
			if len(c.Changes) == 0 {
				c.Status = StatusSame
			} else {
				c.Status = StatusChanged
			}
		}
		out = append(out, c)
	}

	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// diffSettings compares the user's flattened settings against the friend's.
func diffSettings(yFlat map[string]string, yOrder []string, tFlat map[string]string, tOrder []string) []SettingChange {
	var changes []SettingChange
	for _, p := range tOrder {
		yv, ok := yFlat[p]
		switch {
		case !ok:
			changes = append(changes, SettingChange{Path: p, Kind: ChangeAdded, Theirs: tFlat[p]})
		case yv != tFlat[p]:
			changes = append(changes, SettingChange{Path: p, Kind: ChangeModified, Yours: yv, Theirs: tFlat[p]})
		}
	}
	for _, p := range yOrder {
		if _, ok := tFlat[p]; !ok {
			changes = append(changes, SettingChange{Path: p, Kind: ChangeRemoved, Yours: yFlat[p]})
		}
	}
	return changes
}

// flattenNode turns a settings tree into "path" -> "value" pairs, keeping file order.
// Arrays of plain values (colors, resolutions) are kept together as one value.
func flattenNode(n Node) (map[string]string, []string) {
	flat := map[string]string{}
	var order []string
	var walk func(prefix string, n Node)
	walk = func(prefix string, n Node) {
		switch v := n.(type) {
		case *ObjectNode:
			if len(v.Entries) == 0 && prefix != "" {
				flat[prefix] = "{}"
				order = append(order, prefix)
				return
			}
			for _, e := range v.Entries {
				walk(joinPath(prefix, e.Key), e.Value)
			}
		case *ArrayNode:
			if inline, ok := inlineArray(v); ok {
				flat[prefix] = inline
				order = append(order, prefix)
				return
			}
			for i, e := range v.Elements {
				walk(fmt.Sprintf("%s[%d]", prefix, i+1), e)
			}
		default:
			flat[prefix] = n.Serialize(0)
			order = append(order, prefix)
		}
	}
	walk("", n)
	return flat, order
}

func joinPath(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}

func inlineArray(a *ArrayNode) (string, bool) {
	parts := make([]string, len(a.Elements))
	for i, e := range a.Elements {
		switch e.(type) {
		case *ObjectNode, *ArrayNode:
			return "", false
		}
		parts[i] = e.Serialize(0)
	}
	return "[" + strings.Join(parts, ", ") + "]", true
}

// ModsOnlyConfig returns a config holding only the mods_settings block of cfg,
// which is what a player needs to share their mod settings.
func ModsOnlyConfig(cfg *ConfigFile) (*ConfigFile, bool) {
	for _, e := range cfg.Entries {
		if e.Key == "mods_settings" {
			return &ConfigFile{Entries: []ObjectEntry{{Key: e.Key, KeyQuoted: e.KeyQuoted, Value: e.Value.Clone()}}}, true
		}
	}
	return nil, false
}
