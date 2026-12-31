#include "inproc_popup.h"
#include <windowsx.h>
#include "tsf_compat.h"
#include "tsf_log.h"
#include <algorithm>
#include <cmath>
#include <cstring>
#include <vector>

namespace {

constexpr DWORD kZbidDesktop = 1;
constexpr UINT_PTR kBadgeTimerId = 1;
constexpr UINT kModeBadgeDurationMs = 800;
constexpr UINT kWmPopupRender = WM_APP + 10;
constexpr UINT kWmPopupHide   = WM_APP + 11;
constexpr UINT kWmPopupQuit   = WM_APP + 12;

typedef BOOL (WINAPI *GetWindowBandFn)(HWND, PDWORD);
typedef HWND (WINAPI *CreateWindowInBandFn)(
    DWORD dwExStyle, LPCWSTR lpClassName, LPCWSTR lpWindowName,
    DWORD dwStyle, int x, int y, int nWidth, int nHeight,
    HWND hWndParent, HMENU hMenu, HINSTANCE hInstance, LPVOID lpParam,
    DWORD dwBand);
typedef HRESULT (WINAPI *GetDpiForMonitorFn)(HMONITOR, int, UINT*, UINT*);

class ThreadDpiAwarenessScope {
public:
    ThreadDpiAwarenessScope() {
        typedef HANDLE (WINAPI *SetThreadDpiAwarenessContextFn)(HANDLE);
        static SetThreadDpiAwarenessContextFn fn = []() -> SetThreadDpiAwarenessContextFn {
            HMODULE u32 = GetModuleHandleW(L"user32.dll");
            return u32 ? reinterpret_cast<SetThreadDpiAwarenessContextFn>(
                GetProcAddress(u32, "SetThreadDpiAwarenessContext")) : nullptr;
        }();
        if (fn) {
            // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 == (HANDLE)-4
            oldCtx_ = fn(reinterpret_cast<HANDLE>(static_cast<intptr_t>(-4)));
            setter_ = fn;
        }
    }
    ~ThreadDpiAwarenessScope() {
        if (setter_ && oldCtx_) {
            setter_(oldCtx_);
        }
    }
private:
    HANDLE oldCtx_ = nullptr;
    HANDLE (WINAPI *setter_)(HANDLE) = nullptr;
};

GetWindowBandFn ResolveGetWindowBand() {
    static GetWindowBandFn fn = []() -> GetWindowBandFn {
        HMODULE u32 = GetModuleHandleW(L"user32.dll");
        return u32 ? reinterpret_cast<GetWindowBandFn>(GetProcAddress(u32, "GetWindowBand")) : nullptr;
    }();
    return fn;
}

CreateWindowInBandFn ResolveCreateWindowInBand() {
    static CreateWindowInBandFn fn = []() -> CreateWindowInBandFn {
        HMODULE u32 = GetModuleHandleW(L"user32.dll");
        return u32 ? reinterpret_cast<CreateWindowInBandFn>(GetProcAddress(u32, "CreateWindowInBand")) : nullptr;
    }();
    return fn;
}

bool IsKnownImmersiveShellHost(const std::string& appName) {
    if (appName.empty()) return false;
    static const char* kHosts[] = {
        "SearchHost.exe",
        "SearchApp.exe",
        "SearchUI.exe",
        "StartMenuExperienceHost.exe",
        "ShellExperienceHost.exe",
        "TextInputHost.exe",
        "LockApp.exe",
        "ScreenClippingHost.exe",
    };
    for (const char* name : kHosts) {
        if (_stricmp(appName.c_str(), name) == 0) return true;
    }
    return false;
}

struct Rgba {
    uint8_t r, g, b, a;
};

struct PopupPalette {
    Rgba cardBg;
    Rgba border;
    Rgba text;
    Rgba textActive;
    Rgba textMuted;
    Rgba activeBg;
    Rgba accentBar;
    Rgba badgeText;
};

PopupPalette MakePalette(bool dark) {
    if (dark) {
        return {
            {34, 36, 40, 255},
            {58, 62, 70, 255},
            {232, 236, 242, 255},
            {255, 255, 255, 255},
            {164, 172, 184, 255},
            {50, 54, 62, 255},
            {76, 194, 255, 255},
            {76, 194, 255, 255},
        };
    }
    return {
        {255, 255, 255, 255},
        {220, 225, 234, 255},
        {28, 32, 38, 255},
        {16, 20, 26, 255},
        {122, 130, 144, 255},
        {236, 242, 250, 255},
        {0, 114, 235, 255},
        {0, 114, 235, 255},
    };
}

double RoundedRectSDF(double px, double py, double x0, double y0, double x1, double y1, double rad) {
    double cx = (x0 + x1) * 0.5;
    double cy = (y0 + y1) * 0.5;
    double hx = (x1 - x0) * 0.5 - rad;
    double hy = (y1 - y0) * 0.5 - rad;
    double dx = std::fabs(px - cx) - hx;
    double dy = std::fabs(py - cy) - hy;
    if (dx > 0.0 && dy > 0.0) return std::hypot(dx, dy) - rad;
    return (dx > dy ? dx : dy) - rad;
}

void PaintRoundedCard(uint8_t* pix, int stride, int w, int h,
                      double x0, double y0, double x1, double y1, double rad,
                      Rgba fill, Rgba border, double shadowBlur) {
    for (int y = 0; y < h; ++y) {
        std::memset(pix + y * stride, 0, static_cast<size_t>(w) * 4);
    }

    int inX0 = std::max(0, static_cast<int>(std::ceil(x0 + rad)));
    int inX1 = std::min(w, static_cast<int>(std::floor(x1 - rad)));
    int inY0 = static_cast<int>(std::ceil(y0 + 1.5));
    int inY1 = static_cast<int>(std::floor(y1 - 1.5));

    auto paintPixel = [&](int x, int y) {
        double px = static_cast<double>(x) + 0.5;
        double py = static_cast<double>(y) + 0.5;
        double d = RoundedRectSDF(px, py, x0, y0, x1, y1, rad);
        int idx = y * stride + x * 4;
        if (d <= -1.0) {
            pix[idx + 0] = fill.b;
            pix[idx + 1] = fill.g;
            pix[idx + 2] = fill.r;
            pix[idx + 3] = 255;
            return;
        }
        double ds = RoundedRectSDF(px, py - 2.0, x0, y0, x1, y1, rad);
        double shadowA = 0.0;
        if (ds > -1.0 && ds < shadowBlur) {
            double t = 1.0 - std::max(ds, 0.0) / shadowBlur;
            shadowA = t * t * 0.24;
        }
        if (d < 0.75) {
            double cov = std::min(1.0, std::max(0.0, 0.5 - d));
            double bMix = std::min(1.0, std::max(0.0, d + 1.0));
            double cr = fill.r * (1.0 - bMix) + border.r * bMix;
            double cg = fill.g * (1.0 - bMix) + border.g * bMix;
            double cb = fill.b * (1.0 - bMix) + border.b * bMix;
            double outA = cov + shadowA * (1.0 - cov);
            pix[idx + 0] = static_cast<uint8_t>(std::min(255.0, cb * cov));
            pix[idx + 1] = static_cast<uint8_t>(std::min(255.0, cg * cov));
            pix[idx + 2] = static_cast<uint8_t>(std::min(255.0, cr * cov));
            pix[idx + 3] = static_cast<uint8_t>(std::min(255.0, outA * 255.0));
        } else if (shadowA > 0.002) {
            pix[idx + 0] = 0;
            pix[idx + 1] = 0;
            pix[idx + 2] = 0;
            pix[idx + 3] = static_cast<uint8_t>(std::min(255.0, shadowA * 255.0));
        }
    };

    for (int y = 0; y < h; ++y) {
        if (inX1 > inX0 && y >= inY0 && y < inY1) {
            for (int x = 0; x < inX0; ++x) paintPixel(x, y);
            uint8_t* p = pix + y * stride + inX0 * 4;
            for (int x = inX0; x < inX1; ++x, p += 4) {
                p[0] = fill.b;
                p[1] = fill.g;
                p[2] = fill.r;
                p[3] = 255;
            }
            for (int x = inX1; x < w; ++x) paintPixel(x, y);
        } else {
            for (int x = 0; x < w; ++x) paintPixel(x, y);
        }
    }
}

void PaintRoundedPill(uint8_t* pix, int stride, int w, int h, RECT r, double rad, Rgba c) {
    double x0 = static_cast<double>(r.left);
    double y0 = static_cast<double>(r.top);
    double x1 = static_cast<double>(r.right);
    double y1 = static_cast<double>(r.bottom);
    int iy0 = std::max(0, static_cast<int>(y0 - 1.0));
    int iy1 = std::min(h, static_cast<int>(y1 + 2.0));
    int ix0 = std::max(0, static_cast<int>(x0 - 1.0));
    int ix1 = std::min(w, static_cast<int>(x1 + 2.0));
    int inX0 = static_cast<int>(std::ceil(x0 + rad));
    int inX1 = static_cast<int>(std::floor(x1 - rad));
    int inY0 = static_cast<int>(std::ceil(y0 + 1.0));
    int inY1 = static_cast<int>(std::floor(y1 - 1.0));

    for (int y = iy0; y < iy1; ++y) {
        double py = static_cast<double>(y) + 0.5;
        int row = y * stride;
        for (int x = ix0; x < ix1; ++x) {
            int idx = row + x * 4;
            if (y >= inY0 && y < inY1 && x >= inX0 && x < inX1) {
                pix[idx + 0] = c.b;
                pix[idx + 1] = c.g;
                pix[idx + 2] = c.r;
                pix[idx + 3] = 255;
                continue;
            }
            double px = static_cast<double>(x) + 0.5;
            double d = RoundedRectSDF(px, py, x0, y0, x1, y1, rad);
            if (d >= 0.75) continue;
            double cov = std::min(1.0, std::max(0.0, 0.5 - d));
            double inv = 1.0 - cov;
            pix[idx + 0] = static_cast<uint8_t>(pix[idx + 0] * inv + c.b * cov);
            pix[idx + 1] = static_cast<uint8_t>(pix[idx + 1] * inv + c.g * cov);
            pix[idx + 2] = static_cast<uint8_t>(pix[idx + 2] * inv + c.r * cov);
            pix[idx + 3] = 255;
        }
    }
}

SIZE MeasureTextW(HDC hdc, const std::wstring& s) {
    SIZE sz{0, 0};
    if (!s.empty()) {
        GetTextExtentPoint32W(hdc, s.c_str(), static_cast<int>(s.size()), &sz);
    }
    return sz;
}

void DrawTextOpaque(HDC hdc, const std::wstring& s, RECT r, Rgba c, uint8_t* pix, int stride, int maxH) {
    if (s.empty()) return;
    SetTextColor(hdc, RGB(c.r, c.g, c.b));
    DrawTextW(hdc, s.c_str(), static_cast<int>(s.size()), &r,
              DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_NOPREFIX);
    GdiFlush();

    int y0 = std::max<int>(0, r.top);
    int y1 = std::min<int>(maxH, r.bottom);
    int x0 = std::max<int>(0, r.left);
    int x1 = std::min<int>(stride / 4, r.right);
    for (int y = y0; y < y1; ++y) {
        int row = y * stride;
        for (int x = x0; x < x1; ++x) {
            pix[row + x * 4 + 3] = 255;
        }
    }
}

HFONT CreatePopupFont(int pxHeight, int weight) {
    return CreateFontW(
        -pxHeight, 0, 0, 0,
        weight, FALSE, FALSE, FALSE,
        DEFAULT_CHARSET, OUT_DEFAULT_PRECIS, CLIP_DEFAULT_PRECIS,
        CLEARTYPE_QUALITY, DEFAULT_PITCH | FF_DONTCARE,
        L"Microsoft YaHei UI");
}

void QueryMonitorMetrics(int x, int y, RECT& outWork, RECT& outMon, int& outDpi) {
    outWork = {0, 0, 1920, 1040};
    outMon = {0, 0, 1920, 1080};
    outDpi = 96;

    POINT pt{x, y};
    HMONITOR hmon = MonitorFromPoint(pt, MONITOR_DEFAULTTONEAREST);
    if (!hmon) return;

    MONITORINFO mi{};
    mi.cbSize = sizeof(mi);
    if (GetMonitorInfoW(hmon, &mi)) {
        outWork = mi.rcWork;
        outMon = mi.rcMonitor;
    }

    static GetDpiForMonitorFn fn = []() -> GetDpiForMonitorFn {
        HMODULE shcore = LoadLibraryW(L"shcore.dll");
        return shcore ? reinterpret_cast<GetDpiForMonitorFn>(GetProcAddress(shcore, "GetDpiForMonitor")) : nullptr;
    }();
    if (fn) {
        UINT dx = 96, dy = 96;
        if (SUCCEEDED(fn(hmon, 0 /*MDT_EFFECTIVE_DPI*/, &dx, &dy)) && dx > 0) {
            outDpi = static_cast<int>(dx);
        }
    }
}

} // namespace

