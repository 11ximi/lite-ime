#pragma once
#include <windows.h>
#include <msctf.h>
#include <vector>
#include <string>
#include "tsf_compat.h"
#include "ipc_client.h"

class LiteImeTextService;

// Standard TSF UIElement Candidate List (mirrors Rime Weasel's CCandidateList).
// Negotiates UI ownership with TSF hosts via ITfUIElementMgr::BeginUIElement / UpdateUIElement / EndUIElement:
// - If a UI-less host (fullscreen game, custom UWP/XAML UIElementSink) sets *pbShow = FALSE,
//   it reads candidates directly via ITfCandidateListUIElement while Lite IME suppresses its own popup.
// - Otherwise (*pbShow == TRUE), Lite IME renders candidates normally.
class LiteImeCandidateList final :
    public ITfCandidateListUIElementBehavior,
    public ITfIntegratableCandidateListUIElement {
public:
    explicit LiteImeCandidateList(LiteImeTextService* svc);
    ~LiteImeCandidateList();

    void DetachService();

    // Lifecycle driven by LiteImeTextService
    void BeginUI(ITfThreadMgr* threadMgr);
    void UpdateUI(ITfThreadMgr* threadMgr, const IpcResponse& resp);
    void EndUI(ITfThreadMgr* threadMgr);

    bool IsStarted() const { return started_; }
    bool ShouldShowOwnUI() const { return bShow_ != FALSE; }

    // IUnknown
    STDMETHODIMP QueryInterface(REFIID riid, void** ppvObj) override;
    STDMETHODIMP_(ULONG) AddRef() override;
    STDMETHODIMP_(ULONG) Release() override;

    // ITfUIElement
    STDMETHODIMP GetDescription(BSTR* pbstrDescription) override;
    STDMETHODIMP GetGUID(GUID* pguid) override;
    STDMETHODIMP Show(BOOL bShow) override;
    STDMETHODIMP IsShown(BOOL* pbShow) override;

    // ITfCandidateListUIElement
    STDMETHODIMP GetUpdatedFlags(DWORD* pdwFlags) override;
    STDMETHODIMP GetDocumentMgr(ITfDocumentMgr** ppdim) override;
    STDMETHODIMP GetCount(UINT* puCount) override;
    STDMETHODIMP GetSelection(UINT* puIndex) override;
    STDMETHODIMP GetString(UINT uIndex, BSTR* pstr) override;
    STDMETHODIMP GetPageIndex(UINT* pIndex, UINT uSize, UINT* puPageCnt) override;
    STDMETHODIMP SetPageIndex(UINT* pIndex, UINT uPageCnt) override;
    STDMETHODIMP GetCurrentPage(UINT* puPage) override;

    // ITfCandidateListUIElementBehavior
    STDMETHODIMP SetSelection(UINT nIndex) override;
    STDMETHODIMP Finalize() override;
    STDMETHODIMP Abort() override;

    // ITfIntegratableCandidateListUIElement
    STDMETHODIMP SetIntegrationStyle(GUID guidIntegrationStyle) override;
    STDMETHODIMP GetSelectionStyle(TfIntegratableCandidateListSelectionStyle* ptfSelectionStyle) override;
    STDMETHODIMP OnKeyDown(WPARAM wParam, LPARAM lParam, BOOL* pfEaten) override;
    STDMETHODIMP ShowCandidateNumbers(BOOL* pfShow) override;
    STDMETHODIMP FinalizeExactCompositionString() override;

private:
    LONG refCount_ = 1;
    LiteImeTextService* svc_ = nullptr;
    DWORD uiid_ = TF_INVALID_UIELEMENTID;
    BOOL bShow_ = TRUE;
    BOOL shown_ = FALSE;
    bool started_ = false;
    std::vector<std::wstring> allCandidates_;
    UINT pageSize_ = 5;
    UINT currentPage_ = 0;
    UINT selectedIndex_ = 0;
    TfIntegratableCandidateListSelectionStyle selStyle_ = STYLE_ACTIVE_SELECTION;
};
