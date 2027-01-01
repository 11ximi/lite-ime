# Changelog

## [0.3.4] - 2027-01-01

### Added
- Optional offline voice input (Settings → General → Voice Input): download the 16.9 MB `lite-asr-small-char-v1.lasr` acoustic model once (SHA-256 verified from the `asr-model-v1` release), then toggle recording from the tray menu or the global hotkey. Default hotkey is Right Ctrl (press once to start, press again to stop); it can be customized in Settings by pressing a new key combination (Esc cancels). Transcripts are committed straight into the focused app through the existing TSF `pendingCommit`/`poll_commit` path and are suppressed in password fields. The engine is a pure-Go port of lite-asr (`internal/asrlib`: Fbank, FastConformer-CTC, q8_0 weights, lite-ime 3-gram rescoring) and runs fully offline.

## [0.3.3] - 2027-01-01

### Changed
- Simplified the tray flyout menu: removed the English-mode and English-punctuation toggle rows, keeping Preferences and Quit until more tray actions are needed.

## [0.3.2] - 2027-01-01

### Fixed
- Track the small public L3 hold-out evaluation fixtures and `lccc_test.jsonl.gz` needed by `make gate`, so a clean GitHub Actions checkout runs the same accuracy gate as local. Training corpora, raw datasets and `.lm` models remain untracked.

## [0.3.1] - 2027-01-01

### Fixed
- CI now fetches the pinned `pinyin-data` / `phrase-pinyin-data` gate dictionaries with SHA-256 verification, so `make gate` runs on a clean GitHub runner. Release packaging is unchanged from 0.3.0.

## [0.3.0] - 2027-01-01

### Added
- Complete Lite-family release integration: `lite-kit/packaging` thin NSIS installer, portable ZIP, SHA256SUMS, signed MyGo update manifest/archive, and GitHub Actions CI/release workflow.
- `tools/ci` release tool: version/CHANGELOG validation, pinned model fetch with SHA-256 verification, TSF dual-architecture build, Windows packaging, and artifact collection.
- Per-user app installation under `%LOCALAPPDATA%\Programs\LiteIME` with HKCU uninstall registration, enabling signed auto-updates of app files without UAC.
- Elevated TSF sync helper (`--sync-tsf`) that refreshes System32/SysWOW64 DLLs after an update only when they differ from the installed copies.
- Repository release metadata: `LICENSE`, `THIRD_PARTY_NOTICES.txt`, `RELEASING.md`, `AGENTS.md`, release workflow, hooks, and PR/Issue templates.

### Fixed
- Windows Search/AppContainer hosts can connect to the IPC pipe again (restored AppContainer-compatible ACL; fixes 0.2.0 regression).
- Single-letter initial queries such as `l` rank common words by unigram frequency instead of sentence-start probability (`l` -> 了).
- Fuzzy pinyin input now applies user-dictionary entries learned under fuzzy-equivalent readings (`dazhi` -> 打字 when learned under `da'zi`).
- TSF auto-update consistency and per-user uninstall migration.