InProcCandidatePopup::InProcCandidatePopup() {
    InitializeCriticalSection(&cs_);
    csInit_ = true;
}

InProcCandidatePopup::~InProcCandidatePopup() {
    Destroy();
    if (csInit_) {
        DeleteCriticalSection(&cs_);
        csInit_ = false;
    }
}

bool InProcCandidatePopup::QueryHostMode(DWORD activateFlags, ITfContext* pic, const std::string& appName, DWORD& outBand) {
    outBand = kZbidDesktop;

    auto getBand = ResolveGetWindowBand();
    if (getBand) {
        DWORD myPid = GetCurrentProcessId();
        auto probeBand = [&](HWND h) -> DWORD {
            if (!h || !IsWindow(h)) return kZbidDesktop;
            HWND r = GetAncestor(h, GA_ROOT);
            if (!r || !IsWindow(r)) r = h;
            DWORD pid = 0;
            GetWindowThreadProcessId(r, &pid);
            if (pid != myPid) return kZbidDesktop;
            DWORD b = kZbidDesktop;
            if (getBand(r, &b) && b > kZbidDesktop) return b;
            return kZbidDesktop;
        };

        HWND viewWnd = nullptr;
        if (pic) {
            ITfContextView* view = nullptr;
            if (SUCCEEDED(pic->GetActiveView(&view)) && view) {
                view->GetWnd(&viewWnd);
                view->Release();
            }
        }
        DWORD b = probeBand(viewWnd);
        if (b <= kZbidDesktop) b = probeBand(GetForegroundWindow());
        if (b <= kZbidDesktop) b = probeBand(GetFocus());
        if (b > kZbidDesktop) {
            outBand = b;
            return true;
        }
    }

    if ((activateFlags & TF_TMF_IMMERSIVEMODE) != 0) {
        return true;
    }
    return IsKnownImmersiveShellHost(appName);
}

