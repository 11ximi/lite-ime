#include "tsf_tip.h"
#include "candidate_list.h"
#include "tsf_log.h"
#include "guid.h"
#include <olectl.h>
#include <algorithm>

namespace {

constexpr uint32_t kModShift = 1u << 0;
constexpr uint32_t kModCtrl  = 1u << 1;
constexpr uint32_t kModAlt   = 1u << 2;
constexpr uint32_t kModWin   = 1u << 3;
constexpr WORD kResModeZh    = 101;
constexpr WORD kResModeEn    = 102;
constexpr UINT kWmSyncPopup  = WM_APP + 1;
constexpr UINT kWmPopupClick = WM_APP + 2;

bool IsRangeCovered(TfEditCookie ec, ITfRange* rangeTest, ITfRange* rangeCover) {
    if (!rangeTest || !rangeCover) return false;
    LONG res = 0;
    if (rangeCover->CompareStart(ec, rangeTest, TF_ANCHOR_START, &res) != S_OK || res > 0) {
        return false;
    }
    if (rangeCover->CompareEnd(ec, rangeTest, TF_ANCHOR_END, &res) != S_OK || res < 0) {
        return false;
    }
    return true;
}

// EditSession for committing text and/or updating inline preedit + querying caret rect
class ApplyEditSession final : public ITfEditSession {
public:
    ApplyEditSession(LiteImeTextService* svc, ITfContext* ctx, std::wstring commit, std::wstring preedit)
        : svc_(svc), ctx_(ctx), commit_(std::move(commit)), preedit_(std::move(preedit)) {
        svc_->AddRef();
        ctx_->AddRef();
    }
    ~ApplyEditSession() {
        ctx_->Release();
        svc_->Release();
    }
    STDMETHODIMP QueryInterface(REFIID riid, void** ppv) override {
        if (!ppv) return E_INVALIDARG;
        if (IsEqualIID(riid, IID_IUnknown) || IsEqualIID(riid, IID_ITfEditSession)) {
            *ppv = static_cast<ITfEditSession*>(this);
            AddRef();
            return S_OK;
        }
        *ppv = nullptr;
        return E_NOINTERFACE;
    }
    STDMETHODIMP_(ULONG) AddRef() override { return InterlockedIncrement(&ref_); }
    STDMETHODIMP_(ULONG) Release() override {
        LONG r = InterlockedDecrement(&ref_);
        if (r == 0) delete this;
        return r;
    }
    STDMETHODIMP DoEditSession(TfEditCookie ec) override {
        svc_->DoApplyResponse(ec, ctx_, commit_, preedit_);
        return S_OK;
    }
private:
    LONG ref_ = 1;
    LiteImeTextService* svc_;
    ITfContext* ctx_;
    std::wstring commit_;
    std::wstring preedit_;
};

// Read-only EditSession for OnLayoutChange async caret rect retry (handles TF_E_NOLAYOUT)
class CaretEditSession final : public ITfEditSession {
public:
    CaretEditSession(LiteImeTextService* svc, ITfContext* ctx) : svc_(svc), ctx_(ctx) {
        svc_->AddRef();
        ctx_->AddRef();
    }
    ~CaretEditSession() {
        ctx_->Release();
        svc_->Release();
    }
    STDMETHODIMP QueryInterface(REFIID riid, void** ppv) override {
        if (!ppv) return E_INVALIDARG;
        if (IsEqualIID(riid, IID_IUnknown) || IsEqualIID(riid, IID_ITfEditSession)) {
            *ppv = static_cast<ITfEditSession*>(this);
            AddRef();
            return S_OK;
        }
        *ppv = nullptr;
        return E_NOINTERFACE;
    }
    STDMETHODIMP_(ULONG) AddRef() override { return InterlockedIncrement(&ref_); }
    STDMETHODIMP_(ULONG) Release() override {
        LONG r = InterlockedDecrement(&ref_);
        if (r == 0) delete this;
        return r;
    }
    STDMETHODIMP DoEditSession(TfEditCookie ec) override {
        svc_->DoQueryCaretRect(ec, ctx_);
        return S_OK;
    }
private:
    LONG ref_ = 1;
    LiteImeTextService* svc_;
    ITfContext* ctx_;
};

// Display attribute info for inline composing text (dotted underline, native IME feel)
class InputDisplayAttributeInfo final : public ITfDisplayAttributeInfo {
public:
    STDMETHODIMP QueryInterface(REFIID riid, void** ppv) override {
        if (!ppv) return E_INVALIDARG;
        if (IsEqualIID(riid, IID_IUnknown) || IsEqualIID(riid, IID_ITfDisplayAttributeInfo)) {
            *ppv = static_cast<ITfDisplayAttributeInfo*>(this);
            AddRef();
            return S_OK;
        }
        *ppv = nullptr;
        return E_NOINTERFACE;
    }
    STDMETHODIMP_(ULONG) AddRef() override { return InterlockedIncrement(&ref_); }
    STDMETHODIMP_(ULONG) Release() override {
        LONG r = InterlockedDecrement(&ref_);
        if (r == 0) delete this;
        return r;
    }
    STDMETHODIMP GetGUID(GUID* pguid) override {
        if (!pguid) return E_INVALIDARG;
        *pguid = GUID_LiteImeDisplayAttrInput;
        return S_OK;
    }
    STDMETHODIMP GetDescription(BSTR* pbstrDesc) override {
        if (!pbstrDesc) return E_INVALIDARG;
        *pbstrDesc = SysAllocString(L"Lite IME Input");
        return *pbstrDesc ? S_OK : E_OUTOFMEMORY;
    }
    STDMETHODIMP GetAttributeInfo(TF_DISPLAYATTRIBUTE* pda) override {
        if (!pda) return E_INVALIDARG;
        pda->crText.type = TF_CT_NONE;
        pda->crBk.type = TF_CT_NONE;
        pda->lsStyle = TF_LS_DOT;
        pda->fBoldLine = FALSE;
        pda->crLine.type = TF_CT_NONE;
        pda->bAttr = TF_ATTR_INPUT;
        return S_OK;
    }
    STDMETHODIMP SetAttributeInfo(const TF_DISPLAYATTRIBUTE*) override { return E_NOTIMPL; }
    STDMETHODIMP Reset() override { return S_OK; }
private:
    LONG ref_ = 1;
};

class DisplayAttrEnumerator final : public IEnumTfDisplayAttributeInfo {
public:
    STDMETHODIMP QueryInterface(REFIID riid, void** ppv) override {
        if (!ppv) return E_INVALIDARG;
        if (IsEqualIID(riid, IID_IUnknown) || IsEqualIID(riid, IID_IEnumTfDisplayAttributeInfo)) {
            *ppv = static_cast<IEnumTfDisplayAttributeInfo*>(this);
            AddRef();
            return S_OK;
        }
        *ppv = nullptr;
        return E_NOINTERFACE;
    }
    STDMETHODIMP_(ULONG) AddRef() override { return InterlockedIncrement(&ref_); }
    STDMETHODIMP_(ULONG) Release() override {
        LONG r = InterlockedDecrement(&ref_);
        if (r == 0) delete this;
        return r;
    }
    STDMETHODIMP Clone(IEnumTfDisplayAttributeInfo** ppEnum) override {
        if (!ppEnum) return E_INVALIDARG;
        auto* e = new DisplayAttrEnumerator();
        e->index_ = index_;
        *ppEnum = e;
        return S_OK;
    }
    STDMETHODIMP Next(ULONG ulCount, ITfDisplayAttributeInfo** rgInfo, ULONG* pcFetched) override {
        if (pcFetched) *pcFetched = 0;
        if (!rgInfo) return E_INVALIDARG;
        ULONG fetched = 0;
        while (fetched < ulCount && index_ == 0) {
            rgInfo[fetched] = new InputDisplayAttributeInfo();
            ++fetched;
            ++index_;
        }
        if (pcFetched) *pcFetched = fetched;
        return (fetched == ulCount) ? S_OK : S_FALSE;
    }
    STDMETHODIMP Reset() override { index_ = 0; return S_OK; }
    STDMETHODIMP Skip(ULONG ulCount) override {
        if (ulCount > 0 && index_ == 0) { index_ = 1; return (ulCount == 1) ? S_OK : S_FALSE; }
        return (ulCount == 0) ? S_OK : S_FALSE;
    }
private:
    LONG ref_ = 1;
    ULONG index_ = 0;
};

} // namespace

// Compartment sink monitoring GUID_COMPARTMENT_KEYBOARD_OPENCLOSE (mirrors WeaselTSF/Compartment.cpp)
class OpenCloseCompartmentSink final : public ITfCompartmentEventSink {
public:
    explicit OpenCloseCompartmentSink(LiteImeTextService* svc) : svc_(svc) {
        if (svc_) svc_->AddRef();
    }
    ~OpenCloseCompartmentSink() {
        Unadvise();
        DetachService();
    }
    void DetachService() {
        if (svc_) {
            svc_->Release();
            svc_ = nullptr;
        }
    }
    bool Advise(ITfThreadMgr* tm) {
        if (!tm) return false;
        ITfCompartmentMgr* cm = nullptr;
        if (FAILED(tm->QueryInterface(IID_ITfCompartmentMgr, reinterpret_cast<void**>(&cm))) || !cm) {
            return false;
        }
        HRESULT hr = cm->GetCompartment(GUID_COMPARTMENT_KEYBOARD_OPENCLOSE, &comp_);
        cm->Release();
        if (FAILED(hr) || !comp_) return false;
        ITfSource* src = nullptr;
        if (SUCCEEDED(comp_->QueryInterface(IID_ITfSource, reinterpret_cast<void**>(&src))) && src) {
            hr = src->AdviseSink(IID_ITfCompartmentEventSink, static_cast<ITfCompartmentEventSink*>(this), &cookie_);
            src->Release();
            if (SUCCEEDED(hr)) return true;
        }
        comp_->Release();
        comp_ = nullptr;
        cookie_ = TF_INVALID_COOKIE;
        return false;
    }
    void Unadvise() {
        if (comp_ && cookie_ != TF_INVALID_COOKIE) {
            ITfSource* src = nullptr;
            if (SUCCEEDED(comp_->QueryInterface(IID_ITfSource, reinterpret_cast<void**>(&src))) && src) {
                src->UnadviseSink(cookie_);
                src->Release();
            }
        }
        cookie_ = TF_INVALID_COOKIE;
        if (comp_) {
            comp_->Release();
            comp_ = nullptr;
        }
    }

