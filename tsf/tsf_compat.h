#pragma once
#include <windows.h>
#include <msctf.h>
#include <ctfutb.h>

// MinGW-w64's msctf.h omits several Vista/Win8 TSF interfaces and capability GUIDs
// present in the Microsoft Windows SDK. Guard each declaration so MSVC uses its
// native SDK definitions untouched and MinGW-w64 cross-builds cleanly.

#ifndef TF_CLIENTID_NULL
#define TF_CLIENTID_NULL ((TfClientId)0)
#endif

#ifndef TF_INVALID_GUIDATOM
#define TF_INVALID_GUIDATOM ((TfGuidAtom)0)
#endif

#ifndef TF_INVALID_UIELEMENTID
#define TF_INVALID_UIELEMENTID ((DWORD)-1)
#endif

#ifndef TF_TMF_IMMERSIVEMODE
#define TF_TMF_IMMERSIVEMODE 0x40000000
#endif

#ifndef TF_CLUIE_DOCUMENTMGR
#define TF_CLUIE_DOCUMENTMGR 0x00000001
#define TF_CLUIE_COUNT       0x00000002
#define TF_CLUIE_SELECTION   0x00000004
#define TF_CLUIE_STRING      0x00000008
#define TF_CLUIE_PAGEINDEX   0x00000010
#define TF_CLUIE_CURRENTPAGE 0x00000020
#endif

#ifndef __ITfDisplayAttributeProvider_INTERFACE_DEFINED__
#define __ITfDisplayAttributeProvider_INTERFACE_DEFINED__
static const IID IID_ITfDisplayAttributeProvider = {
    0xfee47777, 0x163c, 0x4769, {0x99, 0x6a, 0x6e, 0x9c, 0x50, 0xad, 0x8f, 0x54}
};
MIDL_INTERFACE("fee47777-163c-4769-996a-6e9c50ad8f54")
ITfDisplayAttributeProvider : public IUnknown {
public:
    virtual HRESULT STDMETHODCALLTYPE EnumDisplayAttributeInfo(
        IEnumTfDisplayAttributeInfo** ppEnum) = 0;
    virtual HRESULT STDMETHODCALLTYPE GetDisplayAttributeInfo(
        REFGUID guidInfo,
        ITfDisplayAttributeInfo** ppInfo) = 0;
};
#endif

#ifndef __ITfTextInputProcessorEx_INTERFACE_DEFINED__
#define __ITfTextInputProcessorEx_INTERFACE_DEFINED__
static const IID IID_ITfTextInputProcessorEx = {
    0x6e4e2102, 0xf9cd, 0x433d, {0xb4, 0x96, 0x30, 0x3c, 0xe0, 0x3a, 0x65, 0x07}
};
MIDL_INTERFACE("6e4e2102-f9cd-433d-b496-303ce03a6507")
ITfTextInputProcessorEx : public ITfTextInputProcessor {
public:
    virtual HRESULT STDMETHODCALLTYPE ActivateEx(
        ITfThreadMgr* ptim,
        TfClientId tid,
        DWORD dwFlags) = 0;
};
#endif

#ifndef __ITfTextLayoutSink_INTERFACE_DEFINED__
#define __ITfTextLayoutSink_INTERFACE_DEFINED__
typedef enum __MIDL_ITfTextLayoutSink_0001 {
    TF_LC_CREATE = 0,
    TF_LC_CHANGE = 1,
    TF_LC_DESTROY = 2
} TfLayoutCode;

static const IID IID_ITfTextLayoutSink = {
    0x2af2d06a, 0xdd5b, 0x4927, {0xa0, 0xb4, 0x54, 0xf1, 0x9c, 0x91, 0xfa, 0xde}
};
MIDL_INTERFACE("2af2d06a-dd5b-4927-a0b4-54f19c91fade")
ITfTextLayoutSink : public IUnknown {
public:
    virtual HRESULT STDMETHODCALLTYPE OnLayoutChange(
        ITfContext* pic,
        TfLayoutCode lcode,
        ITfContextView* pView) = 0;
};
#endif

