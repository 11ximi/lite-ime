#include "ipc_client.h"
#include "tsf_log.h"
#include <cstdio>
#include <sstream>

extern HINSTANCE g_hInst;

namespace {
constexpr DWORD kConnectTimeoutMs = 60;
constexpr DWORD kIoTimeoutMs = 250;
constexpr ULONGLONG kOfflineCooldownMs = 1200;
constexpr ULONGLONG kAfterSpawnCooldownMs = 300;
constexpr ULONGLONG kSpawnThrottleMs = 5000;
}

IpcClient::IpcClient() {
    LARGE_INTEGER stamp{};
    QueryPerformanceCounter(&stamp);
    instance_ = static_cast<uint64_t>(stamp.QuadPart);
    DWORD sid = 0;
    ProcessIdToSessionId(GetCurrentProcessId(), &sid);
    wchar_t buf[128];
    swprintf_s(buf, L"\\\\.\\pipe\\lite-ime-%lu", sid);
    pipePath_ = buf;
}

IpcClient::~IpcClient() {
    Disconnect();
}

void IpcClient::Disconnect() {
    if (pipe_ != INVALID_HANDLE_VALUE) {
        CloseHandle(pipe_);
        pipe_ = INVALID_HANDLE_VALUE;
    }
}

static std::wstring ResolveLiteImeExePath() {
    // 1. Check alongside this DLL (portable / dev layout)
    if (g_hInst) {
        wchar_t dllPath[MAX_PATH]{};
        DWORD n = GetModuleFileNameW(g_hInst, dllPath, MAX_PATH);
        if (n > 0 && n < MAX_PATH) {
            std::wstring dir(dllPath, n);
            size_t slash = dir.find_last_of(L"\\/");
            if (slash != std::wstring::npos) {
                std::wstring candidate = dir.substr(0, slash + 1) + L"LiteIME.exe";
                if (GetFileAttributesW(candidate.c_str()) != INVALID_FILE_ATTRIBUTES) {
                    return candidate;
                }
            }
        }
    }
    // 2. Check HKLM InstallLocation (standard when DLL lives in C:\Windows\System32\LiteImeTSF.dll)
    HKEY hKey = nullptr;
    if (RegOpenKeyExW(HKEY_LOCAL_MACHINE,
                      L"SOFTWARE\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\io.lite-ime.desktop",
                      0, KEY_READ | KEY_WOW64_64KEY, &hKey) == ERROR_SUCCESS) {
        wchar_t instDir[MAX_PATH]{};
        DWORD cb = sizeof(instDir);
        DWORD type = 0;
        if (RegQueryValueExW(hKey, L"InstallLocation", nullptr, &type,
                             reinterpret_cast<BYTE*>(instDir), &cb) == ERROR_SUCCESS &&
            (type == REG_SZ || type == REG_EXPAND_SZ)) {
            RegCloseKey(hKey);
            std::wstring dir(instDir);
            while (!dir.empty() && (dir.back() == L'\\' || dir.back() == L'/')) dir.pop_back();
            std::wstring candidate = dir + L"\\LiteIME.exe";
            if (GetFileAttributesW(candidate.c_str()) != INVALID_FILE_ATTRIBUTES) {
                return candidate;
            }
        } else {
            RegCloseKey(hKey);
        }
    }
    return L"";
}