    STDMETHODIMP QueryInterface(REFIID riid, void** ppv) override {
        if (!ppv) return E_INVALIDARG;
        if (IsEqualIID(riid, IID_IUnknown) || IsEqualIID(riid, IID_ITfCompartmentEventSink)) {
            *ppv = static_cast<ITfCompartmentEventSink*>(this);
            AddRef();
            return S_OK;
        }
        *ppv = nullptr;
        return E_NOINTERFACE;
    }
    STDMETHODIMP_(ULONG) AddRef() override { return InterlockedIncrement(&ref_); }
    STDMETHODIMP_(ULONG) Release() override {
        LONG r = InterlockedDecrement(&ref_);
        if (r == 0) delete this;
        return r;
    }
    STDMETHODIMP OnChange(REFGUID rguid) override {
        if (svc_ && IsEqualGUID(rguid, GUID_COMPARTMENT_KEYBOARD_OPENCLOSE)) {
            svc_->HandleOpenCloseCompartmentChanged();
        }
        return S_OK;
    }

private:
    LONG ref_ = 1;
    LiteImeTextService* svc_ = nullptr;
    ITfCompartment* comp_ = nullptr;
    DWORD cookie_ = TF_INVALID_COOKIE;
};

// Windows 10/11 Taskbar Language Bar button (GUID_LBI_INPUTMODE): renders [中]/[A] directly to the left
// of Lite IME's brand icon on the taskbar and toggles Chinese/English on left click.
class LiteImeLangBarButton final : public ITfLangBarItemButton, public ITfSource {
public:
    explicit LiteImeLangBarButton(LiteImeTextService* svc) : svc_(svc) {
        if (svc_) svc_->AddRef();
    }
    ~LiteImeLangBarButton() {
        if (sink_) sink_->Release();
        if (svc_) svc_->Release();
    }
    void DetachService() {
        if (svc_) {
            svc_->Release();
            svc_ = nullptr;
        }
    }
    void UpdateMode(bool isEn) {
        if (isEn_ == isEn) return;
        isEn_ = isEn;
        if (sink_) {
            sink_->OnUpdate(TF_LBI_ICON | TF_LBI_TEXT | TF_LBI_TOOLTIP | TF_LBI_STATUS);
        }
    }

    // IUnknown
    STDMETHODIMP QueryInterface(REFIID riid, void** ppv) override {
        if (!ppv) return E_INVALIDARG;
        *ppv = nullptr;
        if (IsEqualIID(riid, IID_IUnknown) ||
            IsEqualIID(riid, IID_ITfLangBarItem) ||
            IsEqualIID(riid, IID_ITfLangBarItemButton)) {
            *ppv = static_cast<ITfLangBarItemButton*>(this);
        } else if (IsEqualIID(riid, IID_ITfSource)) {
            *ppv = static_cast<ITfSource*>(this);
        } else {
            return E_NOINTERFACE;
        }
        AddRef();
        return S_OK;
    }
    STDMETHODIMP_(ULONG) AddRef() override { return InterlockedIncrement(&ref_); }
    STDMETHODIMP_(ULONG) Release() override {
        LONG r = InterlockedDecrement(&ref_);
        if (r == 0) delete this;
        return r;
    }

    // ITfLangBarItem
    STDMETHODIMP GetInfo(TF_LANGBARITEMINFO* pInfo) override {
        if (!pInfo) return E_INVALIDARG;
        pInfo->clsidService = CLSID_LiteImeTextService;
        pInfo->guidItem = kGuidLbiInputMode;
        pInfo->dwStyle = TF_LBI_STYLE_BTN_BUTTON | TF_LBI_STYLE_SHOWNINTRAY;
        pInfo->ulSort = 0;
        wcscpy_s(pInfo->szDescription, L"Lite IME 中/英切换");
        return S_OK;
    }
    STDMETHODIMP GetStatus(DWORD* pdwStatus) override {
        if (!pdwStatus) return E_INVALIDARG;
        *pdwStatus = status_;
        return S_OK;
    }
    STDMETHODIMP Show(BOOL fShow) override {
        DWORD next = fShow ? (status_ & ~TF_LBI_STATUS_HIDDEN) : (status_ | TF_LBI_STATUS_HIDDEN);
        if (next != status_) {
            status_ = next;
            if (sink_) sink_->OnUpdate(TF_LBI_STATUS | TF_LBI_ICON);
        }
        return S_OK;
    }
    STDMETHODIMP GetTooltipString(BSTR* pbstrToolTip) override {
        if (!pbstrToolTip) return E_INVALIDARG;
        *pbstrToolTip = SysAllocString(isEn_ ? L"英文模式（点击切换到中文）" : L"中文模式（点击切换到英文）");
        return *pbstrToolTip ? S_OK : E_OUTOFMEMORY;
    }

    // ITfLangBarItemButton
    STDMETHODIMP OnClick(TfLBIClick click, POINT /*pt*/, const RECT* /*prcArea*/) override {
        if (click == TF_LBI_CLK_LEFT && svc_) {
            svc_->ToggleModeFromLangBar();
        }
        return S_OK;
    }
    STDMETHODIMP InitMenu(ITfMenu* /*pMenu*/) override { return E_NOTIMPL; }
    STDMETHODIMP OnMenuSelect(UINT /*wID*/) override { return E_NOTIMPL; }
    STDMETHODIMP GetIcon(HICON* phIcon) override {
        if (!phIcon) return E_INVALIDARG;
        WORD resId = isEn_ ? kResModeEn : kResModeZh;
        int cx = GetSystemMetrics(SM_CXSMICON);
        int cy = GetSystemMetrics(SM_CYSMICON);
        *phIcon = reinterpret_cast<HICON>(LoadImageW(g_hInst, MAKEINTRESOURCEW(resId), IMAGE_ICON, cx, cy, LR_SHARED));
        return (*phIcon != nullptr) ? S_OK : E_FAIL;
    }
    STDMETHODIMP GetText(BSTR* pbstrText) override {
        if (!pbstrText) return E_INVALIDARG;
        *pbstrText = SysAllocString(isEn_ ? L"英" : L"中");
        return *pbstrText ? S_OK : E_OUTOFMEMORY;
    }

    // ITfSource (for ITfLangBarItemSink)
    STDMETHODIMP AdviseSink(REFIID riid, IUnknown* punk, DWORD* pdwCookie) override {
        if (!punk || !pdwCookie) return E_INVALIDARG;
        if (!IsEqualIID(riid, IID_ITfLangBarItemSink)) return CONNECT_E_CANNOTCONNECT;
        if (sink_) return CONNECT_E_ADVISELIMIT;
        if (FAILED(punk->QueryInterface(IID_ITfLangBarItemSink, reinterpret_cast<void**>(&sink_)))) {
            return E_NOINTERFACE;
        }
        *pdwCookie = kSinkCookie;
        return S_OK;
    }
    STDMETHODIMP UnadviseSink(DWORD dwCookie) override {
        if (dwCookie != kSinkCookie || !sink_) return CONNECT_E_NOCONNECTION;
        sink_->Release();
        sink_ = nullptr;
        return S_OK;
    }

private:
    static constexpr DWORD kSinkCookie = 0x4C494D45;
    LONG ref_ = 1;
    DWORD status_ = 0;
    LiteImeTextService* svc_ = nullptr;
    ITfLangBarItemSink* sink_ = nullptr;
    bool isEn_ = false;
};

LiteImeTextService::LiteImeTextService() {
    InterlockedIncrement(&g_dllRefCount);
    appName_ = CurrentProcessName();
}

LiteImeTextService::~LiteImeTextService() {
    if (candidateList_) {
        candidateList_->DetachService();
        candidateList_->Release();
        candidateList_ = nullptr;
    }
    inprocPopup_.Destroy();
    DestroyMessageWindow();
    InterlockedDecrement(&g_dllRefCount);
}

STDMETHODIMP LiteImeTextService::QueryInterface(REFIID riid, void** ppvObj) {
    if (!ppvObj) return E_INVALIDARG;
    *ppvObj = nullptr;
    if (IsEqualIID(riid, IID_IUnknown) ||
        IsEqualIID(riid, IID_ITfTextInputProcessor) ||
        IsEqualIID(riid, IID_ITfTextInputProcessorEx)) {
        *ppvObj = static_cast<ITfTextInputProcessorEx*>(this);
    } else if (IsEqualIID(riid, IID_ITfThreadMgrEventSink)) {
        *ppvObj = static_cast<ITfThreadMgrEventSink*>(this);
    } else if (IsEqualIID(riid, IID_ITfThreadFocusSink)) {
        *ppvObj = static_cast<ITfThreadFocusSink*>(this);
    } else if (IsEqualIID(riid, IID_ITfTextEditSink)) {
        *ppvObj = static_cast<ITfTextEditSink*>(this);
    } else if (IsEqualIID(riid, IID_ITfTextLayoutSink)) {
        *ppvObj = static_cast<ITfTextLayoutSink*>(this);
    } else if (IsEqualIID(riid, IID_ITfKeyEventSink)) {
        *ppvObj = static_cast<ITfKeyEventSink*>(this);
    } else if (IsEqualIID(riid, IID_ITfCompositionSink)) {
        *ppvObj = static_cast<ITfCompositionSink*>(this);
    } else if (IsEqualIID(riid, IID_ITfActiveLanguageProfileNotifySink)) {
        *ppvObj = static_cast<ITfActiveLanguageProfileNotifySink*>(this);
    } else if (IsEqualIID(riid, IID_ITfDisplayAttributeProvider)) {
        *ppvObj = static_cast<ITfDisplayAttributeProvider*>(this);
    } else {
        return E_NOINTERFACE;
    }
    AddRef();
    return S_OK;
}