bool InProcCandidatePopup::EnsureThread(DWORD hostBand) {
    if (IsLoaderLockHeld()) return false;

    EnterCriticalSection(&cs_);
    if (thread_ && hwnd_ && IsWindow(hwnd_)) {
        LeaveCriticalSection(&cs_);
        return true;
    }
    if (thread_) {
        HANDLE oldTh = thread_;
        thread_ = nullptr;
        hwnd_ = nullptr;
        LeaveCriticalSection(&cs_);
        WaitForSingleObject(oldTh, 100);
        CloseHandle(oldTh);
        EnterCriticalSection(&cs_);
    }

    if (!readyEvent_) {
        readyEvent_ = CreateEventW(nullptr, TRUE, FALSE, nullptr);
    } else {
        ResetEvent(readyEvent_);
    }
    initialBand_ = hostBand;
    HANDLE th = CreateThread(nullptr, 0, &InProcCandidatePopup::ThreadEntry, this, 0, nullptr);
    if (!th) {
        LeaveCriticalSection(&cs_);
        return false;
    }
    thread_ = th;
    HANDLE ev = readyEvent_;
    LeaveCriticalSection(&cs_);

    if (ev) {
        WaitForSingleObject(ev, 250);
    }

    EnterCriticalSection(&cs_);
    bool ok = (hwnd_ != nullptr && IsWindow(hwnd_));
    LeaveCriticalSection(&cs_);
    return ok;
}

