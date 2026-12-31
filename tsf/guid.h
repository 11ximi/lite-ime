#pragma once
#include <windows.h>
#include <msctf.h>

// {8E6D2F91-4B3A-4F8C-9A15-7C2E1B40D5A1}
static const CLSID CLSID_LiteImeTextService = {
    0x8e6d2f91, 0x4b3a, 0x4f8c, {0x9a, 0x15, 0x7c, 0x2e, 0x1b, 0x40, 0xd5, 0xa1}
};

// {3F91C420-8D67-4E51-B2A8-5E49F1C08B73}
static const GUID GUID_LiteImeProfile = {
    0x3f91c420, 0x8d67, 0x4e51, {0xb2, 0xa8, 0x5e, 0x49, 0xf1, 0xc0, 0x8b, 0x73}
};

// {9B4A1E72-5C83-4D62-A71F-3E82C905F4D2}
static const GUID GUID_LiteImeDisplayAttrInput = {
    0x9b4a1e72, 0x5c83, 0x4d62, {0xa7, 0x1f, 0x3e, 0x82, 0xc9, 0x05, 0xf4, 0xd2}
};

// {C1F0A842-2E7B-4D19-9A34-61B8E20F5C11}
static const GUID GUID_LiteImePreservedCtrlSpace = {
    0xc1f0a842, 0x2e7b, 0x4d19, {0x9a, 0x34, 0x61, 0xb8, 0xe2, 0x0f, 0x5c, 0x11}
};

// {D2A4B953-3F8C-4E2A-8B45-72C9F31A6D22}
static const GUID GUID_LiteImePreservedCtrlPeriod = {
    0xd2a4b953, 0x3f8c, 0x4e2a, {0x8b, 0x45, 0x72, 0xc9, 0xf3, 0x1a, 0x6d, 0x22}
};

// {E3B5C064-4A9D-4F3B-9C56-83DAF42B7E33}
static const GUID GUID_LiteImeCandidateListUIElement = {
    0xe3b5c064, 0x4a9d, 0x4f3b, {0x9c, 0x56, 0x83, 0xda, 0xf4, 0x2b, 0x7e, 0x33}
};

static const LANGID LITEIME_LANGID = MAKELANGID(LANG_CHINESE, SUBLANG_CHINESE_SIMPLIFIED); // 0x0804
static const wchar_t* LITEIME_DISPLAY_NAME = L"Lite IME";
static const wchar_t* LITEIME_COMMIT_MSG = L"LiteIME_CommitNotify";