STDMETHODIMP_(ULONG) LiteImeTextService::AddRef() {
    return InterlockedIncrement(&refCount_);
}

STDMETHODIMP_(ULONG) LiteImeTextService::Release() {
    LONG r = InterlockedDecrement(&refCount_);
    if (r == 0) delete this;
    return r;
}

STDMETHODIMP LiteImeTextService::Activate(ITfThreadMgr* ptim, TfClientId tid) {
    return ActivateEx(ptim, tid, 0);
}

STDMETHODIMP LiteImeTextService::ActivateEx(ITfThreadMgr* ptim, TfClientId tid, DWORD dwFlags) {
    if (!ptim) return E_INVALIDARG;
    threadMgr_ = ptim;
    threadMgr_->AddRef();
    clientId_ = tid;
    activateFlags_ = dwFlags;
    testKeyDownPending_ = false;

    InitMessageWindow();
    inprocPopup_.SetNotifyTarget(msgHwnd_, kWmPopupClick);
    InitDisplayAttributeAtom();

    if (!candidateList_) {
        candidateList_ = new LiteImeCandidateList(this);
    }

    // Advise ThreadMgrEventSink, ThreadFocusSink & ActiveLanguageProfileNotifySink
    ITfSource* src = nullptr;
    if (SUCCEEDED(threadMgr_->QueryInterface(IID_ITfSource, reinterpret_cast<void**>(&src))) && src) {
        src->AdviseSink(IID_ITfThreadMgrEventSink, static_cast<ITfThreadMgrEventSink*>(this), &threadMgrSinkCookie_);
        src->AdviseSink(IID_ITfThreadFocusSink, static_cast<ITfThreadFocusSink*>(this), &threadFocusSinkCookie_);
        src->AdviseSink(IID_ITfActiveLanguageProfileNotifySink, static_cast<ITfActiveLanguageProfileNotifySink*>(this), &activeProfileSinkCookie_);
        src->Release();
    }

    // Advise KeyEventSink & register preserved keys (Ctrl+Space, Ctrl+.)
    ITfKeystrokeMgr* km = nullptr;
    HRESULT hrKey = E_FAIL;
    if (SUCCEEDED(threadMgr_->QueryInterface(IID_ITfKeystrokeMgr, reinterpret_cast<void**>(&km))) && km) {
        hrKey = km->AdviseKeyEventSink(clientId_, static_cast<ITfKeyEventSink*>(this), TRUE);
        TF_PRESERVEDKEY pkSpace{VK_SPACE, TF_MOD_CONTROL};
        static const wchar_t kDescSpace[] = L"Lite IME Toggle Chinese/English";
        km->PreserveKey(clientId_, GUID_LiteImePreservedCtrlSpace, &pkSpace, kDescSpace,
                        static_cast<ULONG>(wcslen(kDescSpace)));
        TF_PRESERVEDKEY pkPeriod{VK_OEM_PERIOD, TF_MOD_CONTROL};
        static const wchar_t kDescPeriod[] = L"Lite IME Toggle Punctuation";
        km->PreserveKey(clientId_, GUID_LiteImePreservedCtrlPeriod, &pkPeriod, kDescPeriod,
                        static_cast<ULONG>(wcslen(kDescPeriod)));
        km->Release();
    }

    // Only open keyboard compartment if not already open (mirrors WeaselTSF::ActivateEx)
    if (!IsKeyboardOpen()) {
        SetCompartmentDword(GUID_COMPARTMENT_KEYBOARD_OPENCLOSE, 1);
    }
    SetCompartmentDword(GUID_COMPARTMENT_KEYBOARD_INPUTMODE_CONVERSION, TF_CONVERSIONMODE_NATIVE | TF_CONVERSIONMODE_SYMBOL);
    InitCompartmentSink();

    // Register taskbar left-side [中]/[A] Language Bar indicator (GUID_LBI_INPUTMODE)
    ITfLangBarItemMgr* lbim = nullptr;
    if (SUCCEEDED(threadMgr_->QueryInterface(IID_ITfLangBarItemMgr, reinterpret_cast<void**>(&lbim))) && lbim) {
        langBarBtn_ = new LiteImeLangBarButton(this);
        if (FAILED(lbim->AddItem(langBarBtn_))) {
            langBarBtn_->DetachService();
            langBarBtn_->Release();
            langBarBtn_ = nullptr;
        } else {
            langBarBtn_->Show(TRUE);
        }
        lbim->Release();
    }

    TsfLogf("ActivateEx app=%s tid=%lu flags=0x%08lX immersive=%d hrKey=0x%08lX",
            appName_.c_str(), static_cast<unsigned long>(tid),
            static_cast<unsigned long>(dwFlags),
            ((dwFlags & TF_TMF_IMMERSIVEMODE) != 0) ? 1 : 0,
            static_cast<unsigned long>(hrKey));

    // Attach to currently focused document if any
    ITfDocumentMgr* docMgr = nullptr;
    if (SUCCEEDED(threadMgr_->GetFocus(&docMgr)) && docMgr) {
        OnSetFocus(docMgr, nullptr);
        docMgr->Release();
    }
    return S_OK;
}

STDMETHODIMP LiteImeTextService::Deactivate() {
    testKeyDownPending_ = false;
    EndCandidateUI();
    inprocPopup_.Destroy();
    ipc_.SendReset(reinterpret_cast<uint64_t>(msgHwnd_));
    ipc_.Disconnect();

    UninitCompartmentSink();
    UnadviseContextSinks();
    if (composition_) {
        composition_->Release();
        composition_ = nullptr;
    }
    if (focusContext_) {
        focusContext_->Release();
        focusContext_ = nullptr;
    }
    if (candidateList_) {
        candidateList_->DetachService();
        candidateList_->Release();
        candidateList_ = nullptr;
    }
    if (threadMgr_) {
        if (langBarBtn_) {
            ITfLangBarItemMgr* lbim = nullptr;
            if (SUCCEEDED(threadMgr_->QueryInterface(IID_ITfLangBarItemMgr, reinterpret_cast<void**>(&lbim))) && lbim) {
                lbim->RemoveItem(langBarBtn_);
                lbim->Release();
            }
            langBarBtn_->DetachService();
            langBarBtn_->Release();
            langBarBtn_ = nullptr;
        }
        ITfKeystrokeMgr* km = nullptr;
        if (SUCCEEDED(threadMgr_->QueryInterface(IID_ITfKeystrokeMgr, reinterpret_cast<void**>(&km))) && km) {
            TF_PRESERVEDKEY pkSpace{VK_SPACE, TF_MOD_CONTROL};
            km->UnpreserveKey(GUID_LiteImePreservedCtrlSpace, &pkSpace);
            TF_PRESERVEDKEY pkPeriod{VK_OEM_PERIOD, TF_MOD_CONTROL};
            km->UnpreserveKey(GUID_LiteImePreservedCtrlPeriod, &pkPeriod);
            km->UnadviseKeyEventSink(clientId_);
            km->Release();
        }
        if (threadMgrSinkCookie_ != TF_INVALID_COOKIE ||
            threadFocusSinkCookie_ != TF_INVALID_COOKIE ||
            activeProfileSinkCookie_ != TF_INVALID_COOKIE) {
            ITfSource* src = nullptr;
            if (SUCCEEDED(threadMgr_->QueryInterface(IID_ITfSource, reinterpret_cast<void**>(&src))) && src) {
                if (threadMgrSinkCookie_ != TF_INVALID_COOKIE) {
                    src->UnadviseSink(threadMgrSinkCookie_);
                    threadMgrSinkCookie_ = TF_INVALID_COOKIE;
                }
                if (threadFocusSinkCookie_ != TF_INVALID_COOKIE) {
                    src->UnadviseSink(threadFocusSinkCookie_);
                    threadFocusSinkCookie_ = TF_INVALID_COOKIE;
                }
                if (activeProfileSinkCookie_ != TF_INVALID_COOKIE) {
                    src->UnadviseSink(activeProfileSinkCookie_);
                    activeProfileSinkCookie_ = TF_INVALID_COOKIE;
                }
                src->Release();
            }
        }
        threadMgr_->Release();
        threadMgr_ = nullptr;
    }
    DestroyMessageWindow();
    clientId_ = TF_CLIENTID_NULL;
    activateFlags_ = 0;
    return S_OK;
}

STDMETHODIMP LiteImeTextService::OnInitDocumentMgr(ITfDocumentMgr*) { return S_OK; }
STDMETHODIMP LiteImeTextService::OnUninitDocumentMgr(ITfDocumentMgr*) { return S_OK; }
STDMETHODIMP LiteImeTextService::OnPushContext(ITfContext*) { return S_OK; }
STDMETHODIMP LiteImeTextService::OnPopContext(ITfContext*) { return S_OK; }