DWORD WINAPI InProcCandidatePopup::ThreadEntry(LPVOID param) {
    auto* self = reinterpret_cast<InProcCandidatePopup*>(param);
    DWORD band = kZbidDesktop;
    EnterCriticalSection(&self->cs_);
    band = self->initialBand_;
    LeaveCriticalSection(&self->cs_);
    self->RunThreadLoop(band);
    return 0;
}

bool InProcCandidatePopup::CreatePopupWindow(DWORD band) {
    HINSTANCE hInst = GetModuleHandleW(nullptr);
    static const wchar_t* kCls = L"LiteImeOverlayPanel";
    WNDCLASSW wc{};
    wc.lpfnWndProc = WndProc;
    wc.hInstance = hInst;
    wc.hCursor = LoadCursorW(nullptr, IDC_ARROW);
    wc.lpszClassName = kCls;
    ATOM atom = RegisterClassW(&wc);
    if (!atom && GetLastError() != ERROR_CLASS_ALREADY_EXISTS) {
        TsfLogf("InProcPopup RegisterClassW failed err=%lu", static_cast<unsigned long>(GetLastError()));
        return false;
    }

    ThreadDpiAwarenessScope dpiScope;

    // Strictly UNOWNED (hWndParent = nullptr) + WS_EX_NOACTIVATE (zero focus steal) on a dedicated
    // thread isolated from CoreWindow. Clicking candidates is handled by WM_NCHITTEST/WM_LBUTTONUP;
    // areas outside the candidate card stay click-through via HTTRANSPARENT.
    const DWORD exStyle = WS_EX_LAYERED | WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE | WS_EX_TOPMOST;
    const DWORD style = WS_POPUP | WS_CLIPSIBLINGS;
    const char* method = "CreateWindowEx";

    HWND h = nullptr;
    if (band > kZbidDesktop) {
        if (auto createInBand = ResolveCreateWindowInBand()) {
            h = createInBand(exStyle, kCls, L"Lite IME Candidates", style,
                             0, 0, 1, 1, nullptr, nullptr, hInst, this, band);
            if (h) method = "CreateWindowInBand";
        }
    }
    if (!h) {
        h = CreateWindowExW(exStyle, kCls, L"Lite IME Candidates", style,
                            0, 0, 1, 1, nullptr, nullptr, hInst, this);
    }

    if (h) {
        EnterCriticalSection(&cs_);
        hwnd_ = h;
        boundBand_ = band;
        LeaveCriticalSection(&cs_);
        DWORD actualBand = 0;
        if (auto gb = ResolveGetWindowBand()) gb(h, &actualBand);
        TsfLogf("InProcPopup isolated thread=%lu method=%s reqBand=%lu actualBand=%lu hwnd=0x%p",
                static_cast<unsigned long>(GetCurrentThreadId()), method,
                static_cast<unsigned long>(band), static_cast<unsigned long>(actualBand),
                static_cast<void*>(h));
        return true;
    }
    TsfLogf("InProcPopup isolated create FAILED err=%lu reqBand=%lu",
            static_cast<unsigned long>(GetLastError()), static_cast<unsigned long>(band));
    return false;
}

void InProcCandidatePopup::RunThreadLoop(DWORD initialBand) {
    bool created = CreatePopupWindow(initialBand);
    if (readyEvent_) {
        SetEvent(readyEvent_);
    }
    if (!created) return;

    MSG msg{};
    while (GetMessageW(&msg, nullptr, 0, 0) > 0) {
        TranslateMessage(&msg);
        DispatchMessageW(&msg);
    }

    FreeGdi();
    EnterCriticalSection(&cs_);
    hwnd_ = nullptr;
    boundBand_ = 0;
    LeaveCriticalSection(&cs_);
}

void InProcCandidatePopup::Update(DWORD hostBand, const IpcResponse& resp, const IpcRect& caret) {
    if (IsLoaderLockHeld()) return;
    bool wantVis = (resp.show_popup && !resp.candidates.empty()) || !resp.mode_badge.empty();

    EnterCriticalSection(&cs_);
    sharedResp_ = resp;
    if (caret.valid) sharedCaret_ = caret;
    hasData_ = true;
    wantVisible_ = wantVis;
    if (hostBand > kZbidDesktop) targetBand_ = hostBand;
    HWND h = hwnd_;
    LeaveCriticalSection(&cs_);

    if (!wantVis) {
        if (h && IsWindow(h)) {
            PostMessageW(h, kWmPopupHide, 0, 0);
        }
        return;
    }
    if (!EnsureThread(hostBand)) return;

    EnterCriticalSection(&cs_);
    h = hwnd_;
    LeaveCriticalSection(&cs_);
    if (h && IsWindow(h)) {
        PostMessageW(h, kWmPopupRender, 0, 0);
    }
}

void InProcCandidatePopup::UpdateCaret(DWORD hostBand, const IpcRect& caret) {
    if (IsLoaderLockHeld() || !caret.valid) return;

    EnterCriticalSection(&cs_);
    sharedCaret_ = caret;
    if (hostBand > kZbidDesktop) targetBand_ = hostBand;
    bool vis = wantVisible_ && hasData_;
    HWND h = hwnd_;
    LeaveCriticalSection(&cs_);

    if (vis && h && IsWindow(h)) {
        PostMessageW(h, kWmPopupRender, 0, 0);
    }
}

void InProcCandidatePopup::SetNotifyTarget(HWND hwnd, UINT clickMsg) {
    EnterCriticalSection(&cs_);
    notifyHwnd_ = hwnd;
    notifyClickMsg_ = clickMsg;
    LeaveCriticalSection(&cs_);
}

