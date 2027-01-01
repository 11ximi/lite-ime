#pragma once
#include <windows.h>
#include <msctf.h>
#include <string>
#include "tsf_compat.h"
#include "ipc_client.h"
#include "inproc_popup.h"

extern HINSTANCE g_hInst;
extern LONG g_dllRefCount;

class LiteImeLangBarButton;
class LiteImeCandidateList;
class OpenCloseCompartmentSink;

class LiteImeTextService final :
    public ITfTextInputProcessorEx,
    public ITfThreadMgrEventSink,
    public ITfThreadFocusSink,
    public ITfTextEditSink,
    public ITfTextLayoutSink,
    public ITfKeyEventSink,
    public ITfCompositionSink,
    public ITfActiveLanguageProfileNotifySink,
    public ITfDisplayAttributeProvider {
public:
    LiteImeTextService();
    ~LiteImeTextService();

    // IUnknown
    STDMETHODIMP QueryInterface(REFIID riid, void** ppvObj) override;
    STDMETHODIMP_(ULONG) AddRef() override;
    STDMETHODIMP_(ULONG) Release() override;

    // ITfTextInputProcessor
    STDMETHODIMP Activate(ITfThreadMgr* ptim, TfClientId tid) override;
    STDMETHODIMP Deactivate() override;

    // ITfTextInputProcessorEx
    STDMETHODIMP ActivateEx(ITfThreadMgr* ptim, TfClientId tid, DWORD dwFlags) override;

    // ITfThreadMgrEventSink
    STDMETHODIMP OnInitDocumentMgr(ITfDocumentMgr* pdim) override;
    STDMETHODIMP OnUninitDocumentMgr(ITfDocumentMgr* pdim) override;
    STDMETHODIMP OnSetFocus(ITfDocumentMgr* pdimFocus, ITfDocumentMgr* pdimPrevFocus) override;
    STDMETHODIMP OnPushContext(ITfContext* pic) override;
    STDMETHODIMP OnPopContext(ITfContext* pic) override;

    // ITfThreadFocusSink
    STDMETHODIMP OnSetThreadFocus() override;
    STDMETHODIMP OnKillThreadFocus() override;

    // ITfTextEditSink
    STDMETHODIMP OnEndEdit(ITfContext* pic, TfEditCookie ecReadOnly, ITfEditRecord* pEditRecord) override;

    // ITfTextLayoutSink
    STDMETHODIMP OnLayoutChange(ITfContext* pic, TfLayoutCode lcode, ITfContextView* pView) override;

    // ITfKeyEventSink
    STDMETHODIMP OnSetFocus(BOOL fForeground) override;
    STDMETHODIMP OnTestKeyDown(ITfContext* pic, WPARAM wParam, LPARAM lParam, BOOL* pfEaten) override;
    STDMETHODIMP OnTestKeyUp(ITfContext* pic, WPARAM wParam, LPARAM lParam, BOOL* pfEaten) override;
    STDMETHODIMP OnKeyDown(ITfContext* pic, WPARAM wParam, LPARAM lParam, BOOL* pfEaten) override;
    STDMETHODIMP OnKeyUp(ITfContext* pic, WPARAM wParam, LPARAM lParam, BOOL* pfEaten) override;
    STDMETHODIMP OnPreservedKey(ITfContext* pic, REFGUID rguid, BOOL* pfEaten) override;

    // ITfCompositionSink
    STDMETHODIMP OnCompositionTerminated(TfEditCookie ecWrite, ITfComposition* pComposition) override;

    // ITfActiveLanguageProfileNotifySink
    STDMETHODIMP OnActivated(REFCLSID clsid, REFGUID guidProfile, BOOL fActivated) override;

    // ITfDisplayAttributeProvider
    STDMETHODIMP EnumDisplayAttributeInfo(IEnumTfDisplayAttributeInfo** ppEnum) override;
    STDMETHODIMP GetDisplayAttributeInfo(REFGUID guidInfo, ITfDisplayAttributeInfo** ppInfo) override;

    // Internal callbacks
    ITfThreadMgr* ThreadMgr() const { return threadMgr_; }
    void DoApplyResponse(TfEditCookie ec, ITfContext* pic, const std::wstring& commitText, const std::wstring& preeditText);
    void DoQueryCaretRect(TfEditCookie ec, ITfContext* pic);
    void HandleAsyncCommitNotify();
    void ToggleModeFromLangBar();
    void ChangeCandidatePage(int delta);
    void PostPopupAction(int action);
    void AbortCompositionFromUIElement();
    void HandleOpenCloseCompartmentChanged();

private:
    bool InitMessageWindow();
    void DestroyMessageWindow();
    void AdviseContextSinks(ITfContext* pic);
    void UnadviseContextSinks();
    void InitCompartmentSink();
    void UninitCompartmentSink();
    bool IsKeyboardOpen() const;
    bool IsKeyboardDisabled(ITfContext* pic);
    void SetCompartmentDword(REFGUID guid, DWORD value);
    void SyncModeCompartments(const std::string& mode);
    void InitDisplayAttributeAtom();
    void ApplyDisplayAttribute(TfEditCookie ec, ITfContext* pic, ITfRange* range);
    void ClearDisplayAttributes(TfEditCookie ec, ITfContext* pic, ITfRange* range);
    void EndCompositionSafe(TfEditCookie ec, ITfContext* pic, bool clearText);
    int MonitorDpiAt(int x, int y);
    IpcRect FallbackGuiCaretRect();
    std::string CurrentProcessName();
    uint32_t CurrentModifiers();
    char TranslateKeyToAscii(WPARAM vk, LPARAM lParam);
    void ProcessKeyDown(ITfContext* pic, WPARAM wParam, LPARAM lParam, BOOL* pfEaten);
    void RequestApplyResponse(ITfContext* pic, const IpcResponse& resp);

    void RefreshUIHostMode(ITfContext* pic);
    void UpdateCandidateUI(const IpcResponse& resp);
    void EndCandidateUI();
    void ScheduleInProcPopupSync(const IpcResponse& resp);
    void ScheduleInProcPopupCaret();
    void ScheduleInProcPopupHide();
    void FlushPendingInProcPopup();
    void HandleInProcPopupAction(int action);

    static LRESULT CALLBACK MsgWndProc(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp);

    LONG refCount_ = 1;
    ITfThreadMgr* threadMgr_ = nullptr;
    TfClientId clientId_ = TF_CLIENTID_NULL;
    DWORD activateFlags_ = 0;

    DWORD threadMgrSinkCookie_ = TF_INVALID_COOKIE;
    DWORD threadFocusSinkCookie_ = TF_INVALID_COOKIE;
    DWORD activeProfileSinkCookie_ = TF_INVALID_COOKIE;
    DWORD textEditSinkCookie_ = TF_INVALID_COOKIE;
    DWORD layoutSinkCookie_ = TF_INVALID_COOKIE;

    ITfContext* contextSinkCtx_ = nullptr;
    ITfContext* focusContext_ = nullptr;
    ITfComposition* composition_ = nullptr;

    LiteImeLangBarButton* langBarBtn_ = nullptr;
    LiteImeCandidateList* candidateList_ = nullptr;
    OpenCloseCompartmentSink* openCloseSink_ = nullptr;

    HWND msgHwnd_ = nullptr;
    UINT wmCommitNotify_ = 0;
    UINT wmRefreshFocus_ = 0;
    TfGuidAtom displayAttrAtom_ = TF_INVALID_GUIDATOM;

    // Keystroke deduplication (mirrors WeaselTSF/KeyEventSink.cpp, hardened with VK check)
    bool testKeyDownPending_ = false;
    WPARAM pendingTestVk_ = 0;
    ULONGLONG testKeyDownTick_ = 0;
    LONG pendingTestMessageTime_ = 0;
    LPARAM pendingTestFlags_ = 0;
    bool inOwnEditSession_ = false;
    bool shiftTapCandidate_ = false;
    ULONGLONG shiftDownTick_ = 0;

    IpcClient ipc_;
    std::string appName_;
    std::string cachedMode_ = "zh";
    bool hasLastCaret_ = false;
    int lastCaretX_ = 0;
    int lastCaretY_ = 0;
    int lastCaretH_ = 0;
    IpcRect lastCaretRect_;

    // In-process isolated-thread overlay popup for Immersive / high-ZBID hosts
    InProcCandidatePopup inprocPopup_;
    bool useInProcUI_ = false;
    DWORD hostBand_ = 1;
    bool pendingPopupUpdate_ = false;
    bool pendingPopupHide_ = false;
    bool pendingPopupCaretOnly_ = false;
    bool popupMsgQueued_ = false;
    IpcResponse pendingPopupResp_;
};
