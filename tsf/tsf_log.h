#pragma once
#include <windows.h>
#include <cstdarg>
#include <cstdio>

// Lightweight append-only diagnostic logger for TSF DLL (%TEMP%\lite-ime-tsf.log, capped at 128 KB).
inline void TsfLogf(const char* fmt, ...) {
    wchar_t tmpDir[MAX_PATH]{};
    DWORD n = GetTempPathW(MAX_PATH, tmpDir);
    if (n == 0 || n >= MAX_PATH - 32) return;
    wchar_t logPath[MAX_PATH]{};
    swprintf_s(logPath, L"%slite-ime-tsf.log", tmpDir);

    HANDLE h = CreateFileW(logPath, FILE_APPEND_DATA, FILE_SHARE_READ | FILE_SHARE_WRITE,
                           nullptr, OPEN_ALWAYS, FILE_ATTRIBUTE_NORMAL, nullptr);
    if (h == INVALID_HANDLE_VALUE) return;

    LARGE_INTEGER sz{};
    if (GetFileSizeEx(h, &sz) && sz.QuadPart > 128 * 1024) {
        CloseHandle(h);
        DeleteFileW(logPath);
        h = CreateFileW(logPath, FILE_APPEND_DATA, FILE_SHARE_READ | FILE_SHARE_WRITE,
                        nullptr, OPEN_ALWAYS, FILE_ATTRIBUTE_NORMAL, nullptr);
        if (h == INVALID_HANDLE_VALUE) return;
    }

    SYSTEMTIME st{};
    GetLocalTime(&st);
    char msg[512];
    va_list ap;
    va_start(ap, fmt);
    int mlen = vsnprintf(msg, sizeof(msg), fmt, ap);
    va_end(ap);
    if (mlen < 0) {
        CloseHandle(h);
        return;
    }

    char line[640];
    int len = snprintf(line, sizeof(line), "%02d:%02d:%02d.%03d [pid=%lu] %s\r\n",
                       st.wHour, st.wMinute, st.wSecond, st.wMilliseconds,
                       static_cast<unsigned long>(GetCurrentProcessId()), msg);
    if (len > 0) {
        DWORD written = 0;
        WriteFile(h, line, static_cast<DWORD>(len), &written, nullptr);
    }
    CloseHandle(h);
}
