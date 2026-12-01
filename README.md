# Shalabi Search (شلبي سيرش)

Instant file and folder search for Windows. Type a few letters and every matching file and folder on all
your drives appears immediately.

بحث فوري عن الملفات والمجلدات في ويندوز: اكتب بضعة أحرف فتظهر كل الملفات والمجلدات المطابقة في جميع الأقراص مباشرة.

## Features

- Reads the NTFS Master File Table directly, so millions of files are indexed in seconds, and follows changes
  live through the NTFS change journal (USN Journal). Without administrator rights it scans folders instead.
- Search as you type, multiple words, exclusions (`!word`), exact phrases, wildcards (`*.pdf`), `ext:`, `file:`,
  `folder:`, path search and regular expressions.
- Arabic-aware matching: ignores diacritics (tashkeel) and treats أ إ آ ا, ة ه and ى ي as the same letter.
- Filters (audio, video, pictures, documents, archives, executables, folders), sortable columns, bookmarks,
  search history, CSV/TXT export.
- Preview pane (Alt+P) using the same Windows preview handlers as File Explorer.
- Options: start with Windows, tray icon, global hotkey, File Explorer folder menu, included drives,
  extra folders, excluded folders and files.
- Arabic user interface.

## Download

Get the latest version from the [Releases](../../releases) page:

- `ShalabiSearch-<version>-x64-Setup.exe` – installer
- `ShalabiSearch-<version>-x64-portable.exe` – portable program, no installation

Requires Windows 10 or 11 (64-bit).

## Installation and uninstallation

Run the installer and follow the steps (language, license, install folder, options).
To uninstall, use **Settings → Apps → Installed apps → Shalabi Search → Uninstall**, or the
"Uninstall Shalabi Search" shortcut in the Start menu. The uninstaller removes the program files, shortcuts,
the startup task and the File Explorer menu, and optionally the settings and the saved index.

## System changes

Depending on the options chosen in the installer or in **Tools → Options**, Shalabi Search may:

- create a scheduled task that starts it when you sign in ("Start with Windows"),
- add a "Search with Shalabi Search..." entry to the File Explorer folder menu,
- when running as administrator, enable the NTFS change journal (USN Journal) on a drive where it is not active,
  so the index can follow changes. This is a standard Windows feature that stays enabled.

The scheduled task and the folder menu are removed by the uninstaller.

## Privacy

This program will not transfer any information to other networked systems unless specifically requested
by the user or the person installing or operating it.

The search index (file and folder names) is stored only on your computer:
`%LOCALAPPDATA%\ShalabiSearch\index.db`, settings in `%APPDATA%\ShalabiSearch\settings.json`.

## Code signing policy

Free code signing provided by [SignPath.io](https://signpath.io), certificate by [SignPath Foundation](https://signpath.org).

Team roles:

- Committers and reviewers: [ahmedfadhlsalehhasan](https://github.com/ahmedfadhlsalehhasan)
- Approvers: [ahmedfadhlsalehhasan](https://github.com/ahmedfadhlsalehhasan)

All release binaries are built by [GitHub Actions](.github/workflows/release.yml) from the source code in this
repository. Every signing request is approved manually by an approver.

## Building from source

Requirements: Go 1.24+, `llvm-rc` and `llvm-cvtres` (package `llvm` on Ubuntu), Python 3 for the MSIX package.

```
./build.sh all
```

Output is written to `dist/`.

## License

[MIT](LICENSE)
