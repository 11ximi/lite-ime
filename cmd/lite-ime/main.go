package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	kitplatform "github.com/11ximi/lite-kit/platform"
	kitsetup "github.com/11ximi/lite-kit/setup"
	"github.com/11ximi/lite-ui/appkit"
	"github.com/11ximi/lite-ui/setupui"
	"github.com/11ximi/lite-ui/startupui"
	"github.com/11ximi/lite-ui/tokens"
	"github.com/11ximi/lite-ui/trayui"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/11ximi/lite-ime/internal/desktop"
	_ "github.com/11ximi/lite-ime/internal/e2e"
	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/i18n"
	"github.com/11ximi/lite-ime/internal/ipc"
	"github.com/11ximi/lite-ime/internal/model"
	"github.com/11ximi/lite-ime/internal/pinyin"
	"github.com/11ximi/lite-ime/internal/settings"
	imesetup "github.com/11ximi/lite-ime/internal/setup"
	"github.com/11ximi/lite-ime/internal/shuangpin"
	"github.com/11ximi/lite-ime/internal/userdict"
	"github.com/11ximi/lite-ime/internal/voice"
)

const (
	appName        = imesetup.AppDisplayName
	releaseURLBase = "https://github.com/11ximi/lite-ime/releases/tag/v"
)

func fmtBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func currentVersion() string {
	if v := strings.TrimSpace(mygo.App.Version()); v != "" {
		return v
	}
	return desktop.AppVersion
}

func localizedSetupText(key string) setupui.LocalizedText {
	return setupui.LocalizedText{
		EN: i18n.Translate(i18n.English, key),
		ZH: i18n.Translate(i18n.Chinese, key),
	}
}

func defaultDataDir() string {
	if dir, err := mygo.App.Path(mygo.PathUserData); err == nil && dir != "" {
		return dir
	}
	if base, err := os.UserConfigDir(); err == nil && base != "" {
		return filepath.Join(base, appName)
	}
	return "."
}

type bestEffortLogWriter struct {
	file   *os.File
	mirror io.Writer
}

func (w bestEffortLogWriter) Write(p []byte) (int, error) {
	n, err := w.file.Write(p)
	if w.mirror != nil {
		_, _ = w.mirror.Write(p)
	}
	return n, err
}

func initLogging(dataDir string) (string, func()) {
	var paths []string
	if dataDir != "" && dataDir != "." {
		_ = os.MkdirAll(dataDir, 0o700)
		paths = append(paths, filepath.Join(dataDir, "lite-ime.log"))
	}
	paths = append(paths, filepath.Join(os.TempDir(), "lite-ime.log"))

	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil && fi.Size() > 1<<20 {
			_ = os.Truncate(p, 0)
		}
		f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err == nil {
			log.SetOutput(bestEffortLogWriter{file: f, mirror: os.Stderr})
			log.SetFlags(log.LstdFlags | log.Lmicroseconds)
			return p, func() { _ = f.Close() }
		}
	}
	return "", func() {}
}

func resolveModelPath(flagPath, dataDir string) (string, []string, error) {
	if strings.TrimSpace(flagPath) != "" {
		if _, err := os.Stat(flagPath); err == nil {
			return flagPath, []string{flagPath}, nil
		}
		return "", []string{flagPath}, fmt.Errorf("%s", i18n.Tf("Model file not found: %s", flagPath))
	}
	var candidates []string
	add := func(p string) {
		if p == "" {
			return
		}
		for _, prev := range candidates {
			if prev == p {
				return
			}
		}
		candidates = append(candidates, p)
	}
	// Prefer the newest model when several versions are installed, so v5
	// remains available as a rollback without hiding a newer model.
	for _, name := range []string{"lite-ime-v10.lm", "lite-ime-v9.lm", "lite-ime-v8.lm", "lite-ime-v6.lm", "lite-ime-v5.lm", "lite-ime-v4.lm", "lite-ime-v3.lm"} {
		if exe, err := os.Executable(); err == nil {
			exeDir := filepath.Dir(exe)
			add(filepath.Join(exeDir, name))
			add(filepath.Join(exeDir, "data", name))
			parent := filepath.Dir(exeDir)
			add(filepath.Join(parent, "data", name))
			add(filepath.Join(filepath.Dir(parent), "data", name))
		}
		add(filepath.Join("data", name))
		if dataDir != "" && dataDir != "." {
			add(filepath.Join(dataDir, name))
		}
		if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
			add(filepath.Join(cfgDir, appName, name))
			add(filepath.Join(cfgDir, "lite-ime", name))
		}
	}
	for _, p := range candidates {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p, candidates, nil
		}
	}
	return "", candidates, errors.New(i18n.T("Language model lite-ime-v10.lm not found. Place it in the install folder or choose one below."))
}
func computePopupPosition(caret ipc.Rect, hasCaret bool, w, h int) (int, int) {
	var anchorX, anchorY, caretH int
	if hasCaret {
		scale := float64(caret.DPI) / 96.0
		if scale <= 0 {
			disp := mygo.Screen.DisplayNearestPoint(mygo.Point{X: caret.X, Y: caret.Y})
			scale = disp.ScaleFactor
			if scale <= 0 {
				scale = 1.0
			}
		}
		anchorX = int(float64(caret.X)/scale + 0.5)
		anchorY = int(float64(caret.Y)/scale + 0.5)
		caretH = int(float64(caret.H)/scale + 0.5)
		if caretH <= 0 {
			caretH = 22
		}
	} else {
		pt := mygo.Screen.CursorScreenPoint()
		anchorX = pt.X
		anchorY = pt.Y
		caretH = 20
	}

	disp := mygo.Screen.DisplayNearestPoint(mygo.Point{X: anchorX, Y: anchorY})
	wa := disp.WorkArea
	if wa.Width <= 0 || wa.Height <= 0 {
		wa = mygo.Screen.PrimaryDisplay().WorkArea
	}

	x := anchorX
	y := anchorY + caretH + 6
	if wa.Height > 0 && y+h > wa.Y+wa.Height-8 {
		y = anchorY - h - 8
	}
	if wa.Width > 0 {
		if x+w > wa.X+wa.Width-8 {
			x = wa.X + wa.Width - w - 8
		}
		if x < wa.X+8 {
			x = wa.X + 8
		}
	}
	if wa.Height > 0 {
		if y < wa.Y+8 {
			y = wa.Y + 8
		}
		if y+h > wa.Y+wa.Height-8 {
			y = wa.Y + wa.Height - h - 8
		}
	}
	return x, y
}