#ifndef __ITfCandidateListUIElement_INTERFACE_DEFINED__
#define __ITfCandidateListUIElement_INTERFACE_DEFINED__
static const IID IID_ITfCandidateListUIElement = {
    0xea1ea138, 0x19df, 0x11d7, {0xa6, 0xd2, 0x00, 0x06, 0x5b, 0x84, 0x43, 0x5c}
};
MIDL_INTERFACE("ea1ea138-19df-11d7-a6d2-00065b84435c")
ITfCandidateListUIElement : public ITfUIElement {
public:
    virtual HRESULT STDMETHODCALLTYPE GetUpdatedFlags(DWORD* pdwFlags) = 0;
    virtual HRESULT STDMETHODCALLTYPE GetDocumentMgr(ITfDocumentMgr** ppdim) = 0;
    virtual HRESULT STDMETHODCALLTYPE GetCount(UINT* puCount) = 0;
    virtual HRESULT STDMETHODCALLTYPE GetSelection(UINT* puIndex) = 0;
    virtual HRESULT STDMETHODCALLTYPE GetString(UINT uIndex, BSTR* pstr) = 0;
    virtual HRESULT STDMETHODCALLTYPE GetPageIndex(UINT* pIndex, UINT uSize, UINT* puPageCnt) = 0;
    virtual HRESULT STDMETHODCALLTYPE SetPageIndex(UINT* pIndex, UINT uPageCnt) = 0;
    virtual HRESULT STDMETHODCALLTYPE GetCurrentPage(UINT* puPage) = 0;
};
#endif

#ifndef __ITfCandidateListUIElementBehavior_INTERFACE_DEFINED__
#define __ITfCandidateListUIElementBehavior_INTERFACE_DEFINED__
static const IID IID_ITfCandidateListUIElementBehavior = {
    0x85fad185, 0x58ce, 0x497a, {0x94, 0x60, 0x35, 0x53, 0x66, 0xb6, 0x4b, 0x9a}
};
MIDL_INTERFACE("85fad185-58ce-497a-9460-355366b64b9a")
ITfCandidateListUIElementBehavior : public ITfCandidateListUIElement {
public:
    virtual HRESULT STDMETHODCALLTYPE SetSelection(UINT nIndex) = 0;
    virtual HRESULT STDMETHODCALLTYPE Finalize() = 0;
    virtual HRESULT STDMETHODCALLTYPE Abort() = 0;
};
#endif

#ifndef __ITfIntegratableCandidateListUIElement_INTERFACE_DEFINED__
#define __ITfIntegratableCandidateListUIElement_INTERFACE_DEFINED__
typedef enum __MIDL_ITfIntegratableCandidateListUIElement_0001 {
    STYLE_ACTIVE_SELECTION = 0,
    STYLE_IMPLIED_SELECTION = 1
} TfIntegratableCandidateListSelectionStyle;

static const IID IID_ITfIntegratableCandidateListUIElement = {
    0xc7a6f54f, 0xb180, 0x416f, {0xb2, 0xbf, 0x7b, 0xf2, 0xe4, 0x68, 0x3d, 0x7b}
};
MIDL_INTERFACE("c7a6f54f-b180-416f-b2bf-7bf2e4683d7b")
ITfIntegratableCandidateListUIElement : public IUnknown {
public:
    virtual HRESULT STDMETHODCALLTYPE SetIntegrationStyle(GUID guidIntegrationStyle) = 0;
    virtual HRESULT STDMETHODCALLTYPE GetSelectionStyle(
        TfIntegratableCandidateListSelectionStyle* ptfSelectionStyle) = 0;
    virtual HRESULT STDMETHODCALLTYPE OnKeyDown(WPARAM wParam, LPARAM lParam, BOOL* pfEaten) = 0;
    virtual HRESULT STDMETHODCALLTYPE ShowCandidateNumbers(BOOL* pfShow) = 0;
    virtual HRESULT STDMETHODCALLTYPE FinalizeExactCompositionString() = 0;
};
#endif