void InProcCandidatePopup::Hide() {
    EnterCriticalSection(&cs_);
    wantVisible_ = false;
    HWND h = hwnd_;
    LeaveCriticalSection(&cs_);
    hoveredSlot_ = -1;

    if (!IsLoaderLockHeld() && h && IsWindow(h)) {
        PostMessageW(h, kWmPopupHide, 0, 0);
    }
}

void InProcCandidatePopup::Destroy() {
    EnterCriticalSection(&cs_);
    wantVisible_ = false;
    hasData_ = false;
    HWND h = hwnd_;
    HANDLE th = thread_;
    thread_ = nullptr;
    HANDLE ev = readyEvent_;
    readyEvent_ = nullptr;
    LeaveCriticalSection(&cs_);

    if (!IsLoaderLockHeld()) {
        if (h && IsWindow(h)) {
            PostMessageW(h, kWmPopupQuit, 0, 0);
        }
        if (th) {
            WaitForSingleObject(th, 300);
            CloseHandle(th);
        }
        if (ev) {
            CloseHandle(ev);
        }
    }
}

bool InProcCandidatePopup::EnsureSurface(HDC screenDC, int needW, int needH) {
    if (!memDC_) {
        memDC_ = CreateCompatibleDC(screenDC);
        if (!memDC_) return false;
        SetBkMode(memDC_, TRANSPARENT);
    }
    if (hBmp_ && needW <= allocW_ && needH <= allocH_) {
        return true;
    }

    int newW = std::max({needW, allocW_, 720});
    newW = ((newW + 127) / 128) * 128;
    int newH = std::max({needH, allocH_, 120});
    newH = ((newH + 63) / 64) * 64;

    BITMAPINFO bi{};
    bi.bmiHeader.biSize = sizeof(BITMAPINFOHEADER);
    bi.bmiHeader.biWidth = newW;
    bi.bmiHeader.biHeight = -newH;
    bi.bmiHeader.biPlanes = 1;
    bi.bmiHeader.biBitCount = 32;
    bi.bmiHeader.biCompression = BI_RGB;

    void* bits = nullptr;
    HBITMAP bmp = CreateDIBSection(memDC_, &bi, DIB_RGB_COLORS, &bits, nullptr, 0);
    if (!bmp || !bits) return false;

    HBITMAP old = static_cast<HBITMAP>(SelectObject(memDC_, bmp));
    if (hBmp_) {
        DeleteObject(hBmp_);
    } else {
        oldBmp_ = old;
    }
    hBmp_ = bmp;
    bitsPtr_ = bits;
    allocW_ = newW;
    allocH_ = newH;
    return true;
}

void InProcCandidatePopup::EnsureFonts(int dpi, int fontPx) {
    if (fontPx <= 0) fontPx = 15;
    if (cachedDpi_ == dpi && cachedFontPx_ == fontPx && fontCand_) return;

    auto delFont = [](HFONT& f) {
        if (f) { DeleteObject(f); f = nullptr; }
    };
    delFont(fontNum_);
    delFont(fontCand_);
    delFont(fontCandBld_);
    delFont(fontBadge_);

    double scale = std::max(1.0, static_cast<double>(dpi) / 96.0);
    auto sc = [scale](double v) { return static_cast<int>(std::lround(v * scale)); };

    fontNum_ = CreatePopupFont(sc(static_cast<double>(fontPx) - 1.0), FW_NORMAL);
    fontCand_ = CreatePopupFont(sc(static_cast<double>(fontPx)), FW_NORMAL);
    fontCandBld_ = CreatePopupFont(sc(static_cast<double>(fontPx)), FW_MEDIUM);
    fontBadge_ = CreatePopupFont(sc(14.5), FW_SEMIBOLD);
    cachedDpi_ = dpi;
    cachedFontPx_ = fontPx;
}

void InProcCandidatePopup::FreeGdi() {
    if (hBmp_) {
        if (memDC_ && oldBmp_) SelectObject(memDC_, oldBmp_);
        DeleteObject(hBmp_);
        hBmp_ = nullptr;
        oldBmp_ = nullptr;
        bitsPtr_ = nullptr;
        allocW_ = 0;
        allocH_ = 0;
    }
    if (memDC_) {
        DeleteDC(memDC_);
        memDC_ = nullptr;
    }
    auto delFont = [](HFONT& f) {
        if (f) { DeleteObject(f); f = nullptr; }
    };
    delFont(fontNum_);
    delFont(fontCand_);
    delFont(fontCandBld_);
    delFont(fontBadge_);
    cachedDpi_ = 0;
    cachedFontPx_ = 0;
}

bool InProcCandidatePopup::IsSystemDarkModeCached() {
    ULONGLONG now = GetTickCount64();
    if (darkCheckedTick_ != 0 && (now - darkCheckedTick_) < 5000) {
        return darkCached_;
    }
    darkCheckedTick_ = now;
    HKEY hKey = nullptr;
    if (RegOpenKeyExW(HKEY_CURRENT_USER,
                      L"SOFTWARE\\Microsoft\\Windows\\CurrentVersion\\Themes\\Personalize",
                      0, KEY_READ, &hKey) == ERROR_SUCCESS) {
        DWORD val = 1;
        DWORD cb = sizeof(val);
        if (RegQueryValueExW(hKey, L"AppsUseLightTheme", nullptr, nullptr,
                             reinterpret_cast<BYTE*>(&val), &cb) == ERROR_SUCCESS) {
            darkCached_ = (val == 0);
        }
        RegCloseKey(hKey);
    }
    return darkCached_;
}

