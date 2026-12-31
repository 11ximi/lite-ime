#include <windows.h>
#include <msctf.h>
#include <olectl.h>
#include <strsafe.h>
#include <new>
#include "tsf_compat.h"
#include "tsf_log.h"
#include "guid.h"
#include "tsf_tip.h"

HINSTANCE g_hInst = nullptr;
LONG g_dllRefCount = 0;

namespace {

class ClassFactory final : public IClassFactory {
public:
    STDMETHODIMP QueryInterface(REFIID riid, void** ppv) override {
        if (!ppv) return E_INVALIDARG;
        if (IsEqualIID(riid, IID_IUnknown) || IsEqualIID(riid, IID_IClassFactory)) {
            *ppv = static_cast<IClassFactory*>(this);
            AddRef();
            return S_OK;
        }
        *ppv = nullptr;
        return E_NOINTERFACE;
    }
    STDMETHODIMP_(ULONG) AddRef() override { return InterlockedIncrement(&g_dllRefCount); }
    STDMETHODIMP_(ULONG) Release() override { return InterlockedDecrement(&g_dllRefCount); }

    STDMETHODIMP CreateInstance(IUnknown* pUnkOuter, REFIID riid, void** ppv) override {
        if (!ppv) return E_INVALIDARG;
        *ppv = nullptr;
        if (pUnkOuter != nullptr) return CLASS_E_NOAGGREGATION;
        auto* svc = new (std::nothrow) LiteImeTextService();
        if (!svc) return E_OUTOFMEMORY;
        HRESULT hr = svc->QueryInterface(riid, ppv);
        svc->Release();
        return hr;
    }
    STDMETHODIMP LockServer(BOOL fLock) override {
        if (fLock) InterlockedIncrement(&g_dllRefCount);
        else InterlockedDecrement(&g_dllRefCount);
        return S_OK;
    }
};

ClassFactory g_classFactory;

// Official Windows SDK TSF categories (aligned with Rime Weasel's Register.cpp)
static const GUID kSupportedCategories[] = {
    GUID_TFCAT_CATEGORY_OF_TIP,
    GUID_TFCAT_TIP_KEYBOARD,
    GUID_TFCAT_DISPLAYATTRIBUTEPROVIDER,
    GUID_TFCAT_DISPLAYATTRIBUTEPROPERTY,
    GUID_TFCAT_PROPSTYLE_STATIC,
    GUID_TFCAT_TIPCAP_SECUREMODE,
    GUID_TFCAT_TIPCAP_UIELEMENTENABLED,
    GUID_TFCAT_TIPCAP_INPUTMODECOMPARTMENT,
    GUID_TFCAT_TIPCAP_COMLESS,
    GUID_TFCAT_TIPCAP_WOW16,
    GUID_TFCAT_TIPCAP_IMMERSIVESUPPORT,
    GUID_TFCAT_TIPCAP_SYSTRAYSUPPORT,
};

// Register/unregister TIP in current user's Windows 10/11 Input Profile list (HKCU\...\User Profile\zh-Hans-CN)
// via input.dll!InstallLayoutOrTip — required so Windows does not snap back to another IME when switching apps.
void UpdateUserInputProfile(bool install) {
    typedef BOOL (WINAPI *InstallLayoutOrTipFn)(LPCWSTR psz, DWORD dwFlags);
    HMODULE hInput = LoadLibraryW(L"input.dll");
    if (!hInput) return;
    auto fn = reinterpret_cast<InstallLayoutOrTipFn>(GetProcAddress(hInput, "InstallLayoutOrTip"));
    if (fn) {
        static const wchar_t* kTipId =
            L"0804:{8E6D2F91-4B3A-4F8C-9A15-7C2E1B40D5A1}{3F91C420-8D67-4E51-B2A8-5E49F1C08B73}";
        constexpr DWORD kIlotUninstall = 0x00000001;
        BOOL ok = fn(kTipId, install ? 0 : kIlotUninstall);
        TsfLogf("InstallLayoutOrTip install=%d ok=%d", install ? 1 : 0, ok ? 1 : 0);
    }
    FreeLibrary(hInput);
}

bool RegisterComServer() {
    wchar_t clsidStr[64]{};
    if (StringFromGUID2(CLSID_LiteImeTextService, clsidStr, ARRAYSIZE(clsidStr)) == 0) {
        return false;
    }
    wchar_t keyPath[160]{};
    StringCchPrintfW(keyPath, ARRAYSIZE(keyPath), L"CLSID\\%s", clsidStr);

    HKEY hKey = nullptr;
    if (RegCreateKeyExW(HKEY_CLASSES_ROOT, keyPath, 0, nullptr, REG_OPTION_NON_VOLATILE,
                        KEY_WRITE, nullptr, &hKey, nullptr) != ERROR_SUCCESS) {
        return false;
    }
    RegSetValueExW(hKey, nullptr, 0, REG_SZ,
                   reinterpret_cast<const BYTE*>(LITEIME_DISPLAY_NAME),
                   static_cast<DWORD>((wcslen(LITEIME_DISPLAY_NAME) + 1) * sizeof(wchar_t)));

    HKEY hSub = nullptr;
    if (RegCreateKeyExW(hKey, L"InprocServer32", 0, nullptr, REG_OPTION_NON_VOLATILE,
                        KEY_WRITE, nullptr, &hSub, nullptr) == ERROR_SUCCESS) {
        wchar_t dllPath[MAX_PATH]{};
        GetModuleFileNameW(g_hInst, dllPath, MAX_PATH);
        RegSetValueExW(hSub, nullptr, 0, REG_SZ,
                       reinterpret_cast<const BYTE*>(dllPath),
                       static_cast<DWORD>((wcslen(dllPath) + 1) * sizeof(wchar_t)));
        const wchar_t* model = L"Apartment";
        RegSetValueExW(hSub, L"ThreadingModel", 0, REG_SZ,
                       reinterpret_cast<const BYTE*>(model),
                       static_cast<DWORD>((wcslen(model) + 1) * sizeof(wchar_t)));
        RegCloseKey(hSub);
    }
    RegCloseKey(hKey);
    return true;
}

void UnregisterComServer() {
    wchar_t clsidStr[64]{};
    if (StringFromGUID2(CLSID_LiteImeTextService, clsidStr, ARRAYSIZE(clsidStr)) == 0) return;
    wchar_t keyPath[160]{};
    StringCchPrintfW(keyPath, ARRAYSIZE(keyPath), L"CLSID\\%s", clsidStr);
    RegDeleteTreeW(HKEY_CLASSES_ROOT, keyPath);
}

} // namespace