void IpcClient::TryAutoStartDaemon() {
    ULONGLONG now = GetTickCount64();
    if (now < lastSpawnAttemptMs_ + kSpawnThrottleMs) {
        return;
    }
    lastSpawnAttemptMs_ = now;

    std::wstring exePath = ResolveLiteImeExePath();
    if (exePath.empty()) {
        TsfLogf("AutoStart skipped: LiteIME.exe not found");
        return;
    }
    std::wstring dir = exePath;
    size_t slash = dir.find_last_of(L"\\/");
    if (slash != std::wstring::npos) dir.resize(slash);

    std::wstring cmdLine = L"\"" + exePath + L"\" -minimized";
    STARTUPINFOW si{};
    si.cb = sizeof(si);
    PROCESS_INFORMATION pi{};
    if (CreateProcessW(exePath.c_str(), &cmdLine[0], nullptr, nullptr, FALSE,
                       DETACHED_PROCESS | CREATE_NO_WINDOW, nullptr, dir.c_str(), &si, &pi)) {
        CloseHandle(pi.hThread);
        CloseHandle(pi.hProcess);
        TsfLogf("AutoStart spawned LiteIME.exe (pid=%lu)", static_cast<unsigned long>(pi.dwProcessId));
        cooldownUntilMs_ = now + kAfterSpawnCooldownMs;
    } else {
        TsfLogf("AutoStart CreateProcessW failed err=%lu", static_cast<unsigned long>(GetLastError()));
    }
}

bool IpcClient::EnsureConnected() {
    if (pipe_ != INVALID_HANDLE_VALUE) {
        return true;
    }
    ULONGLONG now = GetTickCount64();
    if (now < cooldownUntilMs_) {
        return false;
    }
    HANDLE h = CreateFileW(
        pipePath_.c_str(),
        GENERIC_READ | GENERIC_WRITE,
        0,
        nullptr,
        OPEN_EXISTING,
        FILE_FLAG_OVERLAPPED,
        nullptr);
    if (h == INVALID_HANDLE_VALUE) {
        if (GetLastError() == ERROR_PIPE_BUSY) {
            if (WaitNamedPipeW(pipePath_.c_str(), kConnectTimeoutMs)) {
                h = CreateFileW(pipePath_.c_str(), GENERIC_READ | GENERIC_WRITE, 0, nullptr,
                                OPEN_EXISTING, FILE_FLAG_OVERLAPPED, nullptr);
            }
        }
    }
    if (h == INVALID_HANDLE_VALUE) {
        DWORD err = GetLastError();
        TsfLogf("IPC connect failed pipe=%ls err=%lu", pipePath_.c_str(), static_cast<unsigned long>(err));
        cooldownUntilMs_ = now + kOfflineCooldownMs;
        if (err == ERROR_FILE_NOT_FOUND) {
            TryAutoStartDaemon();
        }
        return false;
    }
    TsfLogf("IPC connected pipe=%ls", pipePath_.c_str());
    pipe_ = h;
    return true;
}

static bool OverlappedWriteAll(HANDLE h, const char* data, DWORD len, DWORD timeoutMs) {
    OVERLAPPED ov{};
    ov.hEvent = CreateEventW(nullptr, TRUE, FALSE, nullptr);
    if (!ov.hEvent) return false;

    DWORD written = 0;
    BOOL ok = WriteFile(h, data, len, &written, &ov);
    if (!ok) {
        DWORD err = GetLastError();
        if (err != ERROR_IO_PENDING) {
            CloseHandle(ov.hEvent);
            SetLastError(err);
            return false;
        }
        DWORD w = WaitForSingleObject(ov.hEvent, timeoutMs);
        if (w != WAIT_OBJECT_0) {
            CancelIoEx(h, &ov);
            // CRITICAL: CancelIoEx is asynchronous — wait for cancellation to complete
            // before destroying stack-allocated OVERLAPPED to prevent stack corruption.
            GetOverlappedResult(h, &ov, &written, TRUE);
            CloseHandle(ov.hEvent);
            SetLastError(WAIT_TIMEOUT);
            return false;
        }
        if (!GetOverlappedResult(h, &ov, &written, FALSE)) {
            err = GetLastError();
            CloseHandle(ov.hEvent);
            SetLastError(err);
            return false;
        }
    }
    CloseHandle(ov.hEvent);
    return written == len;
}