STDMETHODIMP LiteImeTextService::OnSetFocus(ITfDocumentMgr* pdimFocus, ITfDocumentMgr* /*pdimPrevFocus*/) {
    shiftTapCandidate_ = false;
    testKeyDownPending_ = false;
    hasLastCaret_ = false;
    lastCaretRect_ = IpcRect{};
    UnadviseContextSinks();
    if (focusContext_) {
        focusContext_->Release();
        focusContext_ = nullptr;
    }
    bool hasFocus = false;
    bool disabled = false;
    if (pdimFocus) {
        ITfContext* ctx = nullptr;
        if (SUCCEEDED(pdimFocus->GetTop(&ctx)) && ctx) {
            focusContext_ = ctx; // takes ownership of ref
            hasFocus = true;
            disabled = IsKeyboardDisabled(ctx);
            AdviseContextSinks(ctx);
        }
    }
    if (hasFocus) {
        RefreshUIHostMode(focusContext_);
    } else {
        EndCandidateUI();
        ScheduleInProcPopupHide();
    }
    bool suppressDaemon = useInProcUI_ || (candidateList_ && !candidateList_->ShouldShowOwnUI());
    IpcResponse resp;
    if (ipc_.SendFocus(hasFocus, disabled, reinterpret_cast<uint64_t>(msgHwnd_), appName_, suppressDaemon, resp) && !resp.mode.empty()) {
        cachedMode_ = resp.mode;
        if (hasFocus) {
            SyncModeCompartments(cachedMode_);
        }
    }
    return S_OK;
}

STDMETHODIMP LiteImeTextService::OnSetFocus(BOOL fForeground) {
    testKeyDownPending_ = false;
    IpcResponse resp;
    if (!fForeground) shiftTapCandidate_ = false;
    if (fForeground) {
        RefreshUIHostMode(focusContext_);
        bool disabled = focusContext_ ? IsKeyboardDisabled(focusContext_) : false;
        bool suppressDaemon = useInProcUI_ || (candidateList_ && !candidateList_->ShouldShowOwnUI());
        if (ipc_.SendFocus(true, disabled, reinterpret_cast<uint64_t>(msgHwnd_), appName_, suppressDaemon, resp) && !resp.mode.empty()) {
            cachedMode_ = resp.mode;
            SyncModeCompartments(cachedMode_);
        }
    } else {
        EndCandidateUI();
        ScheduleInProcPopupHide();
        ipc_.SendFocus(false, false, reinterpret_cast<uint64_t>(msgHwnd_), appName_, useInProcUI_, resp);
    }
    return S_OK;
}

STDMETHODIMP LiteImeTextService::OnSetThreadFocus() {
    testKeyDownPending_ = false;
    if (threadMgr_) {
        ITfDocumentMgr* docMgr = nullptr;
        if (SUCCEEDED(threadMgr_->GetFocus(&docMgr)) && docMgr) {
            OnSetFocus(docMgr, nullptr);
            docMgr->Release();
            return S_OK;
        }
    }
    RefreshUIHostMode(focusContext_);
    bool disabled = focusContext_ ? IsKeyboardDisabled(focusContext_) : false;
    bool suppressDaemon = useInProcUI_ || (candidateList_ && !candidateList_->ShouldShowOwnUI());
    IpcResponse resp;
    if (ipc_.SendFocus(true, disabled, reinterpret_cast<uint64_t>(msgHwnd_), appName_, suppressDaemon, resp) && !resp.mode.empty()) {
        cachedMode_ = resp.mode;
        SyncModeCompartments(cachedMode_);
    }
    return S_OK;
}

STDMETHODIMP LiteImeTextService::OnKillThreadFocus() {
    shiftTapCandidate_ = false;
    testKeyDownPending_ = false;
    EndCandidateUI();
    ScheduleInProcPopupHide();
    if (composition_ && focusContext_) {
        IpcResponse empty{};
        RequestApplyResponse(focusContext_, empty);
    }
    IpcResponse resp;
    ipc_.SendFocus(false, false, reinterpret_cast<uint64_t>(msgHwnd_), appName_, useInProcUI_, resp);
    return S_OK;
}

STDMETHODIMP LiteImeTextService::OnEndEdit(ITfContext* pic, TfEditCookie ecReadOnly, ITfEditRecord* pEditRecord) {
    if (inOwnEditSession_ || !pic || !pEditRecord || !composition_) return S_OK;
    BOOL selChanged = FALSE;
    if (pEditRecord->GetSelectionStatus(&selChanged) == S_OK && selChanged) {
        TF_SELECTION sel{};
        ULONG fetched = 0;
        if (pic->GetSelection(ecReadOnly, TF_DEFAULT_SELECTION, 1, &sel, &fetched) == S_OK && fetched == 1 && sel.range) {
            ITfRange* compRange = nullptr;
            if (SUCCEEDED(composition_->GetRange(&compRange)) && compRange) {
                if (!IsRangeCovered(ecReadOnly, sel.range, compRange)) {
                    // User clicked outside active composition range -> cleanly abort composition
                    EndCandidateUI();
                    ScheduleInProcPopupHide();
                    ipc_.SendReset(reinterpret_cast<uint64_t>(msgHwnd_));
                    IpcResponse empty{};
                    RequestApplyResponse(pic, empty);
                }
                compRange->Release();
            }
            sel.range->Release();
        }
    }
    return S_OK;
}

STDMETHODIMP LiteImeTextService::OnLayoutChange(ITfContext* pic, TfLayoutCode lcode, ITfContextView* /*pView*/) {
    if (!composition_ || !pic || pic != contextSinkCtx_) return S_OK;
    if (lcode == TF_LC_CHANGE) {
        HRESULT hrSession = S_OK;
        auto* sess = new CaretEditSession(this, pic);
        pic->RequestEditSession(clientId_, sess, TF_ES_ASYNCDONTCARE | TF_ES_READ, &hrSession);
        sess->Release();
    }
    return S_OK;
}

STDMETHODIMP LiteImeTextService::OnActivated(REFCLSID clsid, REFGUID /*guidProfile*/, BOOL fActivated) {
    if (!IsEqualCLSID(clsid, CLSID_LiteImeTextService)) {
        return S_OK;
    }
    if (fActivated) {
        if (langBarBtn_) langBarBtn_->Show(TRUE);
    } else {
        testKeyDownPending_ = false;
        EndCandidateUI();
        ScheduleInProcPopupHide();
        if (langBarBtn_) langBarBtn_->Show(FALSE);
    }
    return S_OK;
}

void LiteImeTextService::ProcessKeyDown(ITfContext* pic, WPARAM wParam, LPARAM lParam, BOOL* pfEaten) {
    *pfEaten = FALSE;
    if (IsKeyboardDisabled(pic)) {
        shiftTapCandidate_ = false;
        return;
    }

    // Track clean single Shift tap locally (<=350ms, no mouse click/drag, no Ctrl/Alt/Win).
    uint32_t mods = CurrentModifiers();
    if (wParam == VK_SHIFT || wParam == VK_LSHIFT || wParam == VK_RSHIFT) {
        bool mouseDown = ((GetAsyncKeyState(VK_LBUTTON) | GetAsyncKeyState(VK_RBUTTON)) & 0x8000) != 0;
        if ((mods & (kModCtrl | kModAlt | kModWin)) == 0 && !mouseDown) {
            if (!shiftTapCandidate_) {
                shiftTapCandidate_ = true;
                shiftDownTick_ = GetTickCount64();
            }
        } else {
            shiftTapCandidate_ = false;
        }
        return;
    }
    shiftTapCandidate_ = false;

    // Fast-path local passthrough (zero IPC) for OS/app shortcuts & function keys
    if ((mods & (kModAlt | kModWin)) != 0) {
        return;
    }
    if (wParam >= VK_F1 && wParam <= VK_F24) {
        return;
    }
    if ((mods & kModCtrl) != 0) {
        // Idle: keep the zero-IPC fast path for unrelated Ctrl combos. While composing, forward
        // every Ctrl combo to the daemon so its shortcut list is the single source of truth
        // (unknown combos come back Eat=false and reach the host unchanged).
        bool wantCtrl = (wParam == VK_SPACE) || (wParam == VK_OEM_PERIOD) || composition_ != nullptr;
        if (!wantCtrl) {
            return;
        }
    }

    if (pic && pic != focusContext_) {
        if (focusContext_) focusContext_->Release();
        focusContext_ = pic;
        focusContext_->AddRef();
        AdviseContextSinks(pic);
    }

    RefreshUIHostMode(pic);
    char ch = TranslateKeyToAscii(wParam, lParam);
    IpcRect rect = FallbackGuiCaretRect();
    if (!lastCaretRect_.valid && rect.valid) {
        lastCaretRect_ = rect;
    }
    bool suppressDaemon = useInProcUI_ || (candidateList_ && !candidateList_->ShouldShowOwnUI());
    IpcResponse resp;
    if (!ipc_.SendKey(false, static_cast<uint32_t>(wParam), ch,
                      mods, true, rect, reinterpret_cast<uint64_t>(msgHwnd_), appName_, suppressDaemon, resp)) {
        // Daemon offline or timeout -> clean passthrough, never freeze host!
        return;
    }

    *pfEaten = resp.eat ? TRUE : FALSE;
    if (!resp.mode.empty()) cachedMode_ = resp.mode;
    SyncModeCompartments(resp.mode);
    // Only touch the host composition when the daemon actually asked us to eat the key or supplied
    // commit/preedit text. An unhandled key (Eat=false, empty commit/preedit) must leave the host
    // inline preedit untouched instead of ending the composition while the daemon still composes.
    if (resp.eat || !resp.commit.empty() || !resp.preedit.empty()) {
        RequestApplyResponse(pic, resp);
    }
    UpdateCandidateUI(resp);
}

STDMETHODIMP LiteImeTextService::OnTestKeyDown(ITfContext* pic, WPARAM wParam, LPARAM lParam, BOOL* pfEaten) {
    if (!pfEaten) return E_INVALIDARG;
    // Mirrors WeaselTSF/KeyEventSink.cpp: handles hosts sending duplicate OnTestKeyDown
    // or skipping OnKeyDown, while cutting IPC traffic in half (1 round-trip per key).
    // Suppress duplicate probes of one message, not a different key repeat
    // delivered inside the timeout when the host skipped OnKeyDown.
    const LONG messageTime = GetMessageTime();
    if (testKeyDownPending_ && pendingTestVk_ == wParam &&
        pendingTestMessageTime_ == messageTime && pendingTestFlags_ == lParam &&
        (GetTickCount64() - testKeyDownTick_) <= 150) {
        *pfEaten = TRUE;
        return S_OK;
    }
    testKeyDownPending_ = false;
    pendingTestVk_ = 0;
    ProcessKeyDown(pic, wParam, lParam, pfEaten);
    if (*pfEaten) {
        testKeyDownPending_ = true;
        pendingTestVk_ = wParam;
        pendingTestMessageTime_ = messageTime;
        pendingTestFlags_ = lParam;
        testKeyDownTick_ = GetTickCount64();
    }
    return S_OK;
}