// Loader-lock safe DllMain: zero threads, zero COM, zero locks.
BOOL WINAPI DllMain(HINSTANCE hInstance, DWORD dwReason, LPVOID /*lpReserved*/) {
    if (dwReason == DLL_PROCESS_ATTACH) {
        g_hInst = hInstance;
        DisableThreadLibraryCalls(hInstance);
    }
    return TRUE;
}

STDAPI DllGetClassObject(REFCLSID rclsid, REFIID riid, LPVOID* ppv) {
    if (!ppv) return E_INVALIDARG;
    *ppv = nullptr;
    if (!IsEqualCLSID(rclsid, CLSID_LiteImeTextService)) {
        return CLASS_E_CLASSNOTAVAILABLE;
    }
    return g_classFactory.QueryInterface(riid, ppv);
}

STDAPI DllCanUnloadNow() {
    return (g_dllRefCount == 0) ? S_OK : S_FALSE;
}

STDAPI DllRegisterServer() {
    if (!RegisterComServer()) {
        return E_FAIL;
    }
    HRESULT hrInit = CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED);

    // Use the embedded icon resource (index 0) inside LiteImeTSF.dll itself so Windows Shell /
    // AppContainer (ShellExperienceHost / TextInputHost) always displays the crisp Lite IME icon in Win+Space.
    wchar_t dllPath[MAX_PATH]{};
    DWORD dllPathLen = GetModuleFileNameW(g_hInst, dllPath, MAX_PATH);
    std::wstring iconPath(dllPath, dllPathLen);

    ITfInputProcessorProfileMgr* profileMgr = nullptr;
    HRESULT hr = CoCreateInstance(CLSID_TF_InputProcessorProfiles, nullptr, CLSCTX_INPROC_SERVER,
                                  IID_ITfInputProcessorProfileMgr, reinterpret_cast<void**>(&profileMgr));
    if (SUCCEEDED(hr) && profileMgr) {
        hr = profileMgr->RegisterProfile(
            CLSID_LiteImeTextService,
            LITEIME_LANGID,
            GUID_LiteImeProfile,
            LITEIME_DISPLAY_NAME,
            static_cast<ULONG>(wcslen(LITEIME_DISPLAY_NAME)),
            iconPath.c_str(),
            static_cast<ULONG>(iconPath.size()),
            0,
            nullptr,
            0,
            TRUE,
            0);
        profileMgr->Release();
        TsfLogf("DllRegisterServer RegisterProfile hr=0x%08lX", static_cast<unsigned long>(hr));
    } else {
        ITfInputProcessorProfiles* profiles = nullptr;
        hr = CoCreateInstance(CLSID_TF_InputProcessorProfiles, nullptr, CLSCTX_INPROC_SERVER,
                              IID_ITfInputProcessorProfiles, reinterpret_cast<void**>(&profiles));
        if (SUCCEEDED(hr) && profiles) {
            hr = profiles->Register(CLSID_LiteImeTextService);
            if (SUCCEEDED(hr)) {
                hr = profiles->AddLanguageProfile(
                    CLSID_LiteImeTextService,
                    LITEIME_LANGID,
                    GUID_LiteImeProfile,
                    LITEIME_DISPLAY_NAME,
                    static_cast<ULONG>(wcslen(LITEIME_DISPLAY_NAME)),
                    iconPath.c_str(),
                    static_cast<ULONG>(iconPath.size()),
                    0);
            }
            profiles->Release();
        }
        TsfLogf("DllRegisterServer legacy AddLanguageProfile hr=0x%08lX", static_cast<unsigned long>(hr));
    }

    ITfCategoryMgr* catMgr = nullptr;
    if (SUCCEEDED(hr) && SUCCEEDED(CoCreateInstance(CLSID_TF_CategoryMgr, nullptr, CLSCTX_INPROC_SERVER,
                                                    IID_ITfCategoryMgr, reinterpret_cast<void**>(&catMgr))) && catMgr) {
        for (const auto& cat : kSupportedCategories) {
            catMgr->RegisterCategory(CLSID_LiteImeTextService, cat, CLSID_LiteImeTextService);
        }
        catMgr->Release();
    }

    if (SUCCEEDED(hr)) {
        UpdateUserInputProfile(true);
    }

    if (SUCCEEDED(hrInit)) CoUninitialize();
    return hr;
}