#ifdef __MINGW32__
#ifndef TF_CONVERSIONMODE_ALPHANUMERIC
#define TF_CONVERSIONMODE_ALPHANUMERIC 0x0000
#endif
#ifndef TF_CONVERSIONMODE_NATIVE
#define TF_CONVERSIONMODE_NATIVE 0x0001
#endif
#ifndef TF_CONVERSIONMODE_SYMBOL
#define TF_CONVERSIONMODE_SYMBOL 0x0400
#endif

// Official Microsoft Windows SDK TSF Compartment & Category GUIDs omitted by MinGW msctf.h
// (Verified bit-for-bit against microsoft/windows-rs win32metadata)
static const GUID GUID_COMPARTMENT_KEYBOARD_INPUTMODE_CONVERSION = {
    0xccf05dd8, 0x4a87, 0x11d7, {0xa6, 0xe2, 0x00, 0x06, 0x5b, 0x84, 0x43, 0x5c}
};
static const GUID GUID_TFCAT_CATEGORY_OF_TIP = {
    0x534c48c1, 0x0607, 0x4098, {0xa5, 0x21, 0x4f, 0xc8, 0x99, 0xc7, 0x3e, 0x90}
};
static const GUID GUID_TFCAT_DISPLAYATTRIBUTEPROPERTY = {
    0xb95f181b, 0xea4c, 0x4af1, {0x80, 0x56, 0x7c, 0x32, 0x1a, 0xbb, 0xb0, 0x91}
};
static const GUID GUID_TFCAT_PROPSTYLE_STATIC = {
    0x565fb8d8, 0x6bd4, 0x4ca1, {0xb2, 0x23, 0x0f, 0x2c, 0xcb, 0x8f, 0x4f, 0x96}
};
static const GUID GUID_TFCAT_TIPCAP_SECUREMODE = {
    0x49d2f9ce, 0x1f5e, 0x11d7, {0xa6, 0xd3, 0x00, 0x06, 0x5b, 0x84, 0x43, 0x5c}
};
static const GUID GUID_TFCAT_TIPCAP_UIELEMENTENABLED = {
    0x49d2f9cf, 0x1f5e, 0x11d7, {0xa6, 0xd3, 0x00, 0x06, 0x5b, 0x84, 0x43, 0x5c}
};
static const GUID GUID_TFCAT_TIPCAP_INPUTMODECOMPARTMENT = {
    0xccf05dd7, 0x4a87, 0x11d7, {0xa6, 0xe2, 0x00, 0x06, 0x5b, 0x84, 0x43, 0x5c}
};
static const GUID GUID_TFCAT_TIPCAP_COMLESS = {
    0x364215d9, 0x75bc, 0x11d7, {0xa6, 0xef, 0x00, 0x06, 0x5b, 0x84, 0x43, 0x5c}
};
static const GUID GUID_TFCAT_TIPCAP_WOW16 = {
    0x364215da, 0x75bc, 0x11d7, {0xa6, 0xef, 0x00, 0x06, 0x5b, 0x84, 0x43, 0x5c}
};
static const GUID GUID_TFCAT_TIPCAP_IMMERSIVESUPPORT = {
    0x13a016df, 0x560b, 0x46cd, {0x94, 0x7a, 0x4c, 0x3a, 0xf1, 0xe0, 0xe3, 0x5d}
};
static const GUID GUID_TFCAT_TIPCAP_SYSTRAYSUPPORT = {
    0x25504fb4, 0x7bab, 0x4bc1, {0x9c, 0x69, 0xcf, 0x81, 0x89, 0x0f, 0x0e, 0xf5}
};
#endif

// Standard TSF Language Bar input-mode item GUID (shows [中]/[A] directly to the left of the IME icon on Win10/11 taskbar)
static const GUID kGuidLbiInputMode = {
    0x2c77a81e, 0x41cc, 0x4178, {0xa3, 0xa7, 0x5f, 0x8a, 0x98, 0x75, 0x68, 0xe6}
};