STDMETHODIMP LiteImeTextService::OnKeyDown(ITfContext* pic, WPARAM wParam, LPARAM lParam, BOOL* pfEaten) {
    if (!pfEaten) return E_INVALIDARG;
    if (testKeyDownPending_ && pendingTestVk_ == wParam) {
        testKeyDownPending_ = false;
        pendingTestVk_ = 0;
        *pfEaten = TRUE;
        return S_OK;
    }
    testKeyDownPending_ = false;
    pendingTestVk_ = 0;
    ProcessKeyDown(pic, wParam, lParam, pfEaten);
    return S_OK;
}

STDMETHODIMP LiteImeTextService::OnTestKeyUp(ITfContext* pic, WPARAM wParam, LPARAM /*lParam*/, BOOL* pfEaten) {
    if (!pfEaten) return E_INVALIDARG;
    testKeyDownPending_ = false;
    *pfEaten = FALSE;
    if (wParam == VK_SHIFT || wParam == VK_LSHIFT || wParam == VK_RSHIFT) {
        ULONGLONG elapsed = GetTickCount64() - shiftDownTick_;
        bool mouseDown = ((GetAsyncKeyState(VK_LBUTTON) | GetAsyncKeyState(VK_RBUTTON)) & 0x8000) != 0;
        if (shiftTapCandidate_ && elapsed <= 350 && !mouseDown &&
            (CurrentModifiers() & (kModCtrl | kModAlt | kModWin)) == 0) {
            shiftTapCandidate_ = false;
            ITfContext* ctx = pic ? pic : focusContext_;
            if (IsKeyboardDisabled(ctx)) return S_OK;
            RefreshUIHostMode(ctx);
            bool suppressDaemon = useInProcUI_ || (candidateList_ && !candidateList_->ShouldShowOwnUI());
            IpcResponse resp;
            if (ipc_.SendShiftTap(reinterpret_cast<uint64_t>(msgHwnd_), appName_, suppressDaemon, resp)) {
                if (!resp.mode.empty()) cachedMode_ = resp.mode;
                SyncModeCompartments(resp.mode);
                TsfLogf("ShiftTap toggle -> mode=%s", resp.mode.c_str());
                if (!resp.commit.empty() || composition_ != nullptr) {
                    RequestApplyResponse(ctx, resp);
                }
                UpdateCandidateUI(resp);
            } else {
                TsfLogf("ShiftTap toggle rejected or IPC unavailable");
            }
        } else {
            shiftTapCandidate_ = false;
        }
    }
    return S_OK;
}

STDMETHODIMP LiteImeTextService::OnKeyUp(ITfContext* pic, WPARAM wParam, LPARAM lParam, BOOL* pfEaten) {
    // Some hosts skip the test callback. The first callback consumes the
    // tap candidate, so a host delivering both cannot toggle twice.
    return OnTestKeyUp(pic, wParam, lParam, pfEaten);
}

STDMETHODIMP LiteImeTextService::OnPreservedKey(ITfContext* pic, REFGUID rguid, BOOL* pfEaten) {
    if (!pfEaten) return E_INVALIDARG;
    testKeyDownPending_ = false;
    *pfEaten = FALSE;
    ITfContext* ctx = pic ? pic : focusContext_;
    if (IsKeyboardDisabled(ctx)) return S_OK;

    WPARAM vk = 0;
    char ch = 0;
    if (IsEqualGUID(rguid, GUID_LiteImePreservedCtrlSpace)) {
        vk = VK_SPACE;
        ch = ' ';
    } else if (IsEqualGUID(rguid, GUID_LiteImePreservedCtrlPeriod)) {
        vk = VK_OEM_PERIOD;
        ch = '.';
    } else {
        return S_OK;
    }

    if (pic && pic != focusContext_) {
        if (focusContext_) focusContext_->Release();
        focusContext_ = pic;
        focusContext_->AddRef();
        AdviseContextSinks(pic);
    }

    RefreshUIHostMode(ctx);
    bool suppressDaemon = useInProcUI_ || (candidateList_ && !candidateList_->ShouldShowOwnUI());
    IpcResponse resp;
    IpcRect rect = FallbackGuiCaretRect();
    if (!ipc_.SendKey(false, static_cast<uint32_t>(vk), ch, kModCtrl, true, rect,
                      reinterpret_cast<uint64_t>(msgHwnd_), appName_, suppressDaemon, resp)) {
        return S_OK;
    }
    *pfEaten = resp.eat ? TRUE : FALSE;
    if (!resp.mode.empty()) cachedMode_ = resp.mode;
    SyncModeCompartments(resp.mode);
    TsfLogf("PreservedKey vk=0x%X -> mode=%s eat=%d",
            static_cast<unsigned>(vk), resp.mode.c_str(), resp.eat ? 1 : 0);
    if (ctx && (resp.eat || !resp.commit.empty() || composition_ != nullptr)) {
        RequestApplyResponse(ctx, resp);
    }
    UpdateCandidateUI(resp);
    return S_OK;
}

STDMETHODIMP LiteImeTextService::OnCompositionTerminated(TfEditCookie /*ecWrite*/, ITfComposition* pComposition) {
    // Mirrors WeaselTSF/Composition.cpp: EndComposition() may synchronously fire
    // OnCompositionTerminated for the composition we already closed. Only match active composition.
    if (!composition_ || pComposition != composition_) {
        return S_OK;
    }
    composition_->Release();
    composition_ = nullptr;
    testKeyDownPending_ = false;
    EndCandidateUI();
    ScheduleInProcPopupHide();
    ipc_.SendReset(reinterpret_cast<uint64_t>(msgHwnd_));
    return S_OK;
}

STDMETHODIMP LiteImeTextService::EnumDisplayAttributeInfo(IEnumTfDisplayAttributeInfo** ppEnum) {
    if (!ppEnum) return E_INVALIDARG;
    *ppEnum = new DisplayAttrEnumerator();
    return S_OK;
}

STDMETHODIMP LiteImeTextService::GetDisplayAttributeInfo(REFGUID guidInfo, ITfDisplayAttributeInfo** ppInfo) {
    if (!ppInfo) return E_INVALIDARG;
    *ppInfo = nullptr;
    if (IsEqualGUID(guidInfo, GUID_LiteImeDisplayAttrInput)) {
        *ppInfo = new InputDisplayAttributeInfo();
        return S_OK;
    }
    return E_INVALIDARG;
}

void LiteImeTextService::InitDisplayAttributeAtom() {
    ITfCategoryMgr* catMgr = nullptr;
    if (SUCCEEDED(CoCreateInstance(CLSID_TF_CategoryMgr, nullptr, CLSCTX_INPROC_SERVER,
                                   IID_ITfCategoryMgr, reinterpret_cast<void**>(&catMgr))) && catMgr) {
        catMgr->RegisterGUID(GUID_LiteImeDisplayAttrInput, &displayAttrAtom_);
        catMgr->Release();
    }
}

void LiteImeTextService::ApplyDisplayAttribute(TfEditCookie ec, ITfContext* pic, ITfRange* range) {
    if (!pic || !range || displayAttrAtom_ == TF_INVALID_GUIDATOM) return;
    ITfProperty* prop = nullptr;
    if (SUCCEEDED(pic->GetProperty(GUID_PROP_ATTRIBUTE, &prop)) && prop) {
        VARIANT var;
        VariantInit(&var);
        var.vt = VT_I4;
        var.lVal = static_cast<LONG>(displayAttrAtom_);
        prop->SetValue(ec, range, &var);
        prop->Release();
    }
}

void LiteImeTextService::ClearDisplayAttributes(TfEditCookie ec, ITfContext* pic, ITfRange* range) {
    if (!pic || !range) return;
    ITfProperty* prop = nullptr;
    if (SUCCEEDED(pic->GetProperty(GUID_PROP_ATTRIBUTE, &prop)) && prop) {
        prop->Clear(ec, range);
        prop->Release();
    }
}

void LiteImeTextService::EndCompositionSafe(TfEditCookie ec, ITfContext* pic, bool clearText) {
    if (!composition_) return;
    // CRITICAL (mirrors WeaselTSF/Composition.cpp): drop ownership BEFORE calling EndComposition
    // so synchronous OnCompositionTerminated callbacks cannot double-release or null-dereference.
    ITfComposition* oldComp = composition_;
    composition_ = nullptr;

    ITfRange* range = nullptr;
    if (SUCCEEDED(oldComp->GetRange(&range)) && range) {
        ClearDisplayAttributes(ec, pic, range);
        if (clearText) {
            range->SetText(ec, 0, L"", 0);
        }
        range->Release();
    }
    oldComp->EndComposition(ec);
    oldComp->Release();
}

int LiteImeTextService::MonitorDpiAt(int x, int y) {
    typedef HRESULT (WINAPI *GetDpiForMonitorFn)(HMONITOR, int, UINT*, UINT*);
    static GetDpiForMonitorFn fn = []() -> GetDpiForMonitorFn {
        HMODULE shcore = LoadLibraryW(L"shcore.dll");
        return shcore ? reinterpret_cast<GetDpiForMonitorFn>(GetProcAddress(shcore, "GetDpiForMonitor")) : nullptr;
    }();
    if (fn) {
        POINT pt{x, y};
        HMONITOR mon = MonitorFromPoint(pt, MONITOR_DEFAULTTONEAREST);
        UINT dx = 96, dy = 96;
        if (mon && SUCCEEDED(fn(mon, 0 /*MDT_EFFECTIVE_DPI*/, &dx, &dy)) && dx > 0) {
            return static_cast<int>(dx);
        }
    }
    return 96;
}

