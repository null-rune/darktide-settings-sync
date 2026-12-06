# Warhammer 40,000: Darktide - Mod Settings Sync

A small Windows app for copying a friend's Darktide **mod settings** into your own game, mod by mod, without touching your graphics, audio, keybindings or any mod you didn't pick.

It is a single `.exe` (about 7 MB). Nothing to install, and no runtime needed.

---

## Using it

1. Download `darktide-settings-sync.exe` from the **[latest release](https://github.com/null-rune/darktide-settings-sync/releases/latest)** and run it. It finds your Darktide settings automatically (Steam or Microsoft Store / Xbox).
2. Get your friend's settings. Any of these works:
   - **Drag** their `user_settings.config` onto the window, or onto the `.exe` itself.
   - **Ctrl+O** to open it.
   - If they pasted the text in chat, copy it and press **Ctrl+Shift+V**.
3. The list shows each of their mods compared with yours:
   - **Different**: you both have it and the settings differ. These are ticked for you.
   - **You don't have it**: you have no settings for this mod. Tick it if you want their setup for when you install it.
   - **Same as yours**: nothing to import. Hidden unless you pick "All mods".

   Click any mod to see exactly which settings would change (yours → theirs).
4. Click **Import**. Your current file is backed up first. You can undo straight from the confirmation, or later with **Backups > Undo last import**.

Close Darktide before importing. The game saves its settings when it exits, which would overwrite the import, so the app warns you if the game is running.

### Sharing your own settings

**File > Share my mod settings** saves a file containing only your mod settings (no graphics, hardware or account details) for you to send to a friend. **File > Copy my mod settings to clipboard** does the same through the clipboard.

### Backups

- A timestamped backup (`user_settings.config.YYYYMMDD_HHMMSS.bak`) is made next to your settings before every import or restore.
- **Backups > Restore a backup** lists them and puts one back. The file being replaced is backed up first too, so a restore can itself be undone.
- **Backups > Back up my settings now** (Ctrl+B) and **Save a copy of my settings** are there whenever you want them.

### Where the settings live

| Version | Path |
| :--- | :--- |
| Steam | `%APPDATA%\Fatshark\Darktide\user_settings.config` |
| Microsoft Store / Xbox | `%APPDATA%\Fatshark\MicrosoftStore\Darktide\user_settings.config` |

Use **Browse** next to "My settings" for any other location.

---

## Building from source

Needs [Go 1.24+](https://go.dev/) on Windows. No C compiler is needed; the UI uses native Win32 controls through [tailscale/walk](https://github.com/tailscale/walk).

```cmd
build.bat
```

or

```cmd
go build -trimpath -ldflags "-s -w -H windowsgui" -o darktide-settings-sync.exe .
```

Run the tests with `go test ./...`. They include a byte-for-byte save round trip of a real 14,000-line settings file.

### Icon, manifest and version info

These are compiled into `rsrc_windows_amd64.syso`, which is checked in, so a plain `go build` picks them up. To change them, edit `winres/` and rebuild the `.syso` with `windres` (from MSYS2 / MinGW-w64):

```cmd
go run ./winres/genicon
cd winres && windres -i app.rc -o ../rsrc_windows_amd64.syso -O coff --target=pe-x86-64
```

The manifest enables modern (v6) common controls and per-monitor DPI awareness. Without it the window renders in the old Windows 95 style.

---

## License

MIT. See [LICENSE](LICENSE).