int InProcCandidatePopup::HitTestClient(int x, int y) const {
    if (!visible_) return -1;
    POINT pt{x, y};
    if (hasPager_) {
        if (PtInRect(&prevRect_, pt)) return -2;
        if (PtInRect(&nextRect_, pt)) return -3;
    }
    for (size_t i = 0; i < candRects_.size(); ++i) {
        if (PtInRect(&candRects_[i], pt)) return static_cast<int>(i);
    }
    return -1;
}

void InProcCandidatePopup::RenderOnPopupThread() {
    IpcResponse resp;
    IpcRect caret;
    bool wantVis = false;
    HWND hwnd = nullptr;

    EnterCriticalSection(&cs_);
    resp = sharedResp_;
    caret = sharedCaret_;
    wantVis = wantVisible_ && hasData_;
    hwnd = hwnd_;
    LeaveCriticalSection(&cs_);

    if (!hwnd || !IsWindow(hwnd)) return;

    bool isBadge = !(resp.show_popup && !resp.candidates.empty()) && !resp.mode_badge.empty();
    if (!wantVis || (!isBadge && (!resp.show_popup || resp.candidates.empty()))) {
        if (visible_) {
            KillTimer(hwnd, kBadgeTimerId);
            ShowWindow(hwnd, SW_HIDE);
            visible_ = false;
        }
        hoveredSlot_ = -1;
        candRects_.clear();
        hasPager_ = false;
        return;
    }
    if (isBadge) hoveredSlot_ = -1;
    size_t hoverCandCount = std::min<size_t>(resp.candidates.size(), 9);
    if (hoveredSlot_ >= static_cast<int>(hoverCandCount)) hoveredSlot_ = -1;
    int effHighlight = (hoveredSlot_ >= 0) ? hoveredSlot_ : resp.highlight;

    KillTimer(hwnd, kBadgeTimerId);
    if (isBadge) {
        SetTimer(hwnd, kBadgeTimerId, kModeBadgeDurationMs, nullptr);
    }

    int anchorX = 0, anchorY = 0, caretH = 22;
    if (caret.valid) {
        anchorX = caret.x;
        anchorY = caret.y;
        caretH = (caret.h > 0) ? caret.h : 22;
    } else {
        POINT pt{};
        GetCursorPos(&pt);
        anchorX = pt.x;
        anchorY = pt.y;
        caretH = 20;
    }

    RECT workArea{}, monArea{};
    int dpi = 96;
    QueryMonitorMetrics(anchorX, anchorY, workArea, monArea, dpi);
    if (caret.valid && caret.dpi > 0) {
        dpi = caret.dpi;
    }
    double scale = std::max(1.0, static_cast<double>(dpi) / 96.0);
    auto sc = [scale](double v) { return static_cast<int>(std::lround(v * scale)); };

    bool dark = false;
    if (resp.theme == "dark") dark = true;
    else if (resp.theme == "light") dark = false;
    else dark = IsSystemDarkModeCached();
    PopupPalette pal = MakePalette(dark);

    HDC screenDC = GetDC(nullptr);
    if (!screenDC) return;

    int fontPx = (resp.font_px > 0) ? resp.font_px : 15;
    EnsureFonts(dpi, fontPx);
    if (!EnsureSurface(screenDC, 32, 32)) {
        ReleaseDC(nullptr, screenDC);
        return;
    }

    int margin = sc(7);
    int padX = sc(6);
    int padY = sc(5);
    int itemPadL = sc(10);
    int itemPadR = sc(9);
    int itemPadY = sc(4);
    int itemGap = sc(2);
    int numGap = sc(4);
    double radius = 9.0 * scale;
    double pillRadius = 6.0 * scale;
    double shadowBlur = 7.0 * scale;

    struct MeasuredItem {
        std::wstring num;
        std::wstring text;
        int numW = 0;
        int txtW = 0;
        int itemW = 0;
        int itemH = 0;
    };
    std::vector<MeasuredItem> items;
    std::vector<RECT> candRects;
    RECT prevRect{}, nextRect{};

    bool hasPager = (resp.total_pages > 1);
    int cardW = 0, cardH = 0;

    if (isBadge) {
        SelectObject(memDC_, fontBadge_);
        SIZE bsz = MeasureTextW(memDC_, resp.mode_badge);
        cardW = std::max(static_cast<int>(bsz.cx) + sc(22), sc(44));
        cardH = static_cast<int>(bsz.cy) + sc(12);
    } else {
        int maxCandH = sc(static_cast<double>(fontPx) + 4.0);
        size_t count = std::min<size_t>(resp.candidates.size(), 9);
        items.reserve(count);
        for (size_t i = 0; i < count; ++i) {
            MeasuredItem mi;
            mi.num = std::to_wstring(i + 1) + L".";
            mi.text = resp.candidates[i];

            SelectObject(memDC_, fontNum_);
            SIZE nsz = MeasureTextW(memDC_, mi.num);
            mi.numW = nsz.cx;

            SelectObject(memDC_, (static_cast<int>(i) == effHighlight) ? fontCandBld_ : fontCand_);
            SIZE tsz = MeasureTextW(memDC_, mi.text);
            mi.txtW = tsz.cx;
            if (tsz.cy > maxCandH) maxCandH = tsz.cy;

            mi.itemH = maxCandH + itemPadY * 2;
            mi.itemW = itemPadL + mi.numW + numGap + mi.txtW + itemPadR;
            items.push_back(std::move(mi));
        }

        int pagerBtnW = sc(16);
        int pagerW = hasPager ? (pagerBtnW * 2 + sc(4)) : 0;

        if (resp.vertical) {
            int contentW = sc(120);
            for (const auto& it : items) contentW = std::max(contentW, it.itemW);
            cardW = padX * 2 + contentW;
            int yCur = margin + padY;
            for (const auto& it : items) {
                candRects.push_back({margin + padX, yCur, margin + cardW - padX, yCur + it.itemH});
                yCur += it.itemH + sc(2);
            }
            if (hasPager) {
                yCur += sc(2);
                int btnH = sc(18);
                int rx = margin + cardW - padX;
                nextRect = {rx - pagerBtnW, yCur, rx, yCur + btnH};
                prevRect = {rx - pagerBtnW * 2 - sc(2), yCur, rx - pagerBtnW - sc(2), yCur + btnH};
                yCur += btnH;
            }
            cardH = (yCur - margin) + padY;
        } else {
            int rowW = 0;
            for (size_t i = 0; i < items.size(); ++i) {
                if (i > 0) rowW += itemGap;
                rowW += items[i].itemW;
            }
            if (hasPager) rowW += sc(4) + pagerW;
            rowW = std::max(rowW, sc(96));
            cardW = padX * 2 + rowW;

            int yCur = margin + padY;
            int xCur = margin + padX;
            int rowH = maxCandH + itemPadY * 2;
            for (const auto& it : items) {
                candRects.push_back({xCur, yCur, xCur + it.itemW, yCur + rowH});
                xCur += it.itemW + itemGap;
            }
            if (hasPager) {
                int rx = margin + cardW - padX;
                nextRect = {rx - pagerBtnW, yCur, rx, yCur + rowH};
                prevRect = {rx - pagerBtnW * 2 - sc(2), yCur, rx - pagerBtnW - sc(2), yCur + rowH};
            }
            cardH = rowH + padY * 2;
        }
    }

    int winW = cardW + margin * 2;
    int winH = cardH + margin * 2;
    if (!EnsureSurface(screenDC, winW, winH)) {
        ReleaseDC(nullptr, screenDC);
        return;
    }

    int stride = allocW_ * 4;
    auto* pix = static_cast<uint8_t*>(bitsPtr_);

    PaintRoundedCard(pix, stride, winW, winH,
                     static_cast<double>(margin), static_cast<double>(margin),
                     static_cast<double>(margin + cardW), static_cast<double>(margin + cardH),
                     radius, pal.cardBg, pal.border, shadowBlur);

    if (isBadge) {
        SelectObject(memDC_, fontBadge_);
        SIZE bsz = MeasureTextW(memDC_, resp.mode_badge);
        int bx = margin + (cardW - bsz.cx) / 2;
        int by = margin + (cardH - bsz.cy) / 2;
        DrawTextOpaque(memDC_, resp.mode_badge, {bx, by, bx + bsz.cx + 2, by + bsz.cy + 2},
                       pal.badgeText, pix, stride, winH);
    } else {
        int barW = std::max(3, sc(3.5));
        for (size_t i = 0; i < candRects.size(); ++i) {
            if (static_cast<int>(i) == effHighlight) {
                const RECT& r = candRects[i];
                PaintRoundedPill(pix, stride, winW, winH, r, pillRadius, pal.activeBg);
                int barPadY = sc(5);
                RECT barR{r.left + sc(2), r.top + barPadY, r.left + sc(2) + barW, r.bottom - barPadY};
                PaintRoundedPill(pix, stride, winW, winH, barR, static_cast<double>(barW) * 0.5, pal.accentBar);
            }
        }

        for (size_t i = 0; i < items.size(); ++i) {
            const RECT& r = candRects[i];
            const auto& it = items[i];
            bool isHi = (static_cast<int>(i) == effHighlight);
            Rgba numCol = isHi ? pal.textActive : pal.textMuted;
            Rgba txtCol = isHi ? pal.textActive : pal.text;

            SelectObject(memDC_, fontNum_);
            RECT numR{r.left + itemPadL, r.top, r.left + itemPadL + it.numW + 2, r.bottom};
            DrawTextOpaque(memDC_, it.num, numR, numCol, pix, stride, winH);

            SelectObject(memDC_, isHi ? fontCandBld_ : fontCand_);
            RECT txtR{r.left + itemPadL + it.numW + numGap, r.top, r.right - itemPadR + 2, r.bottom};
            DrawTextOpaque(memDC_, it.text, txtR, txtCol, pix, stride, winH);
        }

        if (hasPager) {
            SelectObject(memDC_, fontNum_);
            Rgba prevCol = (resp.page <= 0) ? pal.border : pal.textMuted;
            Rgba nextCol = (resp.page + 1 >= resp.total_pages) ? pal.border : pal.textMuted;
            DrawTextOpaque(memDC_, L"\u2039", {prevRect.left + sc(4), prevRect.top, prevRect.right, prevRect.bottom},
                           prevCol, pix, stride, winH);
            DrawTextOpaque(memDC_, L"\u203A", {nextRect.left + sc(4), nextRect.top, nextRect.right, nextRect.bottom},
                           nextCol, pix, stride, winH);
        }
    }

    const RECT& clampRect = (anchorY >= workArea.bottom || anchorY < workArea.top) ? monArea : workArea;

    int posX = anchorX - margin;
    int posY = anchorY + caretH + sc(4) - margin;
    if (posY + winH - margin > clampRect.bottom - sc(6)) {
        posY = anchorY - winH + margin - sc(4);
    }
    if (posX + winW - margin > clampRect.right - sc(6)) {
        posX = clampRect.right - winW + margin - sc(6);
    }
    if (posX + margin < clampRect.left + sc(6)) {
        posX = clampRect.left - margin + sc(6);
    }
    if (posY + margin < clampRect.top + sc(6)) {
        posY = clampRect.top - margin + sc(6);
    }

    POINT ptDst{posX, posY};
    POINT ptSrc{0, 0};
    SIZE sz{winW, winH};
    BLENDFUNCTION blend{};
    blend.BlendOp = AC_SRC_OVER;
    blend.BlendFlags = 0;
    blend.SourceConstantAlpha = 255;
    blend.AlphaFormat = AC_SRC_ALPHA;

    candRects_ = candRects;
    prevRect_ = prevRect;
    nextRect_ = nextRect;
    hasPager_ = hasPager;

    UpdateLayeredWindow(hwnd, screenDC, &ptDst, &sz, memDC_, &ptSrc, 0, &blend, ULW_ALPHA);
    ReleaseDC(nullptr, screenDC);

    if (!visible_) {
        ShowWindow(hwnd, SW_SHOWNA);
        SetWindowPos(hwnd, HWND_TOPMOST, 0, 0, 0, 0,
                     SWP_NOMOVE | SWP_NOSIZE | SWP_NOACTIVATE | SWP_NOREDRAW);
        visible_ = true;
    }
}