STDAPI DllUnregisterServer() {
    HRESULT hrInit = CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED);

    UpdateUserInputProfile(false);

    ITfCategoryMgr* catMgr = nullptr;
    if (SUCCEEDED(CoCreateInstance(CLSID_TF_CategoryMgr, nullptr, CLSCTX_INPROC_SERVER,
                                   IID_ITfCategoryMgr, reinterpret_cast<void**>(&catMgr))) && catMgr) {
        for (const auto& cat : kSupportedCategories) {
            catMgr->UnregisterCategory(CLSID_LiteImeTextService, cat, CLSID_LiteImeTextService);
        }
        catMgr->Release();
    }

    ITfInputProcessorProfileMgr* profileMgr = nullptr;
    if (SUCCEEDED(CoCreateInstance(CLSID_TF_InputProcessorProfiles, nullptr, CLSCTX_INPROC_SERVER,
                                   IID_ITfInputProcessorProfileMgr, reinterpret_cast<void**>(&profileMgr))) && profileMgr) {
        profileMgr->UnregisterProfile(CLSID_LiteImeTextService, LITEIME_LANGID, GUID_LiteImeProfile, 0);
        profileMgr->Release();
    }
    ITfInputProcessorProfiles* profiles = nullptr;
    if (SUCCEEDED(CoCreateInstance(CLSID_TF_InputProcessorProfiles, nullptr, CLSCTX_INPROC_SERVER,
                                   IID_ITfInputProcessorProfiles, reinterpret_cast<void**>(&profiles))) && profiles) {
        profiles->Unregister(CLSID_LiteImeTextService);
        profiles->Release();
    }

    UnregisterComServer();
    if (SUCCEEDED(hrInit)) CoUninitialize();
    return S_OK;
}
