package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/tailscale/walk"
	d "github.com/tailscale/walk/declarative"
	"github.com/tailscale/win"
	"golang.org/x/sys/windows"
)

const appTitle = "Darktide Mod Settings Sync"

// version is set at build time with -ldflags "-X main.version=v1.2.3".
var version = "dev"

const helpText = `How to copy a friend's mod settings:

1.  Get your friend's settings file. It's called user_settings.config and lives in
    %APPDATA%\Fatshark\Darktide
    (They can also use File > Share my mod settings to send only the mod part.)

2.  Drop the file anywhere on this window, or press Ctrl+O to open it.
    If they pasted its text in chat, copy it and press Ctrl+Shift+V.

3.  Tick the mods you want and click Import.

Only the ticked mods change. Your graphics, audio, keybindings and every
other mod stay exactly as they are, and your current settings are backed up
before anything is written (Backups > Restore a backup).`

// Filters for the mod list.
const (
	showDiffering = iota // different + not installed
	showAll
	showChanged
	showNotInstalled
)

var showOptions = []string{"Different from mine", "All mods", "Only mods I have", "Only mods I don't have"}

type modRow struct {
	*ModComparison
	checked bool
}

// modModel feeds the mod list. rows is the filtered, sorted view of all.
type modModel struct {
	walk.TableModelBase
	walk.SorterBase
	all, rows []*modRow
	query     string
	show      int
	sortCol   int
	sortOrder walk.SortOrder
	onChecked func()
}

func (m *modModel) RowCount() int { return len(m.rows) }

func (m *modModel) Value(row, col int) interface{} {
	r := m.rows[row]
	switch col {
	case 0:
		return r.Name
	case 1:
		return r.Status.String()
	case 2:
		return changeSummary(r.ModComparison)
	}
	return ""
}

func (m *modModel) Checked(row int) bool { return m.rows[row].checked }

func (m *modModel) SetChecked(row int, checked bool) error {
	m.rows[row].checked = checked
	if m.onChecked != nil {
		m.onChecked()
	}
	return nil
}

func (m *modModel) Sort(col int, order walk.SortOrder) error {
	m.sortCol, m.sortOrder = col, order
	sort.SliceStable(m.rows, func(i, j int) bool {
		a, b := m.rows[i], m.rows[j]
		var less bool
		switch col {
		case 1:
			if a.Status == b.Status {
				less = strings.ToLower(a.Name) < strings.ToLower(b.Name)
			} else {
				less = a.Status < b.Status
			}
		case 2:
			less = len(a.Changes) < len(b.Changes)
		default:
			less = strings.ToLower(a.Name) < strings.ToLower(b.Name)
		}
		if order == walk.SortDescending {
			return !less
		}
		return less
	})
	return m.SorterBase.Sort(col, order)
}

func (m *modModel) visible(r *modRow) bool {
	if m.query != "" && !strings.Contains(strings.ToLower(r.Name), m.query) {
		return false
	}
	switch m.show {
	case showDiffering:
		return r.Status != StatusSame
	case showChanged:
		return r.Status == StatusChanged
	case showNotInstalled:
		return r.Status == StatusNotInstalled
	}
	return true
}

func (m *modModel) refilter() {
	m.rows = m.rows[:0]
	for _, r := range m.all {
		if m.visible(r) {
			m.rows = append(m.rows, r)
		}
	}
	m.PublishRowsReset()
	m.Sort(m.sortCol, m.sortOrder)
}

func (m *modModel) setAllVisible(checked bool) {
	for _, r := range m.rows {
		r.checked = checked
	}
	m.PublishRowsChanged(0, len(m.rows)-1)
	if m.onChecked != nil {
		m.onChecked()
	}
}

func (m *modModel) selected() []*modRow {
	var out []*modRow
	for _, r := range m.all {
		if r.checked {
			out = append(out, r)
		}
	}
	return out
}