static bool OverlappedReadLine(HANDLE h, std::string& line, DWORD timeoutMs) {
    line.clear();
    OVERLAPPED ov{};
    ov.hEvent = CreateEventW(nullptr, TRUE, FALSE, nullptr);
    if (!ov.hEvent) return false;

    ULONGLONG deadline = GetTickCount64() + timeoutMs;
    char buf[4096];
    for (;;) {
        ULONGLONG now = GetTickCount64();
        if (now >= deadline) {
            CloseHandle(ov.hEvent);
            return false;
        }
        ResetEvent(ov.hEvent);
        DWORD got = 0;
        BOOL ok = ReadFile(h, buf, sizeof(buf), &got, &ov);
        if (!ok) {
            DWORD err = GetLastError();
            if (err != ERROR_IO_PENDING) {
                CloseHandle(ov.hEvent);
                SetLastError(err);
                return false;
            }
            DWORD rem = static_cast<DWORD>(deadline - now);
            DWORD w = WaitForSingleObject(ov.hEvent, rem);
            if (w != WAIT_OBJECT_0) {
                CancelIoEx(h, &ov);
                // CRITICAL: Wait for async cancel completion before returning & freeing stack buf/ov.
                GetOverlappedResult(h, &ov, &got, TRUE);
                CloseHandle(ov.hEvent);
                SetLastError(WAIT_TIMEOUT);
                return false;
            }
            if (!GetOverlappedResult(h, &ov, &got, FALSE)) {
                err = GetLastError();
                CloseHandle(ov.hEvent);
                SetLastError(err);
                return false;
            }
        }
        if (got == 0) {
            CloseHandle(ov.hEvent);
            SetLastError(ERROR_BROKEN_PIPE);
            return false;
        }
        line.append(buf, got);
        size_t nl = line.find('\n');
        if (nl != std::string::npos) {
            line.resize(nl);
            CloseHandle(ov.hEvent);
            return true;
        }
        if (line.size() > 65536) {
            CloseHandle(ov.hEvent);
            return false;
        }
    }
}

bool IpcClient::ExchangeLine(const std::string& reqJson, IpcResponse& out) {
    out = IpcResponse{};
    const auto id = std::to_string(GetCurrentProcessId()) + "-" + std::to_string(instance_) +
                    "-" + std::to_string(++sequence_);
    const auto request = reqJson.substr(0, reqJson.size() - 1) + ",\"request_id\":\"" + id + "\"";
    bool awaitingReply = false;
    for (int attempt = 0; attempt < 2; ++attempt) {
        if (!EnsureConnected()) {
            return false;
        }
        std::string payload = request + (awaitingReply ? ",\"retry\":true}\n" : "}\n");
        if (!OverlappedWriteAll(pipe_, payload.data(), static_cast<DWORD>(payload.size()), kIoTimeoutMs)) {
            DWORD err = GetLastError();
            TsfLogf("IPC write failed/timeout err=%lu", static_cast<unsigned long>(err));
            Disconnect();
            if (attempt == 0 && (err == ERROR_NO_DATA || err == ERROR_BROKEN_PIPE || err == ERROR_PIPE_NOT_CONNECTED)) {
                // Daemon may have just restarted (e.g. hot upgrade); reconnect immediately once.
                cooldownUntilMs_ = 0;
                continue;
            }
            cooldownUntilMs_ = GetTickCount64() + kOfflineCooldownMs;
            return false;
        }
        awaitingReply = true;
        std::string respLine;
        if (!OverlappedReadLine(pipe_, respLine, kIoTimeoutMs)) {
            DWORD err = GetLastError();
            TsfLogf("IPC read failed/timeout err=%lu", static_cast<unsigned long>(err));
            Disconnect();
            if (attempt == 0 && (err == ERROR_BROKEN_PIPE || err == ERROR_NO_DATA || err == ERROR_PIPE_NOT_CONNECTED)) {
                cooldownUntilMs_ = 0;
                continue;
            }
            cooldownUntilMs_ = GetTickCount64() + kOfflineCooldownMs;
            return false;
        }
        return ParseResponse(respLine, out);
    }
    return false;
}

