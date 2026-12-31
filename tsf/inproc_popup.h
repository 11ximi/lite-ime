#pragma once
#include <windows.h>
#include <msctf.h>
#include <string>
#include <vector>
#include "ipc_client.h"

// Isolated-thread, unowned, click-through UpdateLayeredWindow candidate bar used ONLY for
// Windows Immersive / high-ZBID hosts (SearchHost.exe, StartMenuExperienceHost.exe, etc.).
//
// Why this architecture (avoiding the Win11 SearchHost CoreWindow freeze present even in Rime Weasel):
// - Creating a Win32 WS_POPUP owned by SearchHost's CoreWindow/InputSite on SearchHost's UI thread
//   freezes SearchHost's XAML/WebView2 keyboard & pointer routing after the first character.
// - Instead, this popup runs on its own dedicated Win32 message-loop thread inside the host process,
//   passes hWndParent = nullptr (strictly unowned), sets WS_EX_TRANSPARENT | WS_EX_NOACTIVATE
//   (100% click-through & zero focus steal), and uses CreateWindowInBand(..., nullptr, ..., hostBand)
//   so it floats cleanly above Taskbar Search / Start Menu with zero interference to CoreWindow.
class InProcCandidatePopup {
public:
    InProcCandidatePopup();
    ~InProcCandidatePopup();

    // Reads the host's Z-Order Band integer (never used as an owner HWND!) and checks whether
    // this host should use the in-process overlay (TF_TMF_IMMERSIVEMODE or band > ZBID_DESKTOP
    // or known immersive shell host process).
    static bool QueryHostMode(DWORD activateFlags, ITfContext* pic, const std::string& appName, DWORD& outBand);

    // Non-blocking snapshot push (safe from any thread; only posts a message to the popup thread).
    void Update(DWORD hostBand, const IpcResponse& resp, const IpcRect& caret);
    void UpdateCaret(DWORD hostBand, const IpcRect& caret);
    void Hide();
    void Destroy();
    void SetNotifyTarget(HWND hwnd, UINT clickMsg);

private:
    bool EnsureThread(DWORD hostBand);
    static DWORD WINAPI ThreadEntry(LPVOID param);
    void RunThreadLoop(DWORD initialBand);

    bool CreatePopupWindow(DWORD band);
    bool EnsureSurface(HDC screenDC, int needW, int needH);
    void EnsureFonts(int dpi, int fontPx);
    void FreeGdi();
    void RenderOnPopupThread();
    bool IsSystemDarkModeCached();
    int HitTestClient(int x, int y) const;

    static LRESULT CALLBACK WndProc(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp);

    CRITICAL_SECTION cs_;
    bool csInit_ = false;

    // Thread lifecycle (synchronized via cs_ + readyEvent_)
    HANDLE thread_ = nullptr;
    HANDLE readyEvent_ = nullptr;
    DWORD initialBand_ = 1;
    HWND hwnd_ = nullptr;
    DWORD boundBand_ = 0;

    // Shared snapshot state written by TSF thread under cs_, read by popup thread under cs_
    bool hasData_ = false;
    bool wantVisible_ = false;
    DWORD targetBand_ = 1;
    IpcResponse sharedResp_;
    IpcRect sharedCaret_;

    // Popup-thread-only state (never touched by TSF thread!)
    bool visible_ = false;
    HDC memDC_ = nullptr;
    HBITMAP hBmp_ = nullptr;
    HBITMAP oldBmp_ = nullptr;
    void* bitsPtr_ = nullptr;
    int allocW_ = 0;
    int allocH_ = 0;
    int cachedDpi_ = 0;
    int cachedFontPx_ = 0;
    HFONT fontNum_ = nullptr;
    HFONT fontCand_ = nullptr;
    HFONT fontCandBld_ = nullptr;
    HFONT fontBadge_ = nullptr;
    bool darkCached_ = false;
    ULONGLONG darkCheckedTick_ = 0;

    // Popup-thread-only geometry for mouse hit testing
    std::vector<RECT> candRects_;
    RECT prevRect_{};
    RECT nextRect_{};
    bool hasPager_ = false;
    int hoveredSlot_ = -1;

    // Click action target (TSF helper message window + registered message)
    HWND notifyHwnd_ = nullptr;
    UINT notifyClickMsg_ = 0;
};