void LiteImeTextService::RequestApplyResponse(ITfContext* pic, const IpcResponse& resp) {
    if (!pic) return;
    HRESULT hrSession = S_OK;
    auto* sess = new ApplyEditSession(this, pic, resp.commit, resp.preedit);
    HRESULT hr = pic->RequestEditSession(clientId_, sess, TF_ES_ASYNCDONTCARE | TF_ES_READWRITE, &hrSession);
    if (FAILED(hr) || FAILED(hrSession)) {
        TsfLogf("RequestEditSession failed hr=0x%08lX hrSession=0x%08lX",
                static_cast<unsigned long>(hr), static_cast<unsigned long>(hrSession));
    }
    sess->Release();
}

void LiteImeTextService::DoApplyResponse(TfEditCookie ec, ITfContext* pic,
                                         const std::wstring& commitText,
                                         const std::wstring& preeditText) {
    struct ScopedFlag {
        bool& f;
        explicit ScopedFlag(bool& flag) : f(flag) { f = true; }
        ~ScopedFlag() { f = false; }
    } editGuard(inOwnEditSession_);

    // 1. If we have finalized commit text, write it and safely close existing composition
    if (!commitText.empty()) {
        if (composition_) {
            ITfRange* range = nullptr;
            if (SUCCEEDED(composition_->GetRange(&range)) && range) {
                ClearDisplayAttributes(ec, pic, range);
                range->SetText(ec, 0, commitText.c_str(), static_cast<LONG>(commitText.size()));
                range->Collapse(ec, TF_ANCHOR_END);
                TF_SELECTION sel{};
                sel.range = range;
                sel.style.ase = TF_AE_NONE;
                pic->SetSelection(ec, 1, &sel);
                range->Release();
            }
            EndCompositionSafe(ec, pic, false);
        } else {
            ITfInsertAtSelection* ias = nullptr;
            bool inserted = false;
            if (SUCCEEDED(pic->QueryInterface(IID_ITfInsertAtSelection, reinterpret_cast<void**>(&ias))) && ias) {
                ITfRange* range = nullptr;
                if (SUCCEEDED(ias->InsertTextAtSelection(ec, 0, commitText.c_str(),
                                                         static_cast<LONG>(commitText.size()), &range)) && range) {
                    range->Collapse(ec, TF_ANCHOR_END);
                    TF_SELECTION sel{};
                    sel.range = range;
                    sel.style.ase = TF_AE_NONE;
                    pic->SetSelection(ec, 1, &sel);
                    range->Release();
                    inserted = true;
                }
                ias->Release();
            }
            if (!inserted) {
                // Hosts without ITfInsertAtSelection (e.g. console hosts like OpenConsole/Tern):
                // write the commit text over the current selection range instead.
                TF_SELECTION sel{};
                ULONG fetched = 0;
                if (SUCCEEDED(pic->GetSelection(ec, TF_DEFAULT_SELECTION, 1, &sel, &fetched)) && fetched > 0 && sel.range) {
                    HRESULT hrSet = sel.range->SetText(ec, 0, commitText.c_str(), static_cast<LONG>(commitText.size()));
                    if (SUCCEEDED(hrSet)) {
                        sel.range->Collapse(ec, TF_ANCHOR_END);
                        sel.style.ase = TF_AE_NONE;
                        pic->SetSelection(ec, 1, &sel);
                        inserted = true;
                    } else {
                        TsfLogf("commit fallback SetText failed hr=0x%08lX", static_cast<unsigned long>(hrSet));
                    }
                    sel.range->Release();
                }
            }
            if (!inserted) {
                TsfLogf("commit insert failed: no ITfInsertAtSelection and no selection range");
            }
        }
    }

    // 2. If preedit is non-empty, start or update inline composition and query exact caret rect
    if (!preeditText.empty()) {
        if (!composition_) {
            ITfContextComposition* cc = nullptr;
            ITfInsertAtSelection* ias = nullptr;
            if (SUCCEEDED(pic->QueryInterface(IID_ITfContextComposition, reinterpret_cast<void**>(&cc))) && cc) {
                ITfRange* range = nullptr;
                if (SUCCEEDED(pic->QueryInterface(IID_ITfInsertAtSelection, reinterpret_cast<void**>(&ias))) && ias) {
                    ias->InsertTextAtSelection(ec, TF_IAS_QUERYONLY, L"", 0, &range);
                }
                if (!range) {
                    TF_SELECTION sel{};
                    ULONG fetched = 0;
                    if (SUCCEEDED(pic->GetSelection(ec, TF_DEFAULT_SELECTION, 1, &sel, &fetched)) && fetched > 0 && sel.range) {
                        range = sel.range;
                    }
                }
                if (range) {
                    HRESULT hrStart = cc->StartComposition(ec, range, static_cast<ITfCompositionSink*>(this), &composition_);
                    if (FAILED(hrStart)) {
                        TsfLogf("StartComposition failed hr=0x%08lX", static_cast<unsigned long>(hrStart));
                    }
                    range->Release();
                }
            }
            if (ias) ias->Release();
            if (cc) cc->Release();
        }
        if (composition_) {
            ITfRange* range = nullptr;
            if (SUCCEEDED(composition_->GetRange(&range)) && range) {
                range->SetText(ec, 0, preeditText.c_str(), static_cast<LONG>(preeditText.size()));
                ApplyDisplayAttribute(ec, pic, range);
                ITfRange* caretRange = nullptr;
                if (SUCCEEDED(range->Clone(&caretRange)) && caretRange) {
                    caretRange->Collapse(ec, TF_ANCHOR_END);
                    TF_SELECTION sel{};
                    sel.range = caretRange;
                    sel.style.ase = TF_AE_NONE;
                    pic->SetSelection(ec, 1, &sel);
                    caretRange->Release();
                }
                range->Release();
            }
            DoQueryCaretRect(ec, pic);
        }
    } else if (composition_) {
        // Preedit cleared (Esc / Backspace to empty) -> remove composition text & end composition safely
        EndCompositionSafe(ec, pic, true);
        hasLastCaret_ = false;
    }
}

void LiteImeTextService::DoQueryCaretRect(TfEditCookie ec, ITfContext* pic) {
    if (!pic || !composition_) return;
    ITfContextView* view = nullptr;
    ITfRange* range = nullptr;
    IpcRect outRect;

    if (SUCCEEDED(pic->GetActiveView(&view)) && view) {
        if (SUCCEEDED(composition_->GetRange(&range)) && range) {
            ITfRange* startRange = nullptr;
            ITfRange* queryRange = range;
            if (SUCCEEDED(range->Clone(&startRange)) && startRange) {
                startRange->Collapse(ec, TF_ANCHOR_START);
                queryRange = startRange;
            }
            RECT rc{};
            BOOL clipped = FALSE;
            HRESULT hr = view->GetTextExt(ec, queryRange, &rc, &clipped);
            if (FAILED(hr) || (rc.right <= rc.left && rc.bottom <= rc.top)) {
                hr = view->GetTextExt(ec, range, &rc, &clipped);
            }
            if (startRange) startRange->Release();
            if (SUCCEEDED(hr) && (rc.right > rc.left || rc.bottom > rc.top)) {
                outRect.x = rc.left;
                outRect.y = rc.top;
                outRect.w = rc.right - rc.left;
                outRect.h = rc.bottom - rc.top;
                outRect.dpi = MonitorDpiAt(rc.left, rc.top);
                outRect.valid = true;
            }
        }
        if (!outRect.valid) {
            RECT scr{};
            if (SUCCEEDED(view->GetScreenExt(&scr)) && (scr.right > scr.left && scr.bottom > scr.top)) {
                outRect.x = scr.left + 8;
                outRect.y = scr.top + 4;
                outRect.w = 2;
                outRect.h = 22;
                outRect.dpi = MonitorDpiAt(outRect.x, outRect.y);
                outRect.valid = true;
            }
        }
    }
    if (range) range->Release();
    if (view) view->Release();

    if (!outRect.valid) {
        outRect = FallbackGuiCaretRect();
    }
    if (outRect.valid) {
        auto absDiff = [](int a, int b) { return a > b ? (a - b) : (b - a); };
        if (hasLastCaret_ &&
            absDiff(outRect.x, lastCaretX_) <= 2 &&
            absDiff(outRect.y, lastCaretY_) <= 2 &&
            absDiff(outRect.h, lastCaretH_) <= 2) {
            return;
        }
        hasLastCaret_ = true;
        lastCaretX_ = outRect.x;
        lastCaretY_ = outRect.y;
        lastCaretH_ = outRect.h;
        lastCaretRect_ = outRect;
        if (useInProcUI_) {
            ScheduleInProcPopupCaret();
        } else {
            ipc_.SendCaret(outRect, reinterpret_cast<uint64_t>(msgHwnd_));
        }
    }
}

void LiteImeTextService::RefreshUIHostMode(ITfContext* pic) {
    DWORD band = 1;
    bool wantInProc = InProcCandidatePopup::QueryHostMode(activateFlags_, pic, appName_, band);
    hostBand_ = band;
    if (useInProcUI_ && !wantInProc) {
        ScheduleInProcPopupHide();
    }
    useInProcUI_ = wantInProc;
}

void LiteImeTextService::UpdateCandidateUI(const IpcResponse& resp) {
    if (candidateList_) {
        if (resp.show_popup && !resp.candidates.empty()) {
            candidateList_->UpdateUI(threadMgr_, resp);
        } else {
            candidateList_->EndUI(threadMgr_);
        }
    }

    // If a UI-less host took over rendering via ITfUIElementMgr (*pbShow == FALSE), do not show our own popup.
    if (candidateList_ && !candidateList_->ShouldShowOwnUI()) {
        ScheduleInProcPopupHide();
        return;
    }

    ScheduleInProcPopupSync(resp);
}

