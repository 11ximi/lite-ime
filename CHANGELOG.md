# Changelog

## [0.3.20] - 2027-01-02

### Changed
- 自动安装更新默认开启，与 Lite 家族其它应用保持一致；已有配置中显式保存的关闭状态保持不变。

## [0.3.19] - 2027-01-02

### Fixed
- Auto-update checks now use the shared Lite-family cadence: first check 15 seconds after startup, then every 6 hours (previously only the startup check ran because `CheckInterval` was unset).

## [0.3.18] - 2027-01-02

### Changed
- Candidate window 「清语」(Fresh) theme refined to the preferred WeChat-inspired look: selected candidate uses a solid WeChat-green pill with crisp white text (`#009D68` light / `#00A86F` dark), tighter padding/radius/spacing and no trailing dot after candidate numbers; 「经典」(Classic) and 「素墨」(Mono) are unchanged.

### Notes
- Verified with local `go vet`, `mygo vet`, full tests and Windows build; CI packages and publishes the Windows build.

## [0.3.17] - 2027-01-02

### Added
- Candidate window themes: 「清语」(Fresh, WeChat Input Method-inspired rounded card with soft green selection), 「经典」(Classic) and 「素墨」(Mono), with live preview in Settings. One shared theme registry drives the native Windows popup, fallback view and Settings preview.
- Appearance personalization: app accent color and interface font pickers alongside light/dark/system mode.
- Redesigned Settings into seven grouped pages (Pinyin & Keys, Candidates, Voice Input, Personal Dictionary, General, Appearance, About & Updates) with cross-page search (synonyms and result jump), per-item/page reset with guarded undo, and voice-model download progress/retry.
- Voice privacy controls under Settings → Voice Input: 「识别后同时复制到剪贴板」 is now opt-in and off by default.

### Changed
- Voice model download now shows a progress bar and an inline error with retry; the Voice input switch is disabled until the offline model is installed.
- Voice privacy: successful dictation no longer saves `voice-last.wav` or writes recognized text to logs (only host and character count); clipboard copy happens only when enabled.
- Reset-page undo is ignored if newer edits were made after the reset, preventing stale restores from overwriting them.

### Notes
- Verified with `go vet ./...`, `go run github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.15 vet .`, full unit tests and Windows/macOS/Linux builds; Windows real-device tray/popup rendering still awaits manual verification.

## [0.3.16] - 2027-01-02

### Fixed
- Settings and the updater now show the runtime app version instead of a compile-time constant, so 0.3.15 builds no longer report 0.3.14.
- Auto-updates now refresh `Uninstall.exe` to match the new executable, eliminating stale-version uninstallers.
- Fixed TSF DLL synchronization after auto-update/startup: the sync check now uses the real install metadata instead of an empty config, so System32/SysWOW64 copies are updated when they differ.
- Installer/uninstaller now stop LiteIME processes from recorded previous install directories and remove owned files when migrating to a different directory, preventing two-install conflicts.
- Manual update checks show feedback when automatic updates are unavailable in the build.

## [0.3.15] - 2027-01-02