LRESULT CALLBACK InProcCandidatePopup::WndProc(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    if (msg == WM_NCCREATE) {
        auto* cs = reinterpret_cast<CREATESTRUCTW*>(lp);
        SetWindowLongPtrW(hwnd, GWLP_USERDATA, reinterpret_cast<LONG_PTR>(cs->lpCreateParams));
        return DefWindowProcW(hwnd, msg, wp, lp);
    }
    if (msg == WM_NCDESTROY) {
        SetWindowLongPtrW(hwnd, GWLP_USERDATA, 0);
        return DefWindowProcW(hwnd, msg, wp, lp);
    }
    auto* self = reinterpret_cast<InProcCandidatePopup*>(GetWindowLongPtrW(hwnd, GWLP_USERDATA));
    if (!self) return DefWindowProcW(hwnd, msg, wp, lp);

    switch (msg) {
        case WM_MOUSEACTIVATE:
            return MA_NOACTIVATE;

        case WM_NCHITTEST: {
            POINT pt{GET_X_LPARAM(lp), GET_Y_LPARAM(lp)};
            ScreenToClient(hwnd, &pt);
            if (self->HitTestClient(pt.x, pt.y) != -1) return HTCLIENT;
            return HTTRANSPARENT;
        }

        case WM_MOUSEMOVE: {
            if (!self->visible_) return 0;
            int x = GET_X_LPARAM(lp);
            int y = GET_Y_LPARAM(lp);
            int hit = self->HitTestClient(x, y);
            int slot = (hit >= 0) ? hit : -1;
            if (slot != self->hoveredSlot_) {
                self->hoveredSlot_ = slot;
                self->RenderOnPopupThread();
            }
            TRACKMOUSEEVENT tme{};
            tme.cbSize = sizeof(tme);
            tme.dwFlags = TME_LEAVE;
            tme.hwndTrack = hwnd;
            TrackMouseEvent(&tme);
            return 0;
        }

        case WM_MOUSELEAVE:
            if (self->hoveredSlot_ != -1) {
                self->hoveredSlot_ = -1;
                if (self->visible_) self->RenderOnPopupThread();
            }
            return 0;

        case WM_LBUTTONDOWN:
            return 0;

        case WM_LBUTTONUP: {
            int x = GET_X_LPARAM(lp);
            int y = GET_Y_LPARAM(lp);
            int hit = self->HitTestClient(x, y);
            if (hit != -1) {
                HWND target = nullptr;
                UINT msg = 0;
                EnterCriticalSection(&self->cs_);
                target = self->notifyHwnd_;
                msg = self->notifyClickMsg_;
                LeaveCriticalSection(&self->cs_);
                if (target && msg) {
                    PostMessageW(target, msg, static_cast<WPARAM>(static_cast<INT_PTR>(hit)), 0);
                }
            }
            return 0;
        }

        case kWmPopupRender:
            self->RenderOnPopupThread();
            return 0;

        case kWmPopupHide:
            KillTimer(hwnd, kBadgeTimerId);
            if (self->visible_) {
                ShowWindow(hwnd, SW_HIDE);
                self->visible_ = false;
            }
            self->hoveredSlot_ = -1;
            self->candRects_.clear();
            self->hasPager_ = false;
            return 0;

        case kWmPopupQuit:
            DestroyWindow(hwnd);
            return 0;

        case WM_DESTROY:
            KillTimer(hwnd, kBadgeTimerId);
            self->visible_ = false;
            PostQuitMessage(0);
            return 0;

        case WM_TIMER:
            if (wp == kBadgeTimerId) {
                KillTimer(hwnd, kBadgeTimerId);
                EnterCriticalSection(&self->cs_);
                bool stillBadge = !self->sharedResp_.show_popup;
                if (stillBadge) {
                    self->sharedResp_.mode_badge.clear();
                    self->wantVisible_ = false;
                }
                LeaveCriticalSection(&self->cs_);
                if (stillBadge && self->visible_) {
                    ShowWindow(hwnd, SW_HIDE);
                    self->visible_ = false;
                }
            }
            return 0;

        default:
            break;
    }
    return DefWindowProcW(hwnd, msg, wp, lp);
}