bool IpcClient::SendKey(bool isTest, uint32_t vk, char ch, uint32_t mods, bool down,
                        const IpcRect& rect, uint64_t hwnd, const std::string& app, bool inProcUI, IpcResponse& out) {
    std::ostringstream os;
    host_ = hwnd;
    os << "{\"op\":\"" << (isTest ? "test_key" : "key") << "\""
       << ",\"vk\":" << vk
       << ",\"mods\":" << mods
       << ",\"down\":" << (down ? "true" : "false")
       << ",\"hwnd\":" << hwnd;
    if (inProcUI) {
        os << ",\"inproc_ui\":true";
    }
    if (ch >= 32 && ch < 127) {
        std::string s(1, ch);
        os << ",\"ch\":\"" << EscapeJson(s) << "\"";
    }
    if (!app.empty()) {
        os << ",\"app\":\"" << EscapeJson(app) << "\"";
    }
    if (rect.valid) {
        os << ",\"rect\":{\"x\":" << rect.x << ",\"y\":" << rect.y
           << ",\"w\":" << rect.w << ",\"h\":" << rect.h
           << ",\"dpi\":" << (rect.dpi > 0 ? rect.dpi : 96) << "}";
    }
    os << "}";
    return ExchangeLine(os.str(), out);
}

bool IpcClient::SendFocus(bool active, bool password, uint64_t hwnd, const std::string& app, bool inProcUI, IpcResponse& out) {
    std::ostringstream os;
    host_ = hwnd;
    os << "{\"op\":\"focus\",\"active\":" << (active ? "true" : "false")
       << ",\"password\":" << (password ? "true" : "false")
       << ",\"hwnd\":" << hwnd;
    if (inProcUI) {
        os << ",\"inproc_ui\":true";
    }
    if (!app.empty()) {
        os << ",\"app\":\"" << EscapeJson(app) << "\"";
    }
    os << "}";
    return ExchangeLine(os.str(), out);
}

bool IpcClient::SendCaret(const IpcRect& rect, uint64_t hwnd) {
    if (!rect.valid) return false;
    std::ostringstream os;
    os << "{\"op\":\"caret\",\"hwnd\":" << hwnd
       << ",\"rect\":{\"x\":" << rect.x << ",\"y\":" << rect.y
       << ",\"w\":" << rect.w << ",\"h\":" << rect.h
       << ",\"dpi\":" << (rect.dpi > 0 ? rect.dpi : 96) << "}}";
    IpcResponse resp;
    return ExchangeLine(os.str(), resp);
}

bool IpcClient::SendReset(uint64_t hwnd) {
    std::ostringstream os;
    os << "{\"op\":\"reset\",\"hwnd\":" << hwnd << "}";
    IpcResponse resp;
    return ExchangeLine(os.str(), resp);
}

bool IpcClient::SendToggleMode(IpcResponse& out) {
    return ExchangeLine("{\"op\":\"toggle_mode\",\"hwnd\":" + std::to_string(host_) + "}", out);
}

// A physical Shift tap, unlike a language bar click, comes from a checked
// editable context. Send the same host identity as an ordinary keystroke.
bool IpcClient::SendShiftTap(uint64_t hwnd, const std::string& app, bool inProcUI, IpcResponse& out) {
    if (!hwnd) return false;
    host_ = hwnd;
    std::ostringstream os;
    os << "{\"op\":\"toggle_mode\",\"active\":true,\"hwnd\":" << hwnd
       << ",\"app\":\"" << EscapeJson(app) << "\"";
    if (inProcUI) os << ",\"inproc_ui\":true";
    os << "}";
    return ExchangeLine(os.str(), out);
}

bool IpcClient::SendSelect(int slot, IpcResponse& out) {
    std::ostringstream os;
    os << "{\"op\":\"select\",\"slot\":" << slot << ",\"hwnd\":" << host_ << "}";
    return ExchangeLine(os.str(), out);
}

bool IpcClient::SendPage(int delta, IpcResponse& out) {
    std::ostringstream os;
    os << "{\"op\":\"page\",\"delta\":" << delta << ",\"hwnd\":" << host_ << "}";
    return ExchangeLine(os.str(), out);
}