### Changed
- Tray panel now uses the shared Lite-family skeleton (`lite-ui v0.11.2`): a single 「显示窗口」 row (opens the Settings window, the app's only window), the voice input toggle in the app section, and 「退出」; the duplicate 「偏好设置」 row is gone, and shortcut hints sit inside the row button so hover and click span the full row.
- Rows without an icon keep the leading icon column, so all tray labels share one left edge.

## [0.3.14] - 2027-01-02

### Added
- Voice input: press Esc while listening or recognizing to cancel without typing or writing to the clipboard.
- Voice input: successful dictation also writes the recognized text to the system clipboard, replacing its previous contents so clipboard history tools such as Lite Clip record it as the newest entry.
- Voice input: holding Right Ctrl for about 120 ms starts recording immediately, with early feedback while the microphone opens; pressing another key before releasing Right Ctrl discards only that capture.

### Changed
- Voice toast now shows 「聆听中…」 immediately while the microphone opens instead of an intermediate 「正在打开麦克风…」 message.

### Fixed
- Voice recognition is serialized and canceled results are dropped, so a canceled transcription cannot commit text or interfere with the next recording.
- TSF: the first Shift after restarting Lite IME or switching windows now reclaims focus and toggles mode; hosts that deliver only OnKeyUp are handled too, and the daemon asks the focused TSF client to refresh its host after a restart.
- Setup: TSF component sync now checks the existing installation correctly.
- Voice hotkey: multiple global hotkeys (dictation and temporary Esc cancel) can be registered and re-registered reliably.

## [0.3.13] - 2027-01-02

### Fixed
- Voice toast window no longer paints an opaque dark rectangle with a border: the native UI root is now transparent (like the candidate popup), so only the pill is visible.

## [0.3.12] - 2027-01-02

### Changed
- Voice input status is now a floating bottom-center pill (frameless, never steals focus, always on top, visible over any app) instead of a banner inside the Settings window: 「聆听中…」→「识别中…」→「完成」(auto-hides after 1.4 s), with short auto-hiding error messages (没录到声音 / 录音太短 / 没识别出文字 / 没有输入框 / 语音输入未开启).

## [0.3.11] - 2027-01-02

### Added
- Automatic punctuation: the voice component now bundles an int8-quantized ct-transformer punctuation model (294 MB fp32 → 75.5 MB int8) applied to every transcript.
- Resident voice helper (`voice-helper.exe`, built on the sherpa-onnx C API): loads the ASR + punctuation models once when recording starts (overlapped with speech, ~2.5 s), answers each utterance in ~0.1 s, and exits after 60 s idle to release the ~200 MB model memory.
- Voice package `asr-model-v4` (118 MB) replaces the 56.5 MB one-shot CLI package.

## [0.3.10] - 2027-01-02

### Fixed
- Voice/mouse commits now reach hosts without `ITfInsertAtSelection` (e.g. console hosts like OpenConsole/Tern): the TSF shim falls back to writing the commit text over the current selection range and logs why a commit was dropped.
- Daemon logs the target host (`hwnd`/app) of each voice commit.

## [0.3.9] - 2027-01-01

### Added
- Voice capture diagnostics: every capture is logged (duration, rate, RMS) and kept as `voice-last.wav` under the app data folder for troubleshooting.

### Fixed
- Clear localized messages for silent/too-short/empty voice captures instead of a raw `voice: nothing recognized` error.

## [0.3.8] - 2027-01-01

### Fixed
- Settings → Voice input description no longer claims the hotkey is Ctrl + Alt + V; it now points at the hotkey row below (default Right Ctrl, customizable).

## [0.3.7] - 2027-01-01

### Fixed
- Voice model download now honours the Windows system proxy (Internet Settings): Go's `http.ProxyFromEnvironment` ignores it, so downloads bypassed the local proxy, crawled at ~40 KB/s and hit the 20-minute timeout. The download timeout is raised to 60 minutes and the temporary archive name no longer doubles `.part`.

## [0.3.6] - 2027-01-01

### Changed
- Voice input now downloads the **Zipformer-CTC small zh INT8** model (component archive 56.5 MB, `asr-model-v3`) instead of the 222 MB Paraformer-zh package. Same 300-utterance AISHELL-1 dev subset: CER 2.27% / 2.52% / 2.95% at 1x / 1.2x / 1.35x speed (Paraformer-zh was 1.79 / 2.16 / 2.27, the in-house lite-asr was 5.58 / 6.74 / 11.98).

## [0.3.5] - 2027-01-01

### Changed
- Voice input now uses the open-source **sherpa-onnx** (v2.0.4) offline helper with the **Paraformer-zh INT8** model (Apache-2.0) instead of the in-house lite-asr model. On a 300-utterance AISHELL-1 dev subset CER drops from 5.58% to 1.79%, and at 1.35x speaking speed from 11.98% to 2.27%. The Settings download is now a ~222 MB component archive (runtime + model) extracted to `%APPDATA%\Lite IME\voice-zipformer-ctc-small\`; the bundled onnxruntime is renamed (`onnxrt128.dll`) and the helper's import patched so Windows' old System32 `onnxruntime.dll` (Windows ML, IR ≤ 10) cannot shadow it.
- Removed the in-house pure-Go ASR port (`internal/asrlib`); the hotkey, tray, TSF commit and download UX are unchanged.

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