void LiteImeTextService::EndCandidateUI() {
    if (candidateList_) {
        candidateList_->EndUI(threadMgr_);
    }
}

void LiteImeTextService::ScheduleInProcPopupSync(const IpcResponse& resp) {
    if (!useInProcUI_) {
        return;
    }
    pendingPopupResp_ = resp;
    pendingPopupUpdate_ = true;
    pendingPopupHide_ = false;
    pendingPopupCaretOnly_ = false;
    if (msgHwnd_ && !popupMsgQueued_) {
        popupMsgQueued_ = true;
        PostMessageW(msgHwnd_, kWmSyncPopup, 0, 0);
    }
}

void LiteImeTextService::ScheduleInProcPopupCaret() {
    if (!useInProcUI_) return;
    if (!pendingPopupUpdate_ && !pendingPopupHide_) {
        pendingPopupCaretOnly_ = true;
    }
    if (msgHwnd_ && !popupMsgQueued_) {
        popupMsgQueued_ = true;
        PostMessageW(msgHwnd_, kWmSyncPopup, 0, 0);
    }
}

void LiteImeTextService::ScheduleInProcPopupHide() {
    pendingPopupUpdate_ = false;
    pendingPopupCaretOnly_ = false;
    pendingPopupHide_ = true;
    if (msgHwnd_ && !popupMsgQueued_) {
        popupMsgQueued_ = true;
        PostMessageW(msgHwnd_, kWmSyncPopup, 0, 0);
    }
}

void LiteImeTextService::FlushPendingInProcPopup() {
    popupMsgQueued_ = false;
    if (pendingPopupHide_) {
        pendingPopupHide_ = false;
        inprocPopup_.Hide();
        return;
    }
    if (pendingPopupUpdate_) {
        pendingPopupUpdate_ = false;
        pendingPopupCaretOnly_ = false;
        if (useInProcUI_ && (!candidateList_ || candidateList_->ShouldShowOwnUI())) {
            inprocPopup_.Update(hostBand_, pendingPopupResp_, lastCaretRect_);
        } else {
            inprocPopup_.Hide();
        }
        return;
    }
    if (pendingPopupCaretOnly_) {
        pendingPopupCaretOnly_ = false;
        if (useInProcUI_ && (!candidateList_ || candidateList_->ShouldShowOwnUI())) {
            inprocPopup_.UpdateCaret(hostBand_, lastCaretRect_);
        }
    }
}

void LiteImeTextService::PostPopupAction(int action) {
    if (msgHwnd_) {
        PostMessageW(msgHwnd_, kWmPopupClick, static_cast<WPARAM>(action), 0);
    }
}

void LiteImeTextService::AbortCompositionFromUIElement() {
    testKeyDownPending_ = false;
    EndCandidateUI();
    ScheduleInProcPopupHide();
    ipc_.SendReset(reinterpret_cast<uint64_t>(msgHwnd_));
    if (composition_ && focusContext_) {
        IpcResponse empty{};
        RequestApplyResponse(focusContext_, empty);
    }
}

void LiteImeTextService::HandleOpenCloseCompartmentChanged() {
    if (!IsKeyboardOpen()) {
        testKeyDownPending_ = false;
        EndCandidateUI();
        ScheduleInProcPopupHide();
        ipc_.SendReset(reinterpret_cast<uint64_t>(msgHwnd_));
        if (composition_ && focusContext_) {
            IpcResponse empty{};
            RequestApplyResponse(focusContext_, empty);
        }
    }
}

void LiteImeTextService::HandleInProcPopupAction(int action) {
    IpcResponse resp;
    bool ok = false;
    if (action >= 0) {
        ok = ipc_.SendSelect(action, resp);
    } else if (action == -2) {
        ok = ipc_.SendPage(-1, resp);
    } else if (action == -3) {
        ok = ipc_.SendPage(1, resp);
    }
    if (!ok) return;
    if (!resp.mode.empty()) cachedMode_ = resp.mode;
    SyncModeCompartments(resp.mode);
    if (focusContext_ && (!resp.commit.empty() || !resp.preedit.empty() || composition_ != nullptr)) {
        RequestApplyResponse(focusContext_, resp);
    }
    UpdateCandidateUI(resp);
}

void LiteImeTextService::HandleAsyncCommitNotify() {
    if (!focusContext_ || IsKeyboardDisabled(focusContext_)) {
        TsfLogf("commit notify ignored: focus=%d disabled=%d", focusContext_ ? 1 : 0,
                focusContext_ ? (IsKeyboardDisabled(focusContext_) ? 1 : 0) : 0);
        return;
    }
    IpcResponse resp;
    // Poll returns the pending commit and the composition in one locked snapshot.
    if (!ipc_.PollCommit(resp)) {
        TsfLogf("commit notify: poll_commit failed");
        return;
    }
    TsfLogf("commit notify: poll commit_len=%u preedit_len=%u", static_cast<unsigned>(resp.commit.size()),
            static_cast<unsigned>(resp.preedit.size()));
    if (!resp.mode.empty()) cachedMode_ = resp.mode;
    SyncModeCompartments(cachedMode_);
    if (!resp.commit.empty() || !resp.preedit.empty() || composition_ != nullptr) {
        RequestApplyResponse(focusContext_, resp);
    }
    UpdateCandidateUI(resp);
}

bool LiteImeTextService::InitMessageWindow() {
    if (IsLoaderLockHeld()) return false;
    wmCommitNotify_ = RegisterWindowMessageW(LITEIME_COMMIT_MSG);
    wmRefreshFocus_ = RegisterWindowMessageW(L"LiteIME_RefreshFocus");
    static const wchar_t* kCls = L"LiteImeTsfMsgWnd";
    WNDCLASSW wc{};
    wc.lpfnWndProc = MsgWndProc;
    wc.hInstance = g_hInst;
    wc.lpszClassName = kCls;
    RegisterClassW(&wc);
    msgHwnd_ = CreateWindowExW(0, kCls, L"", 0, 0, 0, 0, 0, HWND_MESSAGE, nullptr, g_hInst, this);
    if (msgHwnd_ && wmCommitNotify_ != 0) {
        ChangeWindowMessageFilterEx(msgHwnd_, wmCommitNotify_, MSGFLT_ALLOW, nullptr);
    }
    return msgHwnd_ != nullptr;
}

void LiteImeTextService::DestroyMessageWindow() {
    if (IsLoaderLockHeld()) {
        msgHwnd_ = nullptr;
        return;
    }
    if (msgHwnd_ && IsWindow(msgHwnd_)) {
        DestroyWindow(msgHwnd_);
    }
    msgHwnd_ = nullptr;
}

LRESULT CALLBACK LiteImeTextService::MsgWndProc(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
    if (msg == WM_NCCREATE) {
        auto* cs = reinterpret_cast<CREATESTRUCTW*>(lp);
        SetWindowLongPtrW(hwnd, GWLP_USERDATA, reinterpret_cast<LONG_PTR>(cs->lpCreateParams));
        return DefWindowProcW(hwnd, msg, wp, lp);
    }
    if (msg == WM_NCDESTROY) {
        SetWindowLongPtrW(hwnd, GWLP_USERDATA, 0);
        return DefWindowProcW(hwnd, msg, wp, lp);
    }
    auto* self = reinterpret_cast<LiteImeTextService*>(GetWindowLongPtrW(hwnd, GWLP_USERDATA));
    if (self) {
        if (self->wmRefreshFocus_ != 0 && msg == self->wmRefreshFocus_) {
            // A restarted daemon has no host until the next TSF event. Check
            // foreground ownership again in case focus moved since the post.
            GUITHREADINFO info{};
            info.cbSize = sizeof(info);
            ITfDocumentMgr* doc = nullptr;
            if (self->threadMgr_ && GetGUIThreadInfo(0, &info) && info.hwndFocus &&
                GetWindowThreadProcessId(info.hwndFocus, nullptr) == GetCurrentThreadId() &&
                SUCCEEDED(self->threadMgr_->GetFocus(&doc)) && doc) {
                self->OnSetFocus(doc, nullptr);
                doc->Release();
            }
            return 0;
        }
        if (self->wmCommitNotify_ != 0 && msg == self->wmCommitNotify_) {
            self->HandleAsyncCommitNotify();
            return 0;
        }
        if (msg == kWmSyncPopup) {
            self->FlushPendingInProcPopup();
            return 0;
        }
        if (msg == kWmPopupClick) {
            self->HandleInProcPopupAction(static_cast<int>(static_cast<intptr_t>(wp)));
            return 0;
        }
    }
    return DefWindowProcW(hwnd, msg, wp, lp);
}

void LiteImeTextService::AdviseContextSinks(ITfContext* pic) {
    UnadviseContextSinks();
    if (!pic) return;
    ITfSource* src = nullptr;
    if (SUCCEEDED(pic->QueryInterface(IID_ITfSource, reinterpret_cast<void**>(&src))) && src) {
        bool any = false;
        if (SUCCEEDED(src->AdviseSink(IID_ITfTextEditSink, static_cast<ITfTextEditSink*>(this), &textEditSinkCookie_))) {
            any = true;
        } else {
            textEditSinkCookie_ = TF_INVALID_COOKIE;
        }
        if (SUCCEEDED(src->AdviseSink(IID_ITfTextLayoutSink, static_cast<ITfTextLayoutSink*>(this), &layoutSinkCookie_))) {
            any = true;
        } else {
            layoutSinkCookie_ = TF_INVALID_COOKIE;
        }
        if (any) {
            contextSinkCtx_ = pic;
            contextSinkCtx_->AddRef();
        }
        src->Release();
    }
}

