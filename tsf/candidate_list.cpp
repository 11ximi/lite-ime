#include "candidate_list.h"
#include "tsf_tip.h"
#include "guid.h"

LiteImeCandidateList::LiteImeCandidateList(LiteImeTextService* svc) : svc_(svc) {
    if (svc_) svc_->AddRef();
}

LiteImeCandidateList::~LiteImeCandidateList() {
    DetachService();
}

void LiteImeCandidateList::DetachService() {
    if (svc_) {
        svc_->Release();
        svc_ = nullptr;
    }
}

void LiteImeCandidateList::BeginUI(ITfThreadMgr* threadMgr) {
    if (started_ || !threadMgr) return;
    ITfUIElementMgr* uiMgr = nullptr;
    if (SUCCEEDED(threadMgr->QueryInterface(IID_ITfUIElementMgr, reinterpret_cast<void**>(&uiMgr))) && uiMgr) {
        bShow_ = TRUE;
        uiid_ = TF_INVALID_UIELEMENTID;
        if (SUCCEEDED(uiMgr->BeginUIElement(static_cast<ITfUIElement*>(this), &bShow_, &uiid_))) {
            started_ = true;
            shown_ = TRUE;
        }
        uiMgr->Release();
    }
}

void LiteImeCandidateList::UpdateUI(ITfThreadMgr* threadMgr, const IpcResponse& resp) {
    if (!resp.all_candidates.empty()) {
        allCandidates_ = resp.all_candidates;
    } else {
        allCandidates_ = resp.candidates;
    }
    pageSize_ = (resp.page_size > 0) ? static_cast<UINT>(resp.page_size) : 5;
    if (pageSize_ == 0) pageSize_ = 5;
    currentPage_ = (resp.page >= 0) ? static_cast<UINT>(resp.page) : 0;
    UINT pageBase = currentPage_ * pageSize_;
    UINT hl = (resp.highlight >= 0) ? static_cast<UINT>(resp.highlight) : 0;
    selectedIndex_ = pageBase + hl;
    if (!allCandidates_.empty() && selectedIndex_ >= allCandidates_.size()) {
        selectedIndex_ = allCandidates_.empty() ? 0 : static_cast<UINT>(allCandidates_.size() - 1);
    }
    if (!started_) {
        BeginUI(threadMgr);
    }
    if (started_ && threadMgr && uiid_ != TF_INVALID_UIELEMENTID) {
        ITfUIElementMgr* uiMgr = nullptr;
        if (SUCCEEDED(threadMgr->QueryInterface(IID_ITfUIElementMgr, reinterpret_cast<void**>(&uiMgr))) && uiMgr) {
            uiMgr->UpdateUIElement(uiid_);
            uiMgr->Release();
        }
    }
}

void LiteImeCandidateList::EndUI(ITfThreadMgr* threadMgr) {
    if (started_ && threadMgr && uiid_ != TF_INVALID_UIELEMENTID) {
        ITfUIElementMgr* uiMgr = nullptr;
        if (SUCCEEDED(threadMgr->QueryInterface(IID_ITfUIElementMgr, reinterpret_cast<void**>(&uiMgr))) && uiMgr) {
            uiMgr->EndUIElement(uiid_);
            uiMgr->Release();
        }
    }
    started_ = false;
    shown_ = FALSE;
    bShow_ = TRUE;
    uiid_ = TF_INVALID_UIELEMENTID;
    allCandidates_.clear();
    pageSize_ = 5;
    currentPage_ = 0;
    selectedIndex_ = 0;
}

STDMETHODIMP LiteImeCandidateList::QueryInterface(REFIID riid, void** ppvObj) {
    if (!ppvObj) return E_INVALIDARG;
    *ppvObj = nullptr;
    if (IsEqualIID(riid, IID_IUnknown) ||
        IsEqualIID(riid, IID_ITfUIElement) ||
        IsEqualIID(riid, IID_ITfCandidateListUIElement) ||
        IsEqualIID(riid, IID_ITfCandidateListUIElementBehavior)) {
        *ppvObj = static_cast<ITfCandidateListUIElementBehavior*>(this);
    } else if (IsEqualIID(riid, IID_ITfIntegratableCandidateListUIElement)) {
        *ppvObj = static_cast<ITfIntegratableCandidateListUIElement*>(this);
    } else {
        return E_NOINTERFACE;
    }
    AddRef();
    return S_OK;
}

STDMETHODIMP_(ULONG) LiteImeCandidateList::AddRef() {
    return InterlockedIncrement(&refCount_);
}

STDMETHODIMP_(ULONG) LiteImeCandidateList::Release() {
    LONG r = InterlockedDecrement(&refCount_);
    if (r == 0) delete this;
    return r;
}

STDMETHODIMP LiteImeCandidateList::GetDescription(BSTR* pbstrDescription) {
    if (!pbstrDescription) return E_INVALIDARG;
    *pbstrDescription = SysAllocString(L"Lite IME Candidate List");
    return *pbstrDescription ? S_OK : E_OUTOFMEMORY;
}

STDMETHODIMP LiteImeCandidateList::GetGUID(GUID* pguid) {
    if (!pguid) return E_INVALIDARG;
    *pguid = GUID_LiteImeCandidateListUIElement;
    return S_OK;
}

STDMETHODIMP LiteImeCandidateList::Show(BOOL bShow) {
    shown_ = bShow;
    return S_OK;
}

STDMETHODIMP LiteImeCandidateList::IsShown(BOOL* pbShow) {
    if (!pbShow) return E_INVALIDARG;
    *pbShow = shown_;
    return S_OK;
}