bool IpcClient::PollCommit(IpcResponse& out) {
    return ExchangeLine("{\"op\":\"poll_commit\",\"hwnd\":" + std::to_string(host_) + "}", out);
}

std::wstring IpcClient::Utf8ToWide(const std::string& s) {
    if (s.empty()) return L"";
    int n = MultiByteToWideChar(CP_UTF8, 0, s.data(), static_cast<int>(s.size()), nullptr, 0);
    if (n <= 0) return L"";
    std::wstring w(n, L'\0');
    MultiByteToWideChar(CP_UTF8, 0, s.data(), static_cast<int>(s.size()), &w[0], n);
    return w;
}

std::string IpcClient::EscapeJson(const std::string& s) {
    std::string out;
    out.reserve(s.size() + 4);
    for (char c : s) {
        switch (c) {
            case '"': out += "\\\""; break;
            case '\\': out += "\\\\"; break;
            case '\n': out += "\\n"; break;
            case '\r': out += "\\r"; break;
            case '\t': out += "\\t"; break;
            default: out.push_back(c); break;
        }
    }
    return out;
}

static bool ExtractBoolField(const std::string& j, const char* key, bool& val) {
    std::string needle = std::string("\"") + key + "\":";
    size_t p = j.find(needle);
    if (p == std::string::npos) return false;
    p += needle.size();
    while (p < j.size() && j[p] == ' ') ++p;
    if (j.compare(p, 4, "true") == 0) { val = true; return true; }
    if (j.compare(p, 5, "false") == 0) { val = false; return true; }
    return false;
}

static bool ExtractIntField(const std::string& j, const char* key, int& val) {
    std::string needle = std::string("\"") + key + "\":";
    size_t p = j.find(needle);
    if (p == std::string::npos) return false;
    p += needle.size();
    while (p < j.size() && j[p] == ' ') ++p;
    if (p >= j.size()) return false;
    bool neg = false;
    if (j[p] == '-') { neg = true; ++p; }
    if (p >= j.size() || j[p] < '0' || j[p] > '9') return false;
    int v = 0;
    while (p < j.size() && j[p] >= '0' && j[p] <= '9') {
        v = v * 10 + (j[p++] - '0');
    }
    val = neg ? -v : v;
    return true;
}

static void AppendUtf8Codepoint(std::string& out, unsigned int cp) {
    if (cp < 0x80) {
        out.push_back(static_cast<char>(cp));
    } else if (cp < 0x800) {
        out.push_back(static_cast<char>(0xC0 | (cp >> 6)));
        out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    } else if (cp < 0x10000) {
        out.push_back(static_cast<char>(0xE0 | (cp >> 12)));
        out.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
        out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    } else if (cp <= 0x10FFFF) {
        out.push_back(static_cast<char>(0xF0 | (cp >> 18)));
        out.push_back(static_cast<char>(0x80 | ((cp >> 12) & 0x3F)));
        out.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
        out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    } else {
        out += "\xEF\xBF\xBD"; // U+FFFD
    }
}

static bool ParseHex4(const std::string& j, size_t at, unsigned int& out) {
    if (at + 4 > j.size()) return false;
    unsigned int v = 0;
    for (size_t i = 0; i < 4; ++i) {
        char c = j[at + i];
        v <<= 4;
        if (c >= '0' && c <= '9') v |= static_cast<unsigned int>(c - '0');
        else if (c >= 'a' && c <= 'f') v |= static_cast<unsigned int>(c - 'a' + 10);
        else if (c >= 'A' && c <= 'F') v |= static_cast<unsigned int>(c - 'A' + 10);
        else return false;
    }
    out = v;
    return true;
}