func main() {
	kitplatform.ConfigureTrayMemory(0, 0)

	ver := currentVersion()
	setupCfg := imesetup.KitConfig(ver)
	sysLangs := mygo.App.PreferredLanguages()
	i18n.SetLanguage(i18n.Resolve(i18n.System, sysLangs))

	if handled, code, err := imesetup.RunTSFSyncCLI(os.Args[0], os.Args[1:]); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		if code != 0 {
			os.Exit(code)
		}
		return
	}

	if imesetup.IsSetupInvocation(os.Args[0], os.Args[1:]) {
		relaunched, code, err := imesetup.EnsureElevatedForSetup(os.Args[0], os.Args[1:])
		if err != nil {
			showFatalDialog(i18n.T("Lite IME failed to start"), i18n.T("Administrator privileges are required to register the Windows input method service."))
			os.Exit(1)
		}
		if relaunched {
			if code != 0 {
				os.Exit(code)
			}
			return
		}
	}

	if handled, code, err := appkit.HandleSetupCLI(context.Background(), os.Args[0], os.Args[1:], appkit.SetupCLIConfig{
		KitConfig: setupCfg,
		System:    imesetup.NewSystem(setupCfg),
		BuildUI: func(opts kitsetup.Options, eng *kitsetup.Engine) setupui.Config {
			lang := i18n.Resolve(i18n.System, sysLangs)
			return setupui.Config{
				AppName:             imesetup.AppDisplayName,
				AppExeName:          imesetup.AppExeName,
				InstallDirName:      imesetup.InstallDirName,
				Version:             ver,
				FallbackIcon:        "keyboard",
				BrandIcon:           setupui.BrandBitmapIcon(desktop.AppIconPNG(), "keyboard"),
				WindowIcon:          desktop.AppIconPNG(),
				Lang:                lang,
				Options:             opts,
				Engine:              setupui.NewKitEngine(eng),
				ShowRemoveData:      true,
				SupportsSilentStart: true,
				UseHandOffUninstall: true,
				UpgradeSubtitle:     localizedSetupText(i18n.N("Registers the Windows TSF input service automatically. Your user dictionary and settings stay untouched.")),
				UninstallSubtitle:   localizedSetupText(i18n.N("Removes Lite IME, unregisters the Windows input method, and cleans shortcuts. User dictionary stays unless selected below.")),
				RemoveDataTitle:     localizedSetupText(i18n.N("Also delete user dictionary and settings")),
				RemoveDataSubtitle:  localizedSetupText(i18n.N("Removes local learned phrases, preferences, and diagnostic logs.")),
				FormatError: func(err error, lang string) string {
					var running *kitsetup.ErrProcessesRunning
					if errors.As(err, &running) {
						return i18n.Translate(lang, i18n.N("Lite IME is still running and could not be closed automatically. Close it from the tray, then try again."))
					}
					if errors.Is(err, imesetup.ErrElevationRequired) {
						return i18n.Translate(lang, i18n.N("Administrator privileges are required to register the Windows input method service."))
					}
					return ""
				},
			}
		},
	}); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		if code != 0 {
			os.Exit(code)
		}
		return
	}

	exePath, _ := os.Executable()
	baseRepair := appkit.NewRepairFuncWith(setupCfg, exePath, imesetup.NewSystem(setupCfg))
	repairInstallation := func(ctx context.Context) error {
		if err := baseRepair(ctx); err != nil {
			return err
		}
		return imesetup.RefreshUninstaller(exePath)
	}

	modelFlag := flag.String("model", "", "path to .lm binary model (auto-detected if empty)")
	endpointFlag := flag.String("endpoint", "", "override IPC pipe/socket path")
	minimized := flag.Bool("minimized", false, "start silently in system tray without opening Settings window")
	flag.Parse()
	startHidden := *minimized || kitplatform.HasMinimizedFlag(os.Args[1:])

	mygo.App.SetName(appName)
	dataDir := defaultDataDir()
	logPath, closeLog := initLogging(dataDir)
	defer closeLog()

	defer func() {
		if r := recover(); r != nil {
			stack := string(debug.Stack())
			log.Printf("lite-ime PANIC: %v\n%s", r, stack)
			showFatalDialog(i18n.T("Lite IME runtime error"), i18n.Tf("Unhandled error: %v\n\nLog file: %s", r, logPath))
			os.Exit(1)
		}
	}()

	wd, _ := os.Getwd()
	log.Printf("lite-ime starting (exe=%q wd=%q dataDir=%q minimized=%v)", exePath, wd, dataDir, startHidden)

	if !mygo.App.RequestSingleInstanceLock() {
		log.Printf("lite-ime: another instance is already running; handed over and exiting")
		return
	}
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	mygo.App.OnWindowAllClosed(func() {})

	_ = os.MkdirAll(dataDir, 0o700)

	cfgStore := settings.NewStore(dataDir)
	cfg, err := cfgStore.Load()
	if err != nil {
		log.Printf("lite-ime: warn settings %s: %v", cfgStore.Path(), err)
	}
	if runtime.GOOS == "windows" {
		readEnabled, readSilent := startupui.RegistryReader(appName)
		cfg.LaunchAtStartup, cfg.StartMinimized = readEnabled(), readSilent()
	}
	i18n.SetLanguage(i18n.Resolve(cfg.Language, sysLangs))
	appkit.ApplyThemeSource(cfg.Theme)

	udPath := filepath.Join(dataDir, "userdict.json")
	ud, err := userdict.Open(udPath)
	if err != nil {
		log.Printf("lite-ime: warn userdict %s: %v", udPath, err)
		ud, _ = userdict.Open("")
	}

	var (
		engMu     sync.RWMutex
		curScheme = shuangpin.SchemeName(cfg.Scheme)
		curFuzzy  = cfg.Fuzzy
	)

	mgr := ipc.NewManager(nil, ud)
	mgr.SetPageSize(cfg.PageSize)
	mgr.SetVertical(cfg.Vertical)
	mgr.SetPopupAppearance(int(desktop.CandidateFontPx(desktop.IndexFromFontSize(cfg.FontSize))), cfg.Theme)
	mgr.SetBehaviorOptions(cfg.CommaPeriodPage, cfg.EnglishPunctInZh, true, cfg.AppAwareMode)
	srv := ipc.NewServer(*endpointFlag, mgr)

	st := desktop.NewState()
	st.Version = ver
	st.SystemLanguages = sysLangs
	st.ApplyConfig(cfg)
	st.SystemDark = mygo.Theme.IsDark
	st.LogPath.Set(logPath)
	if ud != nil {
		st.UserWords.Set(ud.Size())
	}

	saveSettings := func() {
		next := st.ToConfig()
		if err := cfgStore.Save(next); err != nil {
			log.Printf("lite-ime: save settings failed: %v", err)
		}
	}

	attachModel := func(path string) error {
		ts := time.Now()
		m, err := model.LoadFile(path)
		if err != nil {
			return err
		}
		engMu.Lock()
		e := engine.New(m, engine.DefaultOptions())
		e.WarmUp()
		e.SetUserDict(ud)
		_ = e.SetScheme(curScheme)
		if curFuzzy {
			e.SetFuzzy(pinyin.CommonFuzzyConfig())
		}
		engMu.Unlock()

		mgr.SetEngine(e)
		verLabel := m.Meta.ModelVersion
		if verLabel == "" {
			verLabel = filepath.Base(path)
		}
		summary := fmt.Sprintf("%s (%.1f MB)", verLabel, float64(m.SizeBytes())/1024/1024)
		log.Printf("lite-ime loaded model %s (%s) in %v", path, summary, time.Since(ts).Round(time.Millisecond))
		st.ModelLoaded.Set(true)
		st.ModelError.Set("")
		st.ModelSummary.Set(summary)
		return nil
	}

	lmModelPath, searched, err := resolveModelPath(*modelFlag, dataDir)
	if err != nil {
		log.Printf("lite-ime: model auto-detect failed: %v (searched=%v)", err, searched)
		st.ModelLoaded.Set(false)
		st.ModelError.Set(err.Error())
		st.ModelSummary.Set(i18n.T("Not loaded"))
		lmModelPath = ""
	} else if err := attachModel(lmModelPath); err != nil {
		log.Printf("lite-ime: load model %s failed: %v", lmModelPath, err)
		st.ModelLoaded.Set(false)
		st.ModelError.Set(i18n.Tf("Failed to load model (%s): %v", lmModelPath, err))
		st.ModelSummary.Set(i18n.T("Load failed"))
		lmModelPath = ""
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var (
		nativePopup        *desktop.NativeCandidatePopup
		candWin            *mygo.Window
		voiceToastWin      *mygo.Window
		settingsWin        *mygo.Window
		tray               *mygo.Tray
		trayPanel          *trayui.Controller
		idleTrimmer        *kitplatform.IdleTrimmer
		toastMu            sync.Mutex
		toastTimer         *time.Timer
		badgeMu            sync.Mutex
		badgeTimer         *time.Timer
		cfgMu              sync.RWMutex
		isVertical         = cfg.Vertical
		fontIdx            = desktop.IndexFromFontSize(cfg.FontSize)
		curTheme           = cfg.Theme
		curCandidateTheme  = cfg.CandidateTheme
		voiceCopyClipboard atomic.Bool
		alive              atomic.Bool
		quitting           atomic.Bool

		// Non-Windows fallback MyGo popup state
		winVis           bool
		winX, winY       int
		canvasW, canvasH int
		lastTrayKey      string
		trayIconZh       = desktop.TrayIconPNG()
		trayIconEn       = desktop.TrayIconEnPNG()
	)

	showToast := func(msg string, isErr bool) {
		if settingsWin == nil {
			return
		}
		settingsWin.Update(func() {
			st.ToastErr.Set(isErr)
			st.Toast.Set(msg)
		})
		toastMu.Lock()
		if toastTimer != nil {
			toastTimer.Stop()
		}
		if msg != "" {
			toastTimer = time.AfterFunc(3200*time.Millisecond, func() {
				if alive.Load() && settingsWin != nil {
					settingsWin.Update(func() {
						if st.Toast.Peek() == msg {
							st.Toast.Set("")
						}
					})
				}
			})
		}
		toastMu.Unlock()
	}

	// ---- Voice input: optional offline ASR (model downloaded on demand from Settings) ----
	voiceDir := voice.VoiceDir(dataDir)
	voiceCtrl := voice.NewController(voiceDir)
	voiceReady := voice.ModelReady(voiceDir)
	st.VoiceReady.Set(voiceReady)
	if voiceReady {
		st.VoiceStatus.Set(i18n.Tf("Voice model ready (%s)", fmtBytes(voice.PackageSizeBytes)))
	}
	st.VoiceEnabled.Set(voiceReady && cfg.VoiceEnabled)
	st.VoiceCopyToClipboard.Set(cfg.VoiceCopyToClipboard)
	voiceCopyClipboard.Store(cfg.VoiceCopyToClipboard)
	voiceHotkey, hkErr := voice.ParseHotkey(cfg.VoiceHotkey)
	if hkErr != nil {
		voiceHotkey = voice.DefaultHotkey()
	}
	st.VoiceHotkey.Set(voiceHotkey.Format())

	// Floating voice status pill: bottom-center of the primary display, never
	// steals focus, auto-hides after ttl (0 = stays until the next state).
	placeVoiceToast := func() {
		if voiceToastWin == nil {
			return
		}
		wa := mygo.Screen.PrimaryDisplay().WorkArea
		if wa.Width <= 0 || wa.Height <= 0 {
			return
		}
		const tw, th = 420, 64
		x := wa.X + (wa.Width-tw)/2
		y := wa.Y + wa.Height - th - 96
		voiceToastWin.SetBounds(mygo.Rectangle{X: x, Y: y, Width: tw, Height: th})
	}

	// All window calls and timer ownership stay on the UI thread. In
	// particular, callbacks from the modifier poller must never wait for it.
	var voiceToastTimer *time.Timer
	setVoiceToast := func(kind, text string, ttl time.Duration) {
		if voiceToastTimer != nil {
			voiceToastTimer.Stop()
			voiceToastTimer = nil
		}
		st.VoiceToastKind.Set(kind)
		st.VoiceToastText.Set(text)
		if text == "" {
			voiceToastWin.Hide()
			return
		}
		placeVoiceToast()
		voiceToastWin.ShowInactive()
		if ttl > 0 {
			var timer *time.Timer
			timer = time.AfterFunc(ttl, func() {
				voiceToastWin.Update(func() {
					if !alive.Load() || voiceToastTimer != timer {
						return
					}
					voiceToastTimer = nil
					st.VoiceToastText.Set("")
					st.VoiceToastKind.Set("")
					voiceToastWin.Hide()
				})
			})
			voiceToastTimer = timer
		}
	}
	showVoiceToast := func(kind, text string, ttl time.Duration) {
		voiceToastWin.Update(func() {
			if alive.Load() && voiceCtrl.State() == voice.StateIdle {
				setVoiceToast(kind, text, ttl)
			}
		})
	}
	var (
		voiceCancelKeyMu   sync.Mutex
		voiceCancelKeyStop func()
	)
	cancelVoice := func() {
		if voiceCtrl.State() == voice.StateIdle {
			return
		}
		log.Printf("lite-ime: voice canceled")
		voiceCtrl.Cancel()
		voiceToastWin.Update(func() {
			if alive.Load() && voiceCtrl.State() == voice.StateIdle {
				setVoiceToast("", "", 0)
			}
		})
	}
	// Esc is claimed globally only while voice input is active, so it cancels
	// without acting on the foreground app and stays normal while idle.
	syncVoiceCancelKey := func(active bool) {
		voiceCancelKeyMu.Lock()
		defer voiceCancelKeyMu.Unlock()
		if active {
			if voiceCancelKeyStop != nil {
				return
			}
			stop, err := voice.RegisterCancelHotkey(cancelVoice)
			if err != nil {
				log.Printf("lite-ime: voice cancel key unavailable: %v", err)
				return
			}
			voiceCancelKeyStop = stop
			return
		}
		if voiceCancelKeyStop != nil {
			voiceCancelKeyStop()
			voiceCancelKeyStop = nil
		}
	}
	voiceCtrl.OnState = func(s voice.State) {
		if !alive.Load() {
			return
		}
		syncVoiceCancelKey(voiceCtrl.State() != voice.StateIdle)
		if s == voice.StateStarting {
			go mgr.RefreshVoiceFocus()
		}
		voiceToastWin.Update(func() {
			if !alive.Load() || voiceCtrl.State() != s {
				return // A newer transition can overtake a slow device open.
			}
			wasRecording := st.VoiceRecording.Peek()
			st.VoiceRecording.Set(s == voice.StateStarting || s == voice.StateRecording)
			switch s {
			case voice.StateStarting, voice.StateRecording:
				setVoiceToast("listening", i18n.T("Listening…"), 0)
			case voice.StateTranscribing:
				setVoiceToast("busy", i18n.T("Recognizing…"), 0)
			case voice.StateIdle:
				if wasRecording {
					setVoiceToast("", "", 0)
				}
			}
		})
	}
	voiceCtrl.OnText = func(text string) {
		hwnd, app := mgr.ActiveHost()
		if !mgr.CommitExternal(text) {
			log.Printf("lite-ime: voice commit: no active host (hwnd=%#x app=%q)", hwnd, app)
			showVoiceToast("error", i18n.T("No text field focused"), 3000*time.Millisecond)
			return
		}
		// Optionally replace the clipboard so clipboard managers can record the
		// transcript. Off by default: recognition only types into the app.
		if voiceCopyClipboard.Load() {
			if err := mygo.Clipboard.Write(transfer.TextData(text)); err != nil {
				log.Printf("lite-ime: voice clipboard copy failed: %v", err)
			}
		}
		// Never log the recognized content; only the host and character count.
		log.Printf("lite-ime: voice commit queued hwnd=%#x app=%q chars=%d", hwnd, app, len([]rune(text)))
		showVoiceToast("done", i18n.T("Done"), 1400*time.Millisecond)
	}
	voiceCtrl.OnError = func(err error) {
		switch {
		case errors.Is(err, voice.ErrNoSound):
			showVoiceToast("error", i18n.T("No sound — check the microphone"), 3200*time.Millisecond)
		case errors.Is(err, voice.ErrTooShort):
			showVoiceToast("error", i18n.T("Recording too short"), 3200*time.Millisecond)
		case errors.Is(err, voice.ErrEmptyText):
			showVoiceToast("error", i18n.T("Nothing recognized"), 3200*time.Millisecond)
		default:
			showVoiceToast("error", i18n.Tf("Voice input failed: %s", err.Error()), 4200*time.Millisecond)
		}
	}

	toggleVoice := func() {
		if !st.VoiceEnabled.Peek() {
			showVoiceToast("error", i18n.T("Voice input is off"), 2400*time.Millisecond)
			return
		}
		voiceCtrl.Toggle()
	}
	st.OnToggleVoice = toggleVoice

	var (
		voiceHotkeyMu   sync.Mutex
		voiceHotkeyStop func()
		voiceHotkeyCur  = voiceHotkey
	)
	startVoiceHotkey := func() {
		voiceHotkeyMu.Lock()
		defer voiceHotkeyMu.Unlock()
		if voiceHotkeyStop != nil {
			return
		}
		stop, err := voice.RegisterHotkey(voiceHotkeyCur, voiceCtrl.Toggle, voiceCtrl.BeginHold)
		if err != nil {
			log.Printf("lite-ime: voice hotkey unavailable: %v", err)
			return
		}
		voiceHotkeyStop = stop
		log.Printf("lite-ime: voice hotkey registered (%s)", voiceHotkeyCur.Format())
	}
	stopVoiceHotkey := func() {
		voiceHotkeyMu.Lock()
		defer voiceHotkeyMu.Unlock()
		if voiceHotkeyStop != nil {
			voiceHotkeyStop()
			voiceHotkeyStop = nil
		}
	}

	// OnVoiceHotkeyCapture pauses the current hotkey and waits for the next key
	// combination the user presses (Esc cancels), then persists and re-registers.
	st.OnVoiceHotkeyCapture = func() {
		if st.VoiceHotkeyCapturing.Peek() {
			return
		}
		wasEnabled := st.VoiceEnabled.Peek()
		stopVoiceHotkey()
		if settingsWin != nil {
			settingsWin.Update(func() { st.VoiceHotkeyCapturing.Set(true) })
		}
		go func() {
			capCtx, capCancel := context.WithTimeout(ctx, 20*time.Second)
			defer capCancel()
			hk, err := voice.CaptureHotkey(capCtx)
			if err != nil {
				if settingsWin != nil {
					settingsWin.Update(func() { st.VoiceHotkeyCapturing.Set(false) })
				}
				if wasEnabled {
					startVoiceHotkey()
				}
				if errors.Is(err, voice.ErrCaptureCanceled) {
					return
				}
				log.Printf("lite-ime: voice hotkey capture failed: %v", err)
				showToast(i18n.Tf("Hotkey capture failed: %s", err.Error()), true)
				return
			}
			voiceHotkeyMu.Lock()
			voiceHotkeyCur = hk
			voiceHotkeyMu.Unlock()
			spec := hk.Format()
			if settingsWin != nil {
				settingsWin.Update(func() {
					st.VoiceHotkeyCapturing.Set(false)
					st.VoiceHotkey.Set(spec)
					saveSettings()
				})
			}
			if wasEnabled {
				startVoiceHotkey()
			}
			showToast(i18n.Tf("Voice hotkey set to %s", desktop.VoiceHotkeyLabel(spec)), false)
		}()
	}

	st.OnVoiceToggle = func(enabled bool) error {
		if enabled && !voice.ModelReady(voiceDir) {
			return errors.New(i18n.T("Download the voice model before turning on voice input."))
		}
		if enabled {
			startVoiceHotkey()
		} else {
			stopVoiceHotkey()
			cancelVoice()
		}
		showToast(map[bool]string{true: i18n.T("Voice input enabled."), false: i18n.T("Voice input disabled.")}[enabled], false)
		saveSettings()
		return nil
	}
	st.OnVoiceClipboardChange = func(enabled bool) {
		voiceCopyClipboard.Store(enabled)
		saveSettings()
	}
	st.OnVoiceDownload = func() {
		if st.VoiceDownloading.Peek() {
			return
		}
		if settingsWin != nil {
			settingsWin.Update(func() {
				st.VoiceDownloading.Set(true)
				st.VoiceDownloadFailed.Set(false)
				st.VoiceProgress.Set(0)
				st.VoiceStatus.Set(i18n.T("Downloading…"))
			})
		}
		go func() {
			dlCtx, dlCancel := context.WithTimeout(ctx, 60*time.Minute)
			defer dlCancel()
			err := voice.DownloadModel(dlCtx, voice.PackageURL, voiceDir, func(done, total int64) {
				if settingsWin != nil {
					settingsWin.Update(func() {
						st.VoiceStatus.Set(i18n.Tf("Downloading %s / %s…", fmtBytes(done), fmtBytes(total)))
						if total > 0 {
							st.VoiceProgress.Set(float64(done) / float64(total))
						}
					})
				}
			})
			if err != nil {
				log.Printf("lite-ime: voice model download failed: %v", err)
			}
			if settingsWin != nil {
				settingsWin.Update(func() {
					st.VoiceDownloading.Set(false)
					st.VoiceReady.Set(err == nil)
					st.VoiceDownloadFailed.Set(err != nil)
					if err == nil {
						st.VoiceProgress.Set(1)
						st.VoiceStatus.Set(i18n.Tf("Voice model ready (%s)", fmtBytes(voice.PackageSizeBytes)))
					} else {
						st.VoiceProgress.Set(-1)
						st.VoiceStatus.Set(i18n.Tf("Voice model download failed: %s", err.Error()))
					}
				})
			}
			if err != nil {
				showToast(i18n.Tf("Voice model download failed: %s", err.Error()), true)
				return
			}
			showToast(i18n.T("Voice model downloaded."), false)
		}()
	}

	syncTray := func(mode string, enPunct bool) {
		if tray == nil {
			return
		}
		if mode == "" {
			mode = st.Mode.Peek()
		}
		key := fmt.Sprintf("%s:%v:%v", mode, enPunct, st.ModelLoaded.Peek())
		if key == lastTrayKey {
			return
		}
		lastTrayKey = key
		if mode == "en" {
			_ = tray.SetIcon(trayIconEn, false)
		} else {
			_ = tray.SetIcon(trayIconZh, false)
		}
		tray.SetToolTip("Lite IME · " + st.TrayStatusText())
		if trayPanel != nil && runtime.GOOS == "linux" {
			tray.SetMenu(trayPanel.Menu())
		}
	}

	showSettings := func() {
		if !alive.Load() || settingsWin == nil {
			return
		}
		if idleTrimmer != nil {
			idleTrimmer.Cancel()
		}
		settingsWin.Update(func() {
			if ud != nil {
				st.UserWords.Set(ud.Size())
			}
			st.SettingsRev.Update(func(v uint64) uint64 { return v + 1 })
		})
		settingsWin.Show()
		settingsWin.Focus()
	}

	hideSettings := func() {
		if !alive.Load() || settingsWin == nil {
			return
		}
		settingsWin.Update(func() {
			st.ConfirmClearOpen.Set(false)
		})
		settingsWin.Hide()
		if idleTrimmer != nil {
			idleTrimmer.Schedule()
		}
	}

	mygo.App.OnSecondInstance(func([]string, string) {
		log.Printf("lite-ime: second instance activated; showing Settings")
		showSettings()
	})

	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		alive.Store(false)
		quitting.Store(true)
		stopVoiceHotkey()
		syncVoiceCancelKey(false)
		voiceCtrl.Cancel()
		if voiceToastTimer != nil {
			voiceToastTimer.Stop()
		}
		if st.Updater != nil {
			st.Updater.Close()
		}
		if nativePopup != nil {
			nativePopup.Close()
		}
		if idleTrimmer != nil {
			idleTrimmer.Close()
		}
		if trayPanel != nil {
			trayPanel.Close()
		}
		if tray != nil {
			tray.Destroy()
		}
		cancel()
		mgr.Flush()
		saveSettings()
	})

	// Non-Windows fallback MyGo popup updater
	applySnapshotToFallbackWindow := func(snap ipc.UISnapshot) {
		if candWin == nil {
			return
		}
		syncTray(snap.Mode, snap.EnglishPunct)

		cfgMu.RLock()
		vert := isVertical
		fIdx := fontIdx
		candStyle := curCandidateTheme
		cfgMu.RUnlock()

		wantVisible := snap.Visible || snap.ModeBadge != ""
		if !wantVisible {
			if winVis {
				candWin.Hide()
				winVis = false
			}
			candWin.Update(func() {
				st.ApplySnapshot(ipc.UISnapshot{Mode: snap.Mode, EnglishPunct: snap.EnglishPunct})
			})
			return
		}

		cardW, cardH := desktop.EstimatePopupSize(struct {
			Preedit    string
			Candidates []string
			ModeBadge  string
		}{
			Preedit:    snap.Preedit,
			Candidates: snap.Candidates,
			ModeBadge:  snap.ModeBadge,
		}, vert, fIdx, snap.TotalPages > 1, candStyle)

		targetCanvasW, targetCanvasH := 780, 96
		if vert {
			targetCanvasW, targetCanvasH = 360, 380
		}
		if cardW+16 > targetCanvasW {
			targetCanvasW = cardW + 48
		}
		if cardH+16 > targetCanvasH {
			targetCanvasH = cardH + 24
		}

		x, y := computePopupPosition(snap.Caret, snap.HasCaret, cardW+8, cardH+8)
		x -= 4
		y -= 4

		candWin.Update(func() {
			st.ApplySnapshot(snap)
		})
		if targetCanvasW != canvasW || targetCanvasH != canvasH {
			candWin.SetBounds(mygo.Rectangle{X: x, Y: y, Width: targetCanvasW, Height: targetCanvasH})
			canvasW, canvasH = targetCanvasW, targetCanvasH
			winX, winY = x, y
		} else if !winVis || x != winX || y != winY {
			candWin.SetPosition(x, y)
			winX, winY = x, y
		}
		if !winVis {
			candWin.ShowInactive()
			winVis = true
		}

		badgeMu.Lock()
		if badgeTimer != nil {
			badgeTimer.Stop()
			badgeTimer = nil
		}
		if !snap.Visible && snap.ModeBadge != "" {
			badgeTimer = time.AfterFunc(800*time.Millisecond, func() {
				if candWin != nil {
					candWin.Update(func() {
						if st.Preedit.Peek() == "" {
							st.ModeBadge.Set("")
						}
					})
					if winVis && st.Preedit.Peek() == "" {
						candWin.Hide()
						winVis = false
					}
				}
			})
		}
		badgeMu.Unlock()
	}

	snapCh := make(chan ipc.UISnapshot, 1)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case snap := <-snapCh:
				applySnapshotToFallbackWindow(snap)
			}
		}
	}()

	var lastSettingsMod = "zh"
	var lastSettingsPnc = cfg.EnglishPunctInZh
	mgr.OnSnapshot = func(snap ipc.UISnapshot) {
		if nativePopup != nil {
			nativePopup.ApplySnapshot(snap)
			syncTray(snap.Mode, snap.EnglishPunct)
			if settingsWin != nil && (snap.Mode != lastSettingsMod || snap.EnglishPunct != lastSettingsPnc) {
				lastSettingsMod = snap.Mode
				lastSettingsPnc = snap.EnglishPunct
				mVal := snap.Mode
				pVal := snap.EnglishPunct
				settingsWin.Update(func() {
					if mVal != "" {
						st.Mode.Set(mVal)
					}
					st.EnglishPunct.Set(pVal)
					if ud != nil {
						st.UserWords.Set(ud.Size())
					}
				})
			}
			return
		}
		select {
		case snapCh <- snap:
		default:
			select {
			case <-snapCh:
			default:
			}
			select {
			case snapCh <- snap:
			default:
			}
		}
	}
	mgr.OnNotifyHost = func(hwnd uint64) {
		ipc.NotifyHostWindow(uintptr(hwnd))
	}

	st.OnShowToast = showToast
	st.OnOpenURL = func(u string) {
		_ = mygo.Shell.OpenExternal(u)
	}
	st.OnLanguageChange = func(code string) {
		if settingsWin != nil {
			settingsWin.SetTitle(i18n.T("Lite IME Settings"))
		}
		lastTrayKey = ""
		syncTray(st.Mode.Peek(), st.EnglishPunct.Peek())
		saveSettings()
	}
	st.OnAutoCheckChange = func(enabled bool) error {
		saveSettings()
		return nil
	}
	st.OnAutoInstallChange = func(enabled bool) error {
		saveSettings()
		return nil
	}
	dispatchUI := func(fn func()) {
		if !alive.Load() || settingsWin == nil {
			return
		}
		settingsWin.Update(fn)
	}
	updateProvider := appkit.NewMyGoUpdaterProvider(appkit.MyGoUpdaterOptions{
		ReleaseURLBase: releaseURLBase,
		Repair:         repairInstallation,
		InstallFn: func(ctx context.Context, up *mygo.Update, progress func(downloaded, total int64)) error {
			if err := up.Install(ctx, progress); err != nil {
				return err
			}
			// The app files live in the user's profile and update without
			// elevation; TSF DLLs copied to System32/SysWOW64 still need the
			// elevated helper when their contents changed.
			return imesetup.SyncTSFIfNeeded(exePath, filepath.Dir(exePath))
		},
	})
	st.Updater = desktop.NewUpdateController(st, updateProvider, ver, runtime.GOARCH, dispatchUI, func() {
		quitting.Store(true)
		mygo.App.Relaunch()
	})

	// Wire UI & Tray callbacks
	st.OnCloseSettings = hideSettings
	st.OnOpenSettings = showSettings
	st.OnQuit = func() {
		quitting.Store(true)
		mygo.App.Quit()
	}
	st.OnToggleMode = func() {
		if st.Mode.Peek() == "zh" {
			mgr.SetMode("en")
		} else {
			mgr.SetMode("zh")
		}
	}
	st.OnTogglePunct = func() {
		enPunct := mgr.ToggleEnglishPunct()
		if settingsWin != nil {
			settingsWin.Update(func() { st.EnglishPunct.Set(enPunct) })
		}
		syncTray(st.Mode.Peek(), enPunct)
		saveSettings()
	}
	st.OnSelectCandidate = func(slot int) {
		_, _ = mgr.SelectCandidate(slot)
	}
	st.OnPrevPage = func() { mgr.PrevPage() }
	st.OnNextPage = func() { mgr.NextPage() }
	st.OnSchemeChange = func(sc shuangpin.SchemeName) {
		engMu.Lock()
		curScheme = sc
		engMu.Unlock()
		if err := mgr.SetEngineScheme(sc); err != nil {
			log.Printf("lite-ime: apply scheme %s failed: %v", sc, err)
		}
		saveSettings()
	}
	st.OnLayoutChange = func(vert bool) {
		cfgMu.Lock()
		isVertical = vert
		fIdx := fontIdx
		th := curTheme
		ct := curCandidateTheme
		cfgMu.Unlock()
		mgr.SetVertical(vert)
		if nativePopup != nil {
			nativePopup.SetStyle(vert, fIdx, th, ct)
		}
		saveSettings()
	}
	st.OnPageSizeChange = func(sz int) {
		mgr.SetPageSize(sz)
		saveSettings()
	}
	st.OnFontSizeChange = func(idx int) {
		cfgMu.Lock()
		fontIdx = idx
		vert := isVertical
		th := curTheme
		ct := curCandidateTheme
		cfgMu.Unlock()
		mgr.SetPopupAppearance(int(desktop.CandidateFontPx(idx)), th)
		if nativePopup != nil {
			nativePopup.SetStyle(vert, idx, th, ct)
		}
		saveSettings()
	}
	st.OnFuzzyChange = func(on bool) {
		engMu.Lock()
		curFuzzy = on
		engMu.Unlock()
		if on {
			mgr.SetEngineFuzzy(pinyin.CommonFuzzyConfig())
		} else {
			mgr.SetEngineFuzzy(pinyin.FuzzyConfig{})
		}
		saveSettings()
	}
	st.OnThemeChange = func(mode string) {
		cfgMu.Lock()
		curTheme = mode
		vert := isVertical
		fIdx := fontIdx
		ct := curCandidateTheme
		cfgMu.Unlock()
		mgr.SetPopupAppearance(int(desktop.CandidateFontPx(fIdx)), mode)
		appkit.ApplyThemeSource(mode)
		if nativePopup != nil {
			nativePopup.SetStyle(vert, fIdx, mode, ct)
		}
		saveSettings()
	}
	st.OnAppearanceChange = func() {
		saveSettings()
	}
	st.OnCandidateThemeChange = func(style string) {
		cfgMu.Lock()
		curCandidateTheme = style
		vert := isVertical
		fIdx := fontIdx
		th := curTheme
		cfgMu.Unlock()
		if nativePopup != nil {
			nativePopup.SetStyle(vert, fIdx, th, style)
		}
		saveSettings()
	}
	st.OnBehaviorChange = func() {
		enPunct := st.EnglishPunct.Peek()
		mgr.SetBehaviorOptions(
			st.CommaPeriodPage.Peek(),
			enPunct,
			true,
			st.AppAwareMode.Peek(),
		)
		syncTray(st.Mode.Peek(), enPunct)
		saveSettings()
	}
	if runtime.GOOS == "windows" {
		applyStartup := startupui.RegistryApplier(appName, os.Executable)
		st.OnStartupChange = func(enabled, silent bool) error {
			if err := applyStartup(enabled, silent); err != nil {
				return err
			}
			st.LaunchAtStartup.Set(enabled)
			st.StartMinimized.Set(enabled && silent)
			saveSettings()
			return nil
		}
	} else {
		st.OnStartupChange = func(enabled, silent bool) error {
			st.LaunchAtStartup.Set(enabled)
			st.StartMinimized.Set(enabled && silent)
			saveSettings()
			return nil
		}
	}
	st.OnChooseModel = func() {
		go func() {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Parent:  settingsWin,
				Title:   i18n.T("Choose Lite IME language model (.lm)"),
				Filters: []mygo.FileFilter{{Name: "Lite IME Model", Extensions: []string{"lm"}}},
			})
			if err != nil || len(paths) == 0 {
				return
			}
			p := paths[0]
			if err := attachModel(p); err != nil {
				if settingsWin != nil {
					settingsWin.Update(func() {
						st.ModelLoaded.Set(false)
						st.ModelError.Set(i18n.Tf("Failed to load model (%s): %v", filepath.Base(p), err))
					})
				}
				showToast(i18n.T("Failed to load model"), true)
				return
			}
			syncTray(st.Mode.Peek(), st.EnglishPunct.Peek())
			showToast(i18n.Tf("Loaded model %s", filepath.Base(p)), false)
		}()
	}
	st.OnExportUserDict = func() {
		if ud == nil {
			return
		}
		go func() {
			savePath, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
				Parent:      settingsWin,
				Title:       i18n.T("Export user dictionary (TSV)"),
				DefaultPath: "lite-ime-userdict.tsv",
				Filters:     []mygo.FileFilter{{Name: "TSV", Extensions: []string{"tsv"}}},
			})
			if err != nil || strings.TrimSpace(savePath) == "" {
				return
			}
			if err := ud.ExportTSV(savePath); err != nil {
				showToast(i18n.Tf("Export failed: %s", err.Error()), true)
				return
			}
			showToast(i18n.Tf("Exported dictionary to %s", filepath.Base(savePath)), false)
		}()
	}
	st.OnImportUserDict = func() {
		if ud == nil {
			return
		}
		go func() {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Parent:  settingsWin,
				Title:   i18n.T("Import user dictionary (TSV)"),
				Filters: []mygo.FileFilter{{Name: "TSV", Extensions: []string{"tsv", "txt"}}},
			})
			if err != nil || len(paths) == 0 {
				return
			}
			n, err := ud.ImportTSV(paths[0])
			if err != nil {
				showToast(i18n.Tf("Import failed: %s", err.Error()), true)
				return
			}
			if err := ud.Save(); err != nil {
				log.Printf("lite-ime: save userdict failed: %v", err)
			}
			mgr.ResetCache()
			if settingsWin != nil {
				settingsWin.Update(func() { st.UserWords.Set(ud.Size()) })
			}
			showToast(i18n.Tf("Imported %d user entries", n), false)
		}()
	}
	st.OnClearUserDict = func() {
		if ud == nil {
			return
		}
		if err := ud.Clear(); err != nil {
			showToast(i18n.Tf("Failed to clear dictionary: %s", err.Error()), true)
			return
		}
		mgr.ResetCache()
		if settingsWin != nil {
			settingsWin.Update(func() { st.UserWords.Set(0) })
		}
		showToast(i18n.T("Cleared all user dictionary entries"), false)
	}
	st.OnOpenDataDir = func() {
		if dataDir != "" {
			_ = mygo.Shell.OpenPath(dataDir)
		}
	}
	st.OnOpenLogFile = func() {
		if logPath != "" {
			_ = mygo.Shell.OpenPath(logPath)
		} else if dataDir != "" {
			_ = mygo.Shell.OpenPath(dataDir)
		}
	}

	mygo.App.WhenReady(func() {
		alive.Store(true)
		log.Printf("lite-ime App.WhenReady entered")

		sysMat := kitplatform.SupportsSystemMaterial()
		allowTrans := runtime.GOOS != "linux"

		// 1. Native Win32 UpdateLayeredWindow candidate popup on Windows (zero flicker, zero focus steal)
		nativePopup = desktop.NewNativeCandidatePopup(isVertical, fontIdx, curTheme, curCandidateTheme)
		if nativePopup != nil {
			nativePopup.OnSelectCandidate = st.OnSelectCandidate
			nativePopup.OnPrevPage = st.OnPrevPage
			nativePopup.OnNextPage = st.OnNextPage
			log.Printf("lite-ime candidate popup: native Win32 UpdateLayeredWindow")
		} else {
			initW, initH := 780, 96
			if isVertical {
				initW, initH = 360, 380
			}
			canvasW, canvasH = initW, initH
			candWin = mygo.NewWindow(mygo.WindowOptions{
				Title:         "Lite IME Candidates",
				Panel:         true,
				Width:         initW,
				Height:        initH,
				Hidden:        true,
				Frameless:     true,
				Transparent:   true,
				DisableShadow: true,
				DisableResize: true,
				DisableFocus:  true,
				AlwaysOnTop:   true,
				SkipTaskbar:   true,
				Content:       ui.View(func() { desktop.CandidateView(st) }),
			})
			candWin.SetActiveAppearance(true)
		}

		// 2. Lite-family standalone Settings window (TitleBarHidden integrated chrome + Arc Glass)
		settingsWin = mygo.NewWindow(mygo.WindowOptions{
			Title:           i18n.T("Lite IME Settings"),
			TitleBarStyle:   mygo.TitleBarHidden,
			TitleBarHeight:  38,
			Hidden:          true,
			Transparent:     allowTrans,
			Width:           740,
			Height:          540,
			MinWidth:        640,
			MinHeight:       460,
			StateKey:        "settings-window",
			Vibrancy:        appkit.WindowVibrancy(tokens.MaterialGlass, sysMat),
			BackgroundColor: appkit.WindowBackground(tokens.MaterialGlass, allowTrans, sysMat),
			Content:         ui.View(func() { desktop.SettingsView(st) }),
		})
		_ = settingsWin.SetIcon(desktop.AppIconPNG())

		// 2b. Floating voice status pill (bottom-center, frameless, never focused)
		voiceToastWin = mygo.NewWindow(mygo.WindowOptions{
			Title:             "Lite IME Voice",
			IgnoreMouseEvents: true,
			Panel:             true,
			Width:             420,
			Height:            64,
			Hidden:            true,
			Frameless:         true,
			Transparent:       allowTrans,
			DisableShadow:     true,
			DisableResize:     true,
			DisableFocus:      true,
			AlwaysOnTop:       true,
			SkipTaskbar:       true,
			Content:           ui.View(func() { desktop.VoiceToastView(st) }),
		})
		voiceToastWin.SetActiveAppearance(true)

		settingsWin.OnClose(func(e *mygo.CloseEvent) {
			if !e.Quitting && !quitting.Load() {
				e.PreventDefault()
				hideSettings()
			}
		})

		idleTrimmer = appkit.NewWindowIdleTrimmer(settingsWin, alive.Load, kitplatform.DefaultIdleTrimDelay)

		// 3. Shared Lite-family Arc glass tray flyout panel (replaces raw Win32 context menu)
		if tr, err := mygo.NewTray(mygo.TrayOptions{
			ID:      "lite-ime-tray",
			Icon:    trayIconZh,
			ToolTip: "Lite IME · " + st.TrayStatusText(),
		}); err != nil {
			log.Printf("lite-ime: tray unavailable: %v", err)
		} else {
			tray = tr
			trayPanel = trayui.New(tr, st.TrayPanel, trayui.Options{
				Tokens: st.Tokens,
				Font:   st.UIFontStack(),
			})
			if runtime.GOOS == "linux" {
				tray.SetMenu(trayPanel.Menu())
				tray.OnClick(showSettings)
			} else {
				tray.OnClick(trayPanel.Toggle)
				tray.OnRightClick(trayPanel.Toggle)
			}
			appkit.ConfirmMinimizedStart(startHidden, true)
		}

		// 4. Start background update checker & Named Pipe / Unix Socket IPC Server
		if st.VoiceEnabled.Peek() {
			startVoiceHotkey()
		}

		if st.Updater != nil {
			st.Updater.Start(ctx)
		}
		go func() {
			log.Printf("lite-ime IPC listening on %s", srv.Endpoint())
			if err := srv.Serve(ctx); err != nil && ctx.Err() == nil {
				log.Printf("lite-ime IPC server stopped: %v", err)
			}
		}()

		if !startHidden || tray == nil {
			showSettings()
		}
		log.Printf("lite-ime ready (settingsVisible=%v modelLoaded=%v)", !startHidden || tray == nil, st.ModelLoaded.Peek())
		if runtime.GOOS == "windows" {
			go func() {
				if err := imesetup.RefreshUninstaller(exePath); err != nil {
					log.Printf("lite-ime: uninstaller refresh failed: %v", err)
				}
				if err := imesetup.SyncTSFIfNeeded(exePath, filepath.Dir(exePath)); err != nil {
					log.Printf("lite-ime: TSF sync check failed: %v", err)
				}
			}()
		}
	})

	if err := mygo.App.Run(); err != nil {
		log.Printf("lite-ime run error: %v", err)
		showFatalDialog(i18n.T("Lite IME failed to start"), i18n.Tf("Application failed to run: %v\n\nLog file: %s", err, logPath))
		os.Exit(1)
	}
}