func changeSummary(c *ModComparison) string {
	switch c.Status {
	case StatusSame:
		return ""
	case StatusNotInstalled:
		return plural(c.Settings, "setting")
	}
	return plural(len(c.Changes), "change")
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

type app struct {
	mw          *walk.MainWindow
	installCB   *walk.ComboBox
	sourceLE    *walk.LineEdit
	searchLE    *walk.LineEdit
	showCB      *walk.ComboBox
	table       *walk.TableView
	preview     *walk.TextEdit
	countLabel  *walk.Label
	summary     *walk.Label
	importBtn   *walk.PushButton
	undoAction  *walk.Action
	shareAction *walk.Action

	installs   []InstallationSource
	activePath string
	active     *ConfigFile
	source     *ConfigFile
	sourceName string
	lastBackup string // backup made by the last import, for Undo
	model      *modModel
	ready      bool // false while the window is being built; handlers must not run yet
}

func main() {
	walkApp, err := walk.InitApp()
	if err != nil {
		walk.MsgBox(nil, appTitle, err.Error(), walk.MsgBoxIconError)
		return
	}
	a := &app{model: &modModel{}}
	a.model.onChecked = a.updateCounts
	if err := a.create(); err != nil {
		walk.MsgBox(nil, appTitle, "Could not open the window: "+err.Error(), walk.MsgBoxIconError)
		return
	}
	a.start()
	walkApp.Run()
}

func (a *app) create() error {
	bold := d.Font{Family: "Segoe UI", PointSize: 9, Bold: true}
	ctrl := func(k walk.Key) d.Shortcut { return d.Shortcut{Modifiers: walk.ModControl, Key: k} }
	ctrlShift := func(k walk.Key) d.Shortcut { return d.Shortcut{Modifiers: walk.ModControl | walk.ModShift, Key: k} }

	return d.MainWindow{
		AssignTo:    &a.mw,
		Title:       appTitle,
		Size:        d.Size{Width: 1080, Height: 700},
		MinSize:     d.Size{Width: 760, Height: 480},
		Layout:      d.VBox{Margins: d.Margins{Left: 12, Top: 10, Right: 12, Bottom: 12}, Spacing: 8},
		OnDropFiles: a.onDropFiles,
		MenuItems: []d.MenuItem{
			d.Menu{Text: "&File", Items: []d.MenuItem{
				d.Action{Text: "&Open friend's settings...", Shortcut: ctrl(walk.KeyO), OnTriggered: a.browseSource},
				d.Action{Text: "&Paste friend's settings", Shortcut: ctrlShift(walk.KeyV), OnTriggered: a.pasteSource},
				d.Separator{},
				d.Action{AssignTo: &a.shareAction, Text: "&Share my mod settings...", Shortcut: ctrl(walk.KeyE), OnTriggered: a.shareMine},
				d.Action{Text: "&Copy my mod settings to clipboard", Shortcut: ctrlShift(walk.KeyC), OnTriggered: a.copyMine},
				d.Separator{},
				d.Action{Text: "Choose my settings &file...", OnTriggered: a.browseActive},
				d.Separator{},
				d.Action{Text: "E&xit", OnTriggered: func() { a.mw.Close() }},
			}},
			d.Menu{Text: "&Backups", Items: []d.MenuItem{
				d.Action{Text: "&Back up my settings now", Shortcut: ctrl(walk.KeyB), OnTriggered: a.backupNow},
				d.Action{Text: "&Restore a backup...", Shortcut: ctrl(walk.KeyR), OnTriggered: a.restoreDialog},
				d.Action{AssignTo: &a.undoAction, Text: "&Undo last import", Shortcut: ctrl(walk.KeyZ), Enabled: false, OnTriggered: a.undoImport},
				d.Separator{},
				d.Action{Text: "Save a &copy of my settings...", OnTriggered: a.saveCopy},
				d.Action{Text: "&Open settings folder", OnTriggered: a.openFolder},
			}},
			d.Menu{Text: "&Help", Items: []d.MenuItem{
				d.Action{Text: "&How to use", Shortcut: d.Shortcut{Key: walk.KeyF1}, OnTriggered: func() { a.table.SetCurrentIndex(-1); a.updatePreview() }},
				d.Action{Text: "&About", OnTriggered: a.about},
			}},
		},
		Children: []d.Widget{
			d.Composite{
				Layout: d.HBox{MarginsZero: true, Spacing: 6},
				Children: []d.Widget{
					d.Label{Text: "My settings:", Font: bold, MinSize: d.Size{Width: 120}},
					d.ComboBox{AssignTo: &a.installCB, StretchFactor: 1, OnCurrentIndexChanged: a.onInstallChanged},
					d.PushButton{Text: "Browse...", OnClicked: a.browseActive, ToolTipText: "Pick your user_settings.config yourself"},
				},
			},
			d.Composite{
				Layout: d.HBox{MarginsZero: true, Spacing: 6},
				Children: []d.Widget{
					d.Label{Text: "Friend's settings:", Font: bold, MinSize: d.Size{Width: 120}},
					d.LineEdit{AssignTo: &a.sourceLE, StretchFactor: 1, ReadOnly: true, CueBanner: "Drop your friend's user_settings.config on this window, or click Open"},
					d.PushButton{Text: "Open...", OnClicked: a.browseSource, ToolTipText: "Open a settings file (Ctrl+O)"},
					d.PushButton{Text: "Paste", OnClicked: a.pasteSource, ToolTipText: "Use settings text copied from a chat (Ctrl+Shift+V)"},
				},
			},
			d.HSplitter{
				HandleWidth: 8,
				Children: []d.Widget{
					d.Composite{
						StretchFactor: 3,
						Layout:        d.VBox{MarginsZero: true, Spacing: 6},
						Children: []d.Widget{
							d.Composite{
								Layout: d.HBox{MarginsZero: true, Spacing: 6},
								Children: []d.Widget{
									d.LineEdit{AssignTo: &a.searchLE, CueBanner: "Search mods", OnTextChanged: a.onFilterChanged},
									d.ComboBox{AssignTo: &a.showCB, Model: showOptions, CurrentIndex: showDiffering, OnCurrentIndexChanged: a.onFilterChanged},
								},
							},
							d.TableView{
								AssignTo:            &a.table,
								Model:               a.model,
								CheckBoxes:          true,
								AlternatingRowBG:    true,
								LastColumnStretched: true,
								Columns: []d.TableViewColumn{
									{Title: "Mod", Width: 260},
									{Title: "Compared to mine", Width: 140},
									{Title: "Changes", Width: 110},
								},
								StyleCell:             a.styleCell,
								OnCurrentIndexChanged: a.updatePreview,
								OnItemActivated:       a.toggleCurrent,
							},
							d.Composite{
								Layout: d.HBox{MarginsZero: true, Spacing: 6},
								Children: []d.Widget{
									d.PushButton{Text: "Tick all shown", OnClicked: func() { a.model.setAllVisible(true) }},
									d.PushButton{Text: "Untick all shown", OnClicked: func() { a.model.setAllVisible(false) }},
									d.HSpacer{},
									d.Label{AssignTo: &a.countLabel},
								},
							},
						},
					},
					d.Composite{
						StretchFactor: 2,
						Layout:        d.VBox{MarginsZero: true},
						Children: []d.Widget{
							d.TextEdit{
								AssignTo: &a.preview,
								ReadOnly: true,
								VScroll:  true,
								Font:     d.Font{Family: "Consolas", PointSize: 10},
							},
						},
					},
				},
			},
			d.Composite{
				Layout: d.HBox{MarginsZero: true, Spacing: 8},
				Children: []d.Widget{
					d.Label{AssignTo: &a.summary, EllipsisMode: d.EllipsisEnd},
					d.PushButton{AssignTo: &a.importBtn, Text: "Import", MinSize: d.Size{Width: 180}, Enabled: false, OnClicked: a.importSelected},
				},
			},
		},
	}.Create()
}

func (a *app) start() {
	a.ready = true
	// walk always creates a toolbar; an empty one still covers the top of the window.
	a.mw.ToolBar().SetVisible(false)
	if icon, err := walk.Resources.Icon("APP"); err == nil {
		a.mw.SetIcon(icon)
	}

	a.installs = DetectSettingsFiles()
	a.refreshInstallCombo(0)

	if len(os.Args) > 1 {
		a.loadSourceFile(os.Args[1])
	} else {
		a.updatePreview()
	}
	a.updateCounts()
}

// ---- my settings ----

func (a *app) refreshInstallCombo(index int) {
	var items []string
	for _, in := range a.installs {
		items = append(items, fmt.Sprintf("%s  -  %s", in.Platform, in.Path))
	}
	if len(items) == 0 {
		a.installCB.SetModel([]string{"Darktide's settings were not found. Click Browse to pick your user_settings.config."})
		a.installCB.SetCurrentIndex(0)
		a.setActive("")
		return
	}
	a.installCB.SetModel(items)
	a.installCB.SetCurrentIndex(index) // triggers onInstallChanged
	a.onInstallChanged()
}

func (a *app) onInstallChanged() {
	if !a.ready {
		return
	}
	i := a.installCB.CurrentIndex()
	if i < 0 || i >= len(a.installs) {
		return
	}
	if a.installs[i].Path != a.activePath {
		a.setActive(a.installs[i].Path)
	}
}

func (a *app) browseActive() {
	dlg := walk.FileDialog{
		Title:  "Choose your user_settings.config",
		Filter: "Darktide settings (*.config)|*.config|All files (*.*)|*.*",
	}
	if a.activePath != "" {
		dlg.InitialDirPath = filepath.Dir(a.activePath)
	} else if ad := os.Getenv("APPDATA"); ad != "" {
		dlg.InitialDirPath = filepath.Join(ad, "Fatshark")
	}
	if ok, _ := dlg.ShowOpen(a.mw); !ok {
		return
	}
	for i, in := range a.installs {
		if strings.EqualFold(in.Path, dlg.FilePath) {
			a.refreshInstallCombo(i)
			return
		}
	}
	a.installs = append(a.installs, InstallationSource{Platform: "Custom", Path: dlg.FilePath})
	a.refreshInstallCombo(len(a.installs) - 1)
}

// setActive loads the user's own settings file. On failure the previous file stays active.
func (a *app) setActive(path string) {
	if path == "" {
		a.activePath, a.active = "", nil
		a.recompare()
		return
	}
	cfg, err := LoadConfigFile(path)
	if err != nil {
		a.errorBox("Couldn't read your settings", fmt.Sprintf("%s\n\n%v", path, err))
		return
	}
	a.activePath, a.active = path, cfg
	a.recompare()
}

func (a *app) reloadActive() {
	if a.activePath != "" {
		a.setActive(a.activePath)
	}
}

// ---- friend's settings ----

func (a *app) onDropFiles(files []string) {
	if len(files) > 0 {
		a.loadSourceFile(files[0])
	}
}

func (a *app) browseSource() {
	dlg := walk.FileDialog{
		Title:          "Open your friend's settings",
		Filter:         "Darktide settings (*.config, *.txt)|*.config;*.txt;*.bak|All files (*.*)|*.*",
		InitialDirPath: downloadsDir(),
	}
	if ok, _ := dlg.ShowOpen(a.mw); ok {
		a.loadSourceFile(dlg.FilePath)
	}
}

func (a *app) loadSourceFile(path string) {
	cfg, err := LoadConfigFile(path)
	if err != nil {
		a.errorBox("That file couldn't be read", fmt.Sprintf("%s\n\nIt doesn't look like a Darktide settings file:\n%v", path, err))
		return
	}
	a.setSource(cfg, path)
}

func (a *app) pasteSource() {
	text, err := walk.Clipboard().Text()
	if err != nil || strings.TrimSpace(text) == "" {
		a.infoBox("Nothing to paste", "Copy the text of your friend's settings file first, then paste it here.")
		return
	}
	cfg, err := ParseConfigFile(strings.TrimPrefix(text, "\ufeff"))
	if err != nil {
		a.errorBox("That text isn't a settings file", "The clipboard doesn't contain Darktide settings:\n"+err.Error())
		return
	}
	a.setSource(cfg, "Pasted from the clipboard")
	// If the search box had focus, the shortcut's keystroke can also paste the
	// whole file into it. Clear it once that queued paste has landed.
	a.mw.Synchronize(a.clearSearch)
}

func (a *app) setSource(cfg *ConfigFile, name string) {
	if len(NewModSettingsService().GetMods(cfg)) == 0 {
		a.errorBox("No mod settings in this file", name+"\n\ncontains no mods_settings section, so there is nothing to import.")
		return
	}
	a.source, a.sourceName = cfg, name
	a.sourceLE.SetText(name)
	a.clearSearch()
	// A new friend's file starts with a fresh selection.
	a.model.all = nil
	a.recompare()
	a.mw.SetTitle(appTitle + "  -  " + filepath.Base(name))
}

// recompare rebuilds the mod list, keeping ticks for mods that still differ.
func (a *app) recompare() {
	prev := map[string]bool{}
	for _, r := range a.model.all {
		prev[r.Name] = r.checked
	}
	firstLoad := len(a.model.all) == 0

	a.model.all = nil
	if a.source != nil {
		active := a.active
		if active == nil {
			active = &ConfigFile{}
		}
		for _, c := range CompareMods(active, a.source) {
			r := &modRow{ModComparison: c}
			switch {
			case c.Status == StatusSame:
				r.checked = false
			case firstLoad:
				// Default: take their settings for mods we share; mods we don't
				// have are opt-in.
				r.checked = c.Status == StatusChanged
			default:
				r.checked = prev[c.Name]
			}
			a.model.all = append(a.model.all, r)
		}
	}
	a.model.refilter()
	a.updateCounts()
	a.updatePreview()
}

// ---- list ----

func (a *app) onFilterChanged() {
	if !a.ready {
		return
	}
	a.model.query = strings.ToLower(strings.TrimSpace(a.searchLE.Text()))
	a.model.show = a.showCB.CurrentIndex()
	a.model.refilter()
	a.updateCounts()
	a.updatePreview()
}

func (a *app) toggleCurrent() {
	if !a.ready {
		return
	}
	i := a.table.CurrentIndex()
	if i >= 0 && i < len(a.model.rows) {
		a.model.rows[i].checked = !a.model.rows[i].checked
		a.model.PublishRowChanged(i)
		a.updateCounts()
	}
}

var (
	colorChanged      = walk.RGB(0, 95, 184)
	colorNotInstalled = walk.RGB(176, 96, 0)
	colorSame         = walk.RGB(128, 128, 128)
)

func (a *app) styleCell(style *walk.CellStyle) {
	row := style.Row()
	if row < 0 || row >= len(a.model.rows) {
		return
	}
	r := a.model.rows[row]
	if r.Status == StatusSame {
		style.TextColor = colorSame
		return
	}
	if style.Col() == 1 {
		if r.Status == StatusChanged {
			style.TextColor = colorChanged
		} else {
			style.TextColor = colorNotInstalled
		}
	}
}

func (a *app) updateCounts() {
	if !a.ready {
		return
	}
	sel := a.model.selected()
	n := len(sel)

	switch {
	case a.source == nil:
		a.countLabel.SetText("")
	default:
		hidden := n
		for _, r := range a.model.rows {
			if r.checked {
				hidden--
			}
		}
		text := fmt.Sprintf("%d shown, %d ticked", len(a.model.rows), n)
		if hidden > 0 {
			// Ticks on rows hidden by the search/filter still get imported; say so.
			text += fmt.Sprintf(" (%d not shown)", hidden)
		}
		a.countLabel.SetText(text)
	}

	a.importBtn.SetEnabled(n > 0 && a.active != nil)
	if n == 0 {
		a.importBtn.SetText("Import")
	} else {
		a.importBtn.SetText("Import " + plural(n, "mod"))
	}

	a.shareAction.SetEnabled(a.active != nil)
	a.summary.SetText(a.summaryText())
}

func (a *app) summaryText() string {
	var parts []string
	if a.active == nil {
		parts = append(parts, "Your settings file isn't loaded.")
	} else {
		parts = append(parts, fmt.Sprintf("You have settings for %s.", plural(len(NewModSettingsService().GetMods(a.active)), "mod")))
	}
	if a.source != nil {
		var changed, missing, same int
		for _, r := range a.model.all {
			switch r.Status {
			case StatusChanged:
				changed++
			case StatusNotInstalled:
				missing++
			case StatusSame:
				same++
			}
		}
		parts = append(parts, fmt.Sprintf("Friend's file: %d different, %d you don't have, %d same as yours.", changed, missing, same))
	}
	return strings.Join(parts, "   ")
}

// ---- preview ----

func (a *app) updatePreview() {
	if !a.ready {
		return
	}
	i := a.table.CurrentIndex()
	var text string
	switch {
	case i >= 0 && i < len(a.model.rows):
		text = describeMod(a.model.rows[i].ModComparison)
	case a.source != nil && len(a.model.rows) == 0 && len(a.model.all) > 0 && a.model.show == showDiffering && a.model.query == "":
		text = "Your settings already match your friend's for every mod in their file.\r\n\r\nNothing to import."
	case a.source != nil:
		text = "Click a mod to see exactly which of its settings would change."
	default:
		text = helpText
	}
	a.preview.SetText(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n"))
}

const maxPreviewChanges = 1500

func describeMod(c *ModComparison) string {
	var b strings.Builder
	b.WriteString(c.Name + "\n")
	b.WriteString(strings.Repeat("=", min(len([]rune(c.Name)), 60)) + "\n\n")

	switch c.Status {
	case StatusSame:
		b.WriteString("Your settings for this mod are the same as your friend's.\nImporting it would change nothing.\n")
		return b.String()
	case StatusNotInstalled:
		b.WriteString("You have no settings for this mod. Either you don't have it\n" +
			"installed, or you haven't changed any of its options yet.\n\n" +
			"Importing adds your friend's " + plural(c.Settings, "setting") + ":\n\n")
		for i, ch := range c.Changes {
			if i == maxPreviewChanges {
				fmt.Fprintf(&b, "... and %d more\n", len(c.Changes)-i)
				break
			}
			fmt.Fprintf(&b, "  %s = %s\n", ch.Path, ch.Theirs)
		}
		return b.String()
	}

	fmt.Fprintf(&b, "Importing changes %s:\n\n", plural(len(c.Changes), "setting"))
	for i, ch := range c.Changes {
		if i == maxPreviewChanges {
			fmt.Fprintf(&b, "... and %d more\n", len(c.Changes)-i)
			break
		}
		switch ch.Kind {
		case ChangeModified:
			fmt.Fprintf(&b, "%s\n    mine:   %s\n    theirs: %s\n\n", ch.Path, ch.Yours, ch.Theirs)
		case ChangeAdded:
			fmt.Fprintf(&b, "%s   (new)\n    theirs: %s\n\n", ch.Path, ch.Theirs)
		case ChangeRemoved:
			fmt.Fprintf(&b, "%s   (they don't have it, so it's removed)\n    mine:   %s\n\n", ch.Path, ch.Yours)
		}
	}
	return b.String()
}

// ---- import ----

func (a *app) importSelected() {
	sel := a.model.selected()
	if len(sel) == 0 || a.active == nil || a.source == nil {
		return
	}

	for IsDarktideRunning() {
		switch a.ask(walk.TaskDialogSystemIconWarning, "Close Darktide first",
			"Darktide is running. The game saves its settings when it closes, which would overwrite the mod settings you import.\n\nClose the game, then click Try again.",
			"", "Try again", "Import anyway") {
		case 0:
			continue
		case 1:
		default:
			return
		}
		break
	}

	var names, missing []string
	for _, r := range sel {
		names = append(names, r.Name)
		if r.Status == StatusNotInstalled {
			missing = append(missing, r.Name)
		}
	}

	content := "Your friend's settings for these mods will replace yours:\n" + bulletList(names, 12)
	if len(missing) > 0 {
		content += "\n\nYou have no settings for " + plural(len(missing), "mod") + " in this list. " +
			"Their settings are added and take effect once you install the mod."
	}
	if a.ask(walk.TaskDialogSystemIconInformation, "Import "+plural(len(sel), "mod")+"?", content,
		"Your current settings are backed up first.", "Import") != 0 {
		return
	}

	backup, err := ImportMods(a.activePath, a.source, names)
	if err != nil {
		a.errorBox("Import failed", err.Error()+"\n\nYour settings file was not changed.")
		a.reloadActive()
		return
	}
	a.lastBackup = backup
	a.undoAction.SetEnabled(true)
	a.reloadActive()
	a.summary.SetText(fmt.Sprintf("Imported %s. Backup saved as %s.", plural(len(names), "mod"), filepath.Base(backup)))

	if a.ask(walk.TaskDialogSystemIconInformation, "Done: imported "+plural(len(names), "mod"),
		"The new settings take effect the next time you start Darktide.",
		"Backup of your previous settings: "+filepath.Base(backup), "OK", "Undo") == 1 {
		a.undoImport()
	}
}

func (a *app) undoImport() {
	if a.lastBackup == "" {
		return
	}
	if _, err := RestoreBackup(a.lastBackup, a.activePath); err != nil {
		a.errorBox("Undo failed", err.Error())
		return
	}
	a.lastBackup = ""
	a.undoAction.SetEnabled(false)
	a.reloadActive()
	a.summary.SetText("Undone: your settings are back to how they were before the import.")
}

func bulletList(items []string, max int) string {
	var b strings.Builder
	for i, it := range items {
		if i == max {
			fmt.Fprintf(&b, "\n   ... and %d more", len(items)-max)
			break
		}
		b.WriteString("\n   • " + it)
	}
	return b.String()
}

// ---- backups & sharing ----

func (a *app) requireActive() bool {
	if a.activePath == "" {
		a.infoBox("No settings file", "Pick your user_settings.config first (Browse, at the top).")
		return false
	}
	return true
}

func (a *app) backupNow() {
	if !a.requireActive() {
		return
	}
	path, err := CreateAutoBackup(a.activePath)
	if err != nil {
		a.errorBox("Backup failed", err.Error())
		return
	}
	a.summary.SetText("Backed up as " + filepath.Base(path) + ".")
}

func (a *app) saveCopy() {
	if !a.requireActive() {
		return
	}
	dlg := walk.FileDialog{
		Title:    "Save a copy of your settings",
		Filter:   "Darktide settings (*.config)|*.config|All files (*.*)|*.*",
		FilePath: "user_settings " + time.Now().Format("2006-01-02") + ".config",
	}
	if ok, _ := dlg.ShowSave(a.mw); !ok {
		return
	}
	if err := ExportBackup(a.activePath, dlg.FilePath); err != nil {
		a.errorBox("Couldn't save the copy", err.Error())
		return
	}
	a.summary.SetText("Saved a copy to " + dlg.FilePath)
}

func (a *app) myModsOnly() (*ConfigFile, bool) {
	if !a.requireActive() {
		return nil, false
	}
	cfg, ok := ModsOnlyConfig(a.active)
	if !ok {
		a.infoBox("No mod settings", "Your settings file has no mod settings to share yet.")
	}
	return cfg, ok
}

func (a *app) shareMine() {
	cfg, ok := a.myModsOnly()
	if !ok {
		return
	}
	dlg := walk.FileDialog{
		Title:    "Share my mod settings",
		Filter:   "Darktide settings (*.config)|*.config",
		FilePath: filepath.Join(desktopDir(), "my mod settings.config"),
	}
	if ok, _ := dlg.ShowSave(a.mw); !ok {
		return
	}
	path := dlg.FilePath
	if filepath.Ext(path) == "" {
		path += ".config"
	}
	if err := os.WriteFile(path, []byte(cfg.Serialize()), 0644); err != nil {
		a.errorBox("Couldn't save the file", err.Error())
		return
	}
	a.summary.SetText("Saved your mod settings to " + path + ". Send this file to your friend.")
	revealInExplorer(path)
}

func (a *app) copyMine() {
	cfg, ok := a.myModsOnly()
	if !ok {
		return
	}
	text := strings.ReplaceAll(cfg.Serialize(), "\n", "\r\n")
	if err := walk.Clipboard().SetText(text); err != nil {
		a.errorBox("Couldn't copy", err.Error())
		return
	}
	a.summary.SetText(fmt.Sprintf("Copied your settings for %s to the clipboard. Paste them to your friend; they click Paste.",
		plural(len(NewModSettingsService().GetMods(cfg)), "mod")))
}

func (a *app) openFolder() {
	if a.requireActive() {
		revealInExplorer(a.activePath)
	}
}

func (a *app) restoreDialog() {
	if !a.requireActive() {
		return
	}
	backups, err := ListBackups(a.activePath)
	if err != nil {
		a.errorBox("Couldn't list backups", err.Error())
		return
	}
	if len(backups) == 0 {
		a.infoBox("No backups yet", "Backups are made automatically every time you import, and with Backups > Back up my settings now.")
		return
	}

	var dlg *walk.Dialog
	var tv *walk.TableView
	var restoreBtn, cancelBtn *walk.PushButton
	model := &backupModel{items: backups}
	restore := func() {
		if tv.CurrentIndex() >= 0 {
			dlg.Accept()
		}
	}

	err = d.Dialog{
		AssignTo:      &dlg,
		Title:         "Restore a backup",
		DefaultButton: &restoreBtn,
		CancelButton:  &cancelBtn,
		MinSize:       d.Size{Width: 560, Height: 380},
		Font:          d.Font{Family: "Segoe UI", PointSize: 9},
		Layout:        d.VBox{Margins: d.Margins{Left: 12, Top: 12, Right: 12, Bottom: 12}},
		Children: []d.Widget{
			d.Label{Text: "Pick a backup to put back. Your current settings are backed up first, so this can be undone too."},
			d.TableView{
				AssignTo:            &tv,
				Model:               model,
				LastColumnStretched: true,
				Columns: []d.TableViewColumn{
					{Title: "Saved", Width: 190},
					{Title: "", Width: 110},
					{Title: "File"},
				},
				OnItemActivated: restore,
			},
			d.Composite{
				Layout: d.HBox{MarginsZero: true},
				Children: []d.Widget{
					d.HSpacer{},
					d.PushButton{AssignTo: &restoreBtn, Text: "Restore", OnClicked: restore},
					d.PushButton{AssignTo: &cancelBtn, Text: "Cancel", OnClicked: func() { dlg.Cancel() }},
				},
			},
		},
	}.Create(a.mw)
	if err != nil {
		a.errorBox("Couldn't open the backup list", err.Error())
		return
	}
	tv.SetCurrentIndex(0)
	if dlg.Run() != walk.DlgCmdOK {
		return
	}
	i := tv.CurrentIndex()
	if i < 0 {
		return
	}
	b := backups[i]
	if _, err := RestoreBackup(b.Path, a.activePath); err != nil {
		a.errorBox("Restore failed", err.Error())
		return
	}
	a.lastBackup = ""
	a.undoAction.SetEnabled(false)
	a.reloadActive()
	a.summary.SetText("Restored your settings from " + b.ModTime.Format("Mon 2 Jan 2006, 15:04") + ".")
}

type backupModel struct {
	walk.TableModelBase
	items []Backup
}

func (m *backupModel) RowCount() int { return len(m.items) }

func (m *backupModel) Value(row, col int) interface{} {
	b := m.items[row]
	switch col {
	case 0:
		return b.ModTime.Format("Mon 2 Jan 2006, 15:04")
	case 1:
		return ago(b.ModTime)
	}
	return filepath.Base(b.Path)
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return plural(int(d.Minutes()), "minute") + " ago"
	case d < 48*time.Hour:
		return plural(int(d.Hours()), "hour") + " ago"
	}
	return plural(int(d.Hours()/24), "day") + " ago"
}

func (a *app) about() {
	a.ask(walk.TaskDialogSystemIconInformation, appTitle+" "+version,
		"Copy your friends' Darktide mod settings without touching your graphics, audio or keybindings.\n\n"+
			`<a href="https://github.com/null-rune/darktide-settings-sync">github.com/null-rune/darktide-settings-sync</a>`,
		"", "OK")
}

// ---- dialogs & shell helpers ----

// ask shows a task dialog with the given buttons plus Cancel. It returns the
// index of the button clicked, or -1 for Cancel/Escape.
func (a *app) ask(icon walk.TaskDialogSystemIcon, instruction, content, footer string, buttons ...string) int {
	choice := -1
	opts := walk.TaskDialogOpts{
		Owner:           a.mw,
		Title:           appTitle,
		IconSystem:      icon,
		Instruction:     instruction,
		Content:         content,
		Footer:          footer,
		AllowHyperlinks: true,
		CommonButtons:   win.TDCBF_CANCEL_BUTTON,
	}
	if len(buttons) == 1 && buttons[0] == "OK" {
		opts.CommonButtons = win.TDCBF_OK_BUTTON
		buttons = nil
		choice = 0
	}
	for i, text := range buttons {
		opts.CustomButtons = append(opts.CustomButtons, walk.TaskDialogCustomButton{MainText: text, Default: i == 0})
	}
	for i := range opts.CustomButtons {
		i := i
		opts.CustomButtons[i].Clicked().Attach(func() bool {
			choice = i
			return false // close the dialog
		})
	}
	td := walk.NewTaskDialog()
	td.HyperlinkClicked().Attach(func(url string) bool {
		openURL(url)
		return true
	})
	res, err := td.Show(opts)
	if err != nil {
		walk.MsgBox(a.mw, instruction, content, walk.MsgBoxOKCancel)
		return -1
	}
	if res.Canceled && len(buttons) > 0 {
		return -1
	}
	return choice
}

func (a *app) errorBox(instruction, content string) {
	a.ask(walk.TaskDialogSystemIconError, instruction, content, "", "OK")
}

func (a *app) infoBox(instruction, content string) {
	a.ask(walk.TaskDialogSystemIconInformation, instruction, content, "", "OK")
}

func revealInExplorer(path string) {
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	_ = cmd.Start()
}

func openURL(url string) {
	if strings.HasPrefix(url, "https://") {
		_ = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url).Start()
	}
}

func downloadsDir() string {
	if p, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0); err == nil {
		return p
	}
	return ""
}

func desktopDir() string {
	if p, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0); err == nil {
		return p
	}
	return ""
}

// clearSearch empties the mod search so a newly loaded file shows its full list.
func (a *app) clearSearch() {
	if a.searchLE.Text() != "" {
		a.searchLE.SetText("") // fires onFilterChanged
	}
}