#ifndef TF_LBI_STYLE_SHOWNINTRAY
#define TF_LBI_STYLE_SHOWNINTRAY 0x00000004
#endif
#ifndef TF_LBI_STYLE_BTN_BUTTON
#define TF_LBI_STYLE_BTN_BUTTON 0x00010000
#endif
#ifndef TF_LBI_ICON
#define TF_LBI_ICON 0x00000001
#endif
#ifndef TF_LBI_TEXT
#define TF_LBI_TEXT 0x00000002
#endif
#ifndef TF_LBI_TOOLTIP
#define TF_LBI_TOOLTIP 0x00000004
#endif
#ifndef TF_LBI_STATUS
#define TF_LBI_STATUS 0x00000008
#endif
#ifndef TF_LBI_STATUS_HIDDEN
#define TF_LBI_STATUS_HIDDEN 0x00000001
#endif
#ifndef TF_LBI_STATUS_DISABLED
#define TF_LBI_STATUS_DISABLED 0x00000002
#endif

#ifndef __ITfLangBarItemButton_INTERFACE_DEFINED__
#define __ITfLangBarItemButton_INTERFACE_DEFINED__
typedef enum __MIDL_ITfLangBarItemButton_0001 {
    TF_LBI_CLK_RIGHT = 1,
    TF_LBI_CLK_LEFT  = 2
} TfLBIClick;

static const IID IID_ITfMenu = {
    0x6f8a98e4, 0xaaa0, 0x4f15, {0x8c, 0x5b, 0x07, 0xe0, 0xdf, 0x0a, 0x3d, 0xd8}
};
MIDL_INTERFACE("6f8a98e4-aaa0-4f15-8c5b-07e0df0a3dd8")
ITfMenu : public IUnknown {
public:
    virtual HRESULT STDMETHODCALLTYPE AddMenuItem(
        UINT uId, DWORD dwFlags, HBITMAP hbmp, HBITMAP hbmpMask,
        const WCHAR* pch, ULONG cch, ITfMenu** ppMenu) = 0;
};

static const IID IID_ITfLangBarItemButton = {
    0x28c7f1d0, 0xde25, 0x11d2, {0xaf, 0xdd, 0x00, 0x10, 0x5a, 0x27, 0x99, 0xb5}
};
MIDL_INTERFACE("28c7f1d0-de25-11d2-afdd-00105a2799b5")
ITfLangBarItemButton : public ITfLangBarItem {
public:
    virtual HRESULT STDMETHODCALLTYPE OnClick(
        TfLBIClick click, POINT pt, const RECT* prcArea) = 0;
    virtual HRESULT STDMETHODCALLTYPE InitMenu(ITfMenu* pMenu) = 0;
    virtual HRESULT STDMETHODCALLTYPE OnMenuSelect(UINT wID) = 0;
    virtual HRESULT STDMETHODCALLTYPE GetIcon(HICON* phIcon) = 0;
    virtual HRESULT STDMETHODCALLTYPE GetText(BSTR* pbstrText) = 0;
};
#endif

// Loader-lock detection (mirrors Rime Weasel): prevents calling CreateWindow/DestroyWindow/GDI
// while the OS loader lock is held during DLL teardown.
inline bool IsLoaderLockHeld() {
    typedef BOOLEAN (NTAPI *RtlIsThreadWithinLoaderCalloutFn)();
    static RtlIsThreadWithinLoaderCalloutFn fn = []() -> RtlIsThreadWithinLoaderCalloutFn {
        HMODULE ntdll = GetModuleHandleW(L"ntdll.dll");
        return ntdll ? reinterpret_cast<RtlIsThreadWithinLoaderCalloutFn>(
            GetProcAddress(ntdll, "RtlIsThreadWithinLoaderCallout")) : nullptr;
    }();
    return fn ? (fn() != FALSE) : false;
}
