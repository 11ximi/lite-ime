#pragma once
#include <windows.h>
#include <string>
#include <vector>
#include <cstdint>

struct IpcRect {
    int x = 0;
    int y = 0;
    int w = 0;
    int h = 0;
    int dpi = 96;
    bool valid = false;
};

struct IpcResponse {
    bool ok = false;
    bool eat = false;
    bool show_popup = false;
    std::wstring preedit;
    std::wstring commit;
    std::vector<std::wstring> candidates;
    std::vector<std::wstring> all_candidates;
    int page_size = 0;
    int page = 0;
    int total_pages = 0;
    int highlight = 0;
    std::string mode;
    std::wstring mode_badge;
    bool vertical = false;
    int font_px = 15;
    std::string theme;
};

// Zero-dependency Win32 Named Pipe client with strict timeout & circuit-breaker failover.
// Guarantees host applications (VS Code, Chrome, Notepad, Word, SearchHost) NEVER hang if LiteIME.exe is offline.
class IpcClient {
public:
    IpcClient();
    ~IpcClient();

    bool SendKey(bool isTest, uint32_t vk, char ch, uint32_t mods, bool down,
                 const IpcRect& rect, uint64_t hwnd, const std::string& app, bool inProcUI, IpcResponse& out);
    bool SendFocus(bool active, bool password, uint64_t hwnd, const std::string& app, bool inProcUI, IpcResponse& out);
    bool SendCaret(const IpcRect& rect, uint64_t hwnd);
    bool SendReset(uint64_t hwnd);
    bool SendToggleMode(IpcResponse& out);
    bool SendShiftTap(uint64_t hwnd, const std::string& app, bool inProcUI, IpcResponse& out);
    bool SendSelect(int slot, IpcResponse& out);
    bool SendPage(int delta, IpcResponse& out);
    bool PollCommit(IpcResponse& out);

    void Disconnect();

private:
    bool EnsureConnected();
    void TryAutoStartDaemon();
    bool ExchangeLine(const std::string& reqJson, IpcResponse& out);

    static std::wstring Utf8ToWide(const std::string& s);
    static std::string EscapeJson(const std::string& s);
    static bool ParseResponse(const std::string& json, IpcResponse& out);

    uint64_t instance_ = 0;
    uint64_t sequence_ = 0;
    uint64_t host_ = 0;
    HANDLE pipe_ = INVALID_HANDLE_VALUE;
    ULONGLONG cooldownUntilMs_ = 0;
    ULONGLONG lastSpawnAttemptMs_ = 0;
    std::wstring pipePath_;
};