STDMETHODIMP LiteImeCandidateList::GetUpdatedFlags(DWORD* pdwFlags) {
    if (!pdwFlags) return E_INVALIDARG;
    *pdwFlags = TF_CLUIE_DOCUMENTMGR | TF_CLUIE_COUNT | TF_CLUIE_SELECTION |
                TF_CLUIE_STRING | TF_CLUIE_PAGEINDEX | TF_CLUIE_CURRENTPAGE;
    return S_OK;
}

STDMETHODIMP LiteImeCandidateList::GetDocumentMgr(ITfDocumentMgr** ppdim) {
    if (!ppdim) return E_INVALIDARG;
    *ppdim = nullptr;
    if (!svc_ || !svc_->ThreadMgr()) return E_FAIL;
    if (FAILED(svc_->ThreadMgr()->GetFocus(ppdim)) || !*ppdim) {
        return E_FAIL;
    }
    return S_OK;
}

STDMETHODIMP LiteImeCandidateList::GetCount(UINT* puCount) {
    if (!puCount) return E_INVALIDARG;
    *puCount = static_cast<UINT>(allCandidates_.size());
    return S_OK;
}

STDMETHODIMP LiteImeCandidateList::GetSelection(UINT* puIndex) {
    if (!puIndex) return E_INVALIDARG;
    *puIndex = selectedIndex_;
    return S_OK;
}

STDMETHODIMP LiteImeCandidateList::GetString(UINT uIndex, BSTR* pstr) {
    if (!pstr) return E_INVALIDARG;
    *pstr = nullptr;
    if (uIndex >= allCandidates_.size()) return E_INVALIDARG;
    const auto& s = allCandidates_[uIndex];
    *pstr = SysAllocStringLen(s.c_str(), static_cast<UINT>(s.size()));
    return *pstr ? S_OK : E_OUTOFMEMORY;
}

STDMETHODIMP LiteImeCandidateList::GetPageIndex(UINT* pIndex, UINT uSize, UINT* puPageCnt) {
    if (!puPageCnt) return E_INVALIDARG;
    UINT pageSize = (pageSize_ > 0) ? pageSize_ : 5;
    UINT pages = allCandidates_.empty() ? 0 : static_cast<UINT>((allCandidates_.size() + pageSize - 1) / pageSize);
    *puPageCnt = pages;
    if (!pIndex) return S_OK;
    if (uSize < pages) return E_INVALIDARG;
    for (UINT i = 0; i < pages; ++i) {
        pIndex[i] = i * pageSize;
    }
    return S_OK;
}

STDMETHODIMP LiteImeCandidateList::SetPageIndex(UINT* pIndex, UINT uPageCnt) {
    if (!pIndex || uPageCnt == 0) return E_INVALIDARG;
    UINT pageSize = (pageSize_ > 0) ? pageSize_ : 5;
    UINT targetPage = pIndex[0] / pageSize;
    UINT pageCount = allCandidates_.empty() ? 0 : static_cast<UINT>((allCandidates_.size() + pageSize - 1) / pageSize);
    if (pageCount > 0 && targetPage >= pageCount) targetPage = pageCount - 1;
    if (targetPage != currentPage_ && svc_) {
        svc_->ChangeCandidatePage(static_cast<int>(targetPage) - static_cast<int>(currentPage_));
    }
    return S_OK;
}

STDMETHODIMP LiteImeCandidateList::GetCurrentPage(UINT* puPage) {
    if (!puPage) return E_INVALIDARG;
    *puPage = currentPage_;
    return S_OK;
}

STDMETHODIMP LiteImeCandidateList::SetSelection(UINT nIndex) {
    if (nIndex < allCandidates_.size()) {
        selectedIndex_ = nIndex;
    }
    return S_OK;
}

STDMETHODIMP LiteImeCandidateList::Finalize() {
    if (svc_) {
        UINT pageSize = (pageSize_ > 0) ? pageSize_ : 5;
        UINT base = currentPage_ * pageSize;
        if (selectedIndex_ >= base && selectedIndex_ < base + pageSize) {
            svc_->PostPopupAction(static_cast<int>(selectedIndex_ - base));
        }
    }
    return S_OK;
}

STDMETHODIMP LiteImeCandidateList::Abort() {
    if (svc_) {
        svc_->AbortCompositionFromUIElement();
    }
    return S_OK;
}

STDMETHODIMP LiteImeCandidateList::SetIntegrationStyle(GUID /*guidIntegrationStyle*/) {
    return S_OK;
}

STDMETHODIMP LiteImeCandidateList::GetSelectionStyle(
    TfIntegratableCandidateListSelectionStyle* ptfSelectionStyle) {
    if (!ptfSelectionStyle) return E_INVALIDARG;
    *ptfSelectionStyle = selStyle_;
    return S_OK;
}

STDMETHODIMP LiteImeCandidateList::OnKeyDown(WPARAM /*wParam*/, LPARAM /*lParam*/, BOOL* pfEaten) {
    if (!pfEaten) return E_INVALIDARG;
    // Do not swallow keys we did not handle; let the host/TSF key event path process them.
    *pfEaten = FALSE;
    return S_OK;
}

STDMETHODIMP LiteImeCandidateList::ShowCandidateNumbers(BOOL* pfShow) {
    if (!pfShow) return E_INVALIDARG;
    *pfShow = TRUE;
    return S_OK;
}

STDMETHODIMP LiteImeCandidateList::FinalizeExactCompositionString() {
    return E_NOTIMPL;
}