static bool ParseJsonStringAt(const std::string& j, size_t& p, std::string& out) {
    out.clear();
    while (p < j.size()) {
        char c = j[p++];
        if (c == '"') return true;
        if (c == '\\' && p < j.size()) {
            char esc = j[p++];
            switch (esc) {
                case '"': out.push_back('"'); break;
                case '\\': out.push_back('\\'); break;
                case '/': out.push_back('/'); break;
                case 'b': out.push_back('\b'); break;
                case 'f': out.push_back('\f'); break;
                case 'n': out.push_back('\n'); break;
                case 'r': out.push_back('\r'); break;
                case 't': out.push_back('\t'); break;
                case 'u': {
                    unsigned int cp = 0;
                    if (!ParseHex4(j, p, cp)) break;
                    p += 4;
                    // JSON encodes characters outside the BMP as UTF-16 surrogate pairs.
                    if (cp >= 0xD800 && cp <= 0xDBFF && p + 6 <= j.size() &&
                        j[p] == '\\' && j[p + 1] == 'u') {
                        unsigned int lo = 0;
                        if (ParseHex4(j, p + 2, lo) && lo >= 0xDC00 && lo <= 0xDFFF) {
                            p += 6;
                            cp = 0x10000u + ((cp - 0xD800u) << 10) + (lo - 0xDC00u);
                        }
                    }
                    if (cp >= 0xD800 && cp <= 0xDFFF) {
                        cp = 0xFFFD; // unpaired surrogate
                    }
                    AppendUtf8Codepoint(out, cp);
                    break;
                }
                default: out.push_back(esc); break;
            }
        } else {
            out.push_back(c);
        }
    }
    return false;
}

static bool ExtractStringField(const std::string& j, const char* key, std::string& out) {
    std::string needle = std::string("\"") + key + "\":\"";
    size_t p = j.find(needle);
    if (p == std::string::npos) return false;
    p += needle.size();
    return ParseJsonStringAt(j, p, out);
}

static void ExtractStringArrayField(const std::string& j, const char* key, std::vector<std::string>& out) {
    out.clear();
    std::string needle = std::string("\"") + key + "\":[";
    size_t p = j.find(needle);
    if (p == std::string::npos) return;
    p += needle.size();
    while (p < j.size()) {
        while (p < j.size() && (j[p] == ' ' || j[p] == ',' || j[p] == '\t')) ++p;
        if (p >= j.size() || j[p] == ']') break;
        if (j[p] != '"') break;
        ++p;
        std::string item;
        if (!ParseJsonStringAt(j, p, item)) break;
        out.push_back(std::move(item));
    }
}

bool IpcClient::ParseResponse(const std::string& json, IpcResponse& out) {
    ExtractBoolField(json, "ok", out.ok);
    ExtractBoolField(json, "eat", out.eat);
    ExtractBoolField(json, "show_popup", out.show_popup);
    ExtractBoolField(json, "vertical", out.vertical);
    ExtractIntField(json, "page", out.page);
    ExtractIntField(json, "page_size", out.page_size);
    ExtractIntField(json, "total_pages", out.total_pages);
    ExtractIntField(json, "highlight", out.highlight);
    ExtractIntField(json, "font_px", out.font_px);
    std::string preUtf8, comUtf8, badgeUtf8;
    if (ExtractStringField(json, "preedit", preUtf8)) {
        out.preedit = Utf8ToWide(preUtf8);
    }
    if (ExtractStringField(json, "commit", comUtf8)) {
        out.commit = Utf8ToWide(comUtf8);
    }
    if (ExtractStringField(json, "mode_badge", badgeUtf8)) {
        out.mode_badge = Utf8ToWide(badgeUtf8);
    }
    ExtractStringField(json, "mode", out.mode);
    ExtractStringField(json, "theme", out.theme);
    std::vector<std::string> candsUtf8;
    ExtractStringArrayField(json, "candidates", candsUtf8);
    out.candidates.reserve(candsUtf8.size());
    for (const auto& s : candsUtf8) {
        out.candidates.push_back(Utf8ToWide(s));
    }
    std::vector<std::string> allUtf8;
    ExtractStringArrayField(json, "all_candidates", allUtf8);
    out.all_candidates.reserve(allUtf8.size());
    for (const auto& s : allUtf8) {
        out.all_candidates.push_back(Utf8ToWide(s));
    }
    return out.ok;
}