void LiteImeTextService::UnadviseContextSinks() {
    if (contextSinkCtx_) {
        ITfSource* src = nullptr;
        if (SUCCEEDED(contextSinkCtx_->QueryInterface(IID_ITfSource, reinterpret_cast<void**>(&src))) && src) {
            if (textEditSinkCookie_ != TF_INVALID_COOKIE) {
                src->UnadviseSink(textEditSinkCookie_);
                textEditSinkCookie_ = TF_INVALID_COOKIE;
            }
            if (layoutSinkCookie_ != TF_INVALID_COOKIE) {
                src->UnadviseSink(layoutSinkCookie_);
                layoutSinkCookie_ = TF_INVALID_COOKIE;
            }
            src->Release();
        }
        contextSinkCtx_->Release();
        contextSinkCtx_ = nullptr;
    }
    textEditSinkCookie_ = TF_INVALID_COOKIE;
    layoutSinkCookie_ = TF_INVALID_COOKIE;
}

void LiteImeTextService::InitCompartmentSink() {
    UninitCompartmentSink();
    if (!threadMgr_) return;
    openCloseSink_ = new OpenCloseCompartmentSink(this);
    if (!openCloseSink_->Advise(threadMgr_)) {
        openCloseSink_->DetachService();
        openCloseSink_->Release();
        openCloseSink_ = nullptr;
    }
}

void LiteImeTextService::UninitCompartmentSink() {
    if (openCloseSink_) {
        openCloseSink_->Unadvise();
        openCloseSink_->DetachService();
        openCloseSink_->Release();
        openCloseSink_ = nullptr;
    }
}

bool LiteImeTextService::IsKeyboardOpen() const {
    if (!threadMgr_) return true;
    bool open = false;
    ITfCompartmentMgr* cm = nullptr;
    if (SUCCEEDED(threadMgr_->QueryInterface(IID_ITfCompartmentMgr, reinterpret_cast<void**>(&cm))) && cm) {
        ITfCompartment* comp = nullptr;
        if (SUCCEEDED(cm->GetCompartment(GUID_COMPARTMENT_KEYBOARD_OPENCLOSE, &comp)) && comp) {
            VARIANT var;
            VariantInit(&var);
            if (SUCCEEDED(comp->GetValue(&var)) && var.vt == VT_I4) {
                open = (var.lVal != 0);
            }
            comp->Release();
        }
        cm->Release();
    }
    return open;
}

bool LiteImeTextService::IsKeyboardDisabled(ITfContext* pic) {
    if (!pic) return true;

    // 1. Standard TSF compartments (mirrors WeaselTSF/Compartment.cpp::_IsKeyboardDisabled):
    // handles XAML/UWP non-editable focus, password boxes, and disabled contexts reliably.
    ITfCompartmentMgr* cm = nullptr;
    if (SUCCEEDED(pic->QueryInterface(IID_ITfCompartmentMgr, reinterpret_cast<void**>(&cm))) && cm) {
        bool disabled = false;
        auto checkComp = [&](REFGUID guid) {
            ITfCompartment* comp = nullptr;
            if (SUCCEEDED(cm->GetCompartment(guid, &comp)) && comp) {
                VARIANT var;
                VariantInit(&var);
                if (SUCCEEDED(comp->GetValue(&var)) && var.vt == VT_I4 && var.lVal != 0) {
                    disabled = true;
                }
                comp->Release();
            }
        };
        checkComp(GUID_COMPARTMENT_KEYBOARD_DISABLED);
        checkComp(GUID_COMPARTMENT_EMPTYCONTEXT);
        cm->Release();
        if (disabled) return true;
    }

    // 2. Read-only dynamic flag
    TF_STATUS st{};
    if (SUCCEEDED(pic->GetStatus(&st))) {
        if ((st.dwDynamicFlags & TS_SD_READONLY) != 0) {
            return true;
        }
    }

    // 3. Classic Win32 Edit/RichEdit password field check
    GUITHREADINFO gti{};
    gti.cbSize = sizeof(gti);
    if (GetGUIThreadInfo(GetCurrentThreadId(), &gti) && gti.hwndFocus) {
        wchar_t cls[64]{};
        if (GetClassNameW(gti.hwndFocus, cls, 64) > 0) {
            if (_wcsicmp(cls, L"Edit") == 0 || wcsstr(cls, L"RICHEDIT") != nullptr || wcsstr(cls, L"RichEdit") != nullptr) {
                if (SendMessageW(gti.hwndFocus, EM_GETPASSWORDCHAR, 0, 0) != 0) {
                    return true;
                }
            }
        }
    }
    return false;
}

void LiteImeTextService::SetCompartmentDword(REFGUID guid, DWORD value) {
    if (!threadMgr_ || clientId_ == TF_CLIENTID_NULL) return;
    ITfCompartmentMgr* cm = nullptr;
    if (SUCCEEDED(threadMgr_->QueryInterface(IID_ITfCompartmentMgr, reinterpret_cast<void**>(&cm))) && cm) {
        ITfCompartment* comp = nullptr;
        if (SUCCEEDED(cm->GetCompartment(guid, &comp)) && comp) {
            VARIANT var;
            VariantInit(&var);
            var.vt = VT_I4;
            var.lVal = static_cast<LONG>(value);
            comp->SetValue(clientId_, &var);
            comp->Release();
        }
        cm->Release();
    }
}

void LiteImeTextService::ToggleModeFromLangBar() {
    RefreshUIHostMode(focusContext_);
    IpcResponse resp;
    if (ipc_.SendToggleMode(resp)) {
        if (!resp.mode.empty()) cachedMode_ = resp.mode;
        SyncModeCompartments(cachedMode_);
        if (focusContext_ && (!resp.commit.empty() || composition_ != nullptr)) {
            RequestApplyResponse(focusContext_, resp);
        }
        UpdateCandidateUI(resp);
    }
}

void LiteImeTextService::ChangeCandidatePage(int delta) {
    if (delta == 0) return;
    int step = (delta > 0) ? -3 : -2; // existing HandleInProcPopupAction action codes for next/prev page
    int n = (delta > 0) ? delta : -delta;
    for (int i = 0; i < n; ++i) {
        HandleInProcPopupAction(step);
    }
}

void LiteImeTextService::SyncModeCompartments(const std::string& mode) {
    if (mode == "en") {
        SetCompartmentDword(GUID_COMPARTMENT_KEYBOARD_INPUTMODE_CONVERSION, TF_CONVERSIONMODE_ALPHANUMERIC);
        if (langBarBtn_) langBarBtn_->UpdateMode(true);
    } else if (mode == "zh") {
        SetCompartmentDword(GUID_COMPARTMENT_KEYBOARD_INPUTMODE_CONVERSION, TF_CONVERSIONMODE_NATIVE | TF_CONVERSIONMODE_SYMBOL);
        if (langBarBtn_) langBarBtn_->UpdateMode(false);
    }
}

IpcRect LiteImeTextService::FallbackGuiCaretRect() {
    IpcRect r;
    GUITHREADINFO gti{};
    gti.cbSize = sizeof(gti);
    if (GetGUIThreadInfo(GetCurrentThreadId(), &gti) && gti.hwndCaret) {
        POINT tl{gti.rcCaret.left, gti.rcCaret.top};
        POINT br{gti.rcCaret.right, gti.rcCaret.bottom};
        ClientToScreen(gti.hwndCaret, &tl);
        ClientToScreen(gti.hwndCaret, &br);
        r.x = tl.x;
        r.y = tl.y;
        r.w = std::max<int>(2, br.x - tl.x);
        r.h = std::max<int>(18, br.y - tl.y);
        r.dpi = MonitorDpiAt(tl.x, tl.y);
        r.valid = true;
    }
    return r;
}

std::string LiteImeTextService::CurrentProcessName() {
    char path[MAX_PATH]{};
    DWORD n = GetModuleFileNameA(nullptr, path, MAX_PATH);
    if (n == 0) return "";
    std::string full(path, n);
    size_t pos = full.find_last_of("\\/");
    return (pos == std::string::npos) ? full : full.substr(pos + 1);
}

uint32_t LiteImeTextService::CurrentModifiers() {
    uint32_t mods = 0;
    if ((GetKeyState(VK_SHIFT) & 0x8000) != 0) mods |= kModShift;
    if ((GetKeyState(VK_CONTROL) & 0x8000) != 0) mods |= kModCtrl;
    if ((GetKeyState(VK_MENU) & 0x8000) != 0) mods |= kModAlt;
    if (((GetKeyState(VK_LWIN) | GetKeyState(VK_RWIN)) & 0x8000) != 0) mods |= kModWin;
    return mods;
}

char LiteImeTextService::TranslateKeyToAscii(WPARAM vk, LPARAM lParam) {
    BYTE kbState[256]{};
    if (GetKeyboardState(kbState)) {
        kbState[VK_CONTROL] = 0;
        kbState[VK_LCONTROL] = 0;
        kbState[VK_RCONTROL] = 0;
        kbState[VK_MENU] = 0;
        wchar_t buf[4]{};
        UINT scan = (static_cast<UINT>(lParam) >> 16) & 0xFF;
        // Flag 0x04 (Win10 1607+): do not modify keyboard dead-key state
        int ret = ToUnicode(static_cast<UINT>(vk), scan, kbState, buf, 4, 0x04);
        if (ret == 1 && buf[0] >= 32 && buf[0] < 127) {
            return static_cast<char>(buf[0]);
        }
    }
    bool shift = (GetKeyState(VK_SHIFT) & 0x8000) != 0;
    bool caps = (GetKeyState(VK_CAPITAL) & 0x0001) != 0;
    if (vk >= 'A' && vk <= 'Z') {
        return (shift ^ caps) ? static_cast<char>(vk) : static_cast<char>('a' + (vk - 'A'));
    }
    if (!shift && vk >= '0' && vk <= '9') {
        return static_cast<char>(vk);
    }
    return 0;
}
