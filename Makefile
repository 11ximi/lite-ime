.PHONY: check fmt hooks race model build build-windows build-tsf installer package-win build-e2e build-windows-e2e icon test vet bench gate gate-dev gate-update gate-learning rank-dev explain hard-eval hard-eval-v5 add-abbrev-model cli train train-v6 gate-v6 train-v8 gate-v8 gate-v10 clean

GO := CGO_ENABLED=0 go
VERSION ?= 0.3.18
MODEL ?= data/lite-ime-v10.lm
BASELINE ?= benchmarks/baseline.json
DEPLOY_DIR ?= /mnt/d/YiXiMi
MINGW_CXX64 ?= $(shell command -v x86_64-w64-mingw32-clang++ || echo $(HOME)/.local/opt/llvm-mingw/bin/x86_64-w64-mingw32-clang++)
MINGW_CXX32 ?= $(shell command -v i686-w64-mingw32-clang++ || echo $(HOME)/.local/opt/llvm-mingw/bin/i686-w64-mingw32-clang++)
MINGW_RC64 ?= $(shell command -v x86_64-w64-mingw32-windres || echo $(HOME)/.local/opt/llvm-mingw/bin/x86_64-w64-mingw32-windres)
MINGW_RC32 ?= $(shell command -v i686-w64-mingw32-windres || echo $(HOME)/.local/opt/llvm-mingw/bin/i686-w64-mingw32-windres)
TSF_SRCS := tsf/dllmain.cpp tsf/tsf_tip.cpp tsf/ipc_client.cpp tsf/inproc_popup.cpp tsf/candidate_list.cpp
TSF_FLAGS := -std=c++17 -O2 -s -shared -static -DUNICODE -D_UNICODE -DWIN32_LEAN_AND_MEAN -Wall -Wextra -Wno-unused-parameter
TSF_LIBS := -lole32 -loleaut32 -luuid -ladvapi32 -luser32 -lgdi32

model:
	go run ./tools/ci fetch-model

fmt:
	./tools/gofmt -w .

hooks:
	git config --local core.hooksPath .githooks

race:
	CGO_ENABLED=1 go test -race -count=1 ./...

check:
	./tools/gofmt --check .
	go run ./tools/ci version
	go run ./tools/ci notes >/dev/null
	go mod verify
	go vet ./...
	go tool mygo vet .
	CGO_ENABLED=0 go test -count=1 ./...
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags mygo_nowebview ./...
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./...

icon:
	$(GO) run ./scripts/gen-icon

build:
	@mkdir -p bin
	$(GO) build -o bin/train ./cmd/train
	$(GO) build -o bin/eval ./cmd/eval
	$(GO) build -o bin/bench-std ./cmd/bench-std
	$(GO) build -o bin/gate ./cmd/gate
	$(GO) build -o bin/ime-cli ./cmd/ime-cli
	$(GO) build -tags mygo_nowebview -o bin/lite-ime ./cmd/lite-ime

build-tsf: icon
	@mkdir -p dist/windows-amd64
	$(MINGW_RC64) tsf/resource.rc -O coff -o dist/windows-amd64/tsf_res64.o
	$(MINGW_RC32) tsf/resource.rc -O coff -o dist/windows-amd64/tsf_res32.o
	$(MINGW_CXX64) $(TSF_FLAGS) $(TSF_SRCS) dist/windows-amd64/tsf_res64.o tsf/LiteImeTSF.def -o dist/windows-amd64/LiteImeTSF64.dll $(TSF_LIBS)
	$(MINGW_CXX32) $(TSF_FLAGS) $(TSF_SRCS) dist/windows-amd64/tsf_res32.o tsf/LiteImeTSF.def -o dist/windows-amd64/LiteImeTSF32.dll $(TSF_LIBS)
	rm -f dist/windows-amd64/tsf_res64.o dist/windows-amd64/tsf_res32.o
	cp -f tsf/scripts/register-tsf.ps1 tsf/scripts/unregister-tsf.ps1 dist/windows-amd64/

build-windows:
	go run ./tools/ci build windows/amd64

installer:
	go run ./tools/ci installer dist/windows-amd64 amd64

package-win: build-windows

build-e2e:
	@mkdir -p dist/e2e
	$(GO) build -tags "e2e,e2e_headless,mygo_nowebview" -o dist/e2e/lite-ime-e2e ./cmd/lite-ime

build-windows-e2e:
	@mkdir -p dist/windows-amd64-e2e
	GOOS=windows GOARCH=amd64 $(GO) build -tags "e2e,mygo_nowebview" -ldflags="-H=windowsgui" -o dist/windows-amd64-e2e/LiteIME-e2e.exe ./cmd/lite-ime
	@if [ -f "$(MODEL)" ]; then cp -f "$(MODEL)" dist/windows-amd64-e2e/lite-ime-v10.lm; fi

test:
	$(GO) test -v ./...

vet:
	$(GO) vet ./...
	GOOS=windows GOARCH=amd64 $(GO) vet -tags mygo_nowebview ./...
	go tool mygo vet .

bench:
	$(GO) test -bench=. -benchmem ./internal/engine

# Replay explicit learning with synthetic dictionaries. Set LEARN_P95 on a stable runner.
LEARN_P95 ?= 0
gate-learning:
	$(GO) run ./cmd/learn-eval -model $(MODEL) -max-p95 $(LEARN_P95)

rank-dev:
	$(GO) run ./cmd/rank-eval -model $(MODEL) -extended

# Diagnostic hard/everyday snapshot (testdata/hard); not used for tuning.
hard-eval:
	$(GO) run ./cmd/hard-eval -model $(MODEL) -examples 5

hard-eval-v5:
	$(GO) run ./cmd/hard-eval -model data/lite-ime-v5.lm -examples 5

explain:
	$(GO) run ./cmd/explain -model $(MODEL) $(INPUT)

gate: build
	./bin/gate -model $(MODEL) -baseline $(BASELINE)

gate-dev: build
	./bin/gate -model $(MODEL) -dev-only

gate-update: build
	./bin/gate -model $(MODEL) -dev -update-baseline $(BASELINE)

cli: build
	./bin/ime-cli -model $(MODEL)

# Rebuilds the original v5 baseline into the separate v5 path.
train: build
	./bin/train -raw data/raw -model-ver v5 -out data/lite-ime-v5.lm

# Reproduces the v6 release candidate into a new path. It never overwrites
# an existing model, installed file or the v5 baseline.
V6_DIR ?= data/v6-build
V6_MODEL ?= $(V6_DIR)/v6.lm
V6_SCALE ?= 0.625
V6_MAX_NGRAMS ?= 3200000
train-v6:
	@mkdir -p "$(V6_DIR)"
	@test ! -e "$(V6_MODEL)" || { echo "Choose a new V6_MODEL output path"; exit 1; }
	@test ! -e "$(V6_DIR)/base.lm" || { echo "Use a fresh V6_DIR for a new training run"; exit 1; }
	GOMEMLIMIT=7GiB $(GO) run ./cmd/train -model-ver v6 -workers 10 -lexicon-prior -max-bigrams $(V6_MAX_NGRAMS) -max-trigrams $(V6_MAX_NGRAMS) -out "$(V6_DIR)/base.lm"
	$(GO) run ./cmd/train-rank -model "$(V6_DIR)/base.lm" -exclude start -scale $(V6_SCALE) -out "$(V6_MODEL)"

gate-v6:
	LITE_IME_TEST_MODEL="$(abspath $(V6_MODEL))" $(GO) test -count=1 ./internal/engine ./internal/ipc
	$(GO) run ./cmd/gate -model "$(V6_MODEL)" -dev -baseline $(BASELINE)

V8_DIR ?= data/v8-build
V8_MODEL ?= $(V8_DIR)/v8.lm
V8_SCALE ?= 0.625
train-v8:
	@mkdir -p "$(V8_DIR)"
	@test ! -e "$(V8_MODEL)" || { echo "Choose a new V8_MODEL output path"; exit 1; }
	@test ! -e "$(V8_DIR)/base.lm" || { echo "Use a fresh V8_DIR for a new training run"; exit 1; }
	GOMEMLIMIT=7GiB $(GO) run ./cmd/train -model-ver v8 -workers 10 -lexicon-prior -max-vocab 200000 -max-bigrams 3200000 -max-trigrams 3200000 -add-diming 60000 -out "$(V8_DIR)/base.lm"
	$(GO) run ./cmd/train-rank -model "$(V8_DIR)/base.lm" -exclude start -scale $(V8_SCALE) -out "$(V8_MODEL)"

gate-v8:
	LITE_IME_TEST_MODEL="$(abspath $(V8_MODEL))" $(GO) test -count=1 ./internal/engine ./internal/ipc
	$(GO) run ./cmd/gate -model "$(V8_MODEL)" -dev -baseline $(BASELINE)

add-abbrev-model:
	@test ! -e data/lite-ime-v10.lm || { echo "Choose a new output path"; exit 1; }
	$(GO) run ./cmd/add-abbrev -model data/lite-ime-v8.lm -out data/lite-ime-v10.lm

gate-v10:
	LITE_IME_TEST_MODEL="$(abspath data/lite-ime-v10.lm)" $(GO) test -count=1 ./internal/engine ./internal/ipc
	$(GO) run ./cmd/gate -model data/lite-ime-v10.lm -dev -baseline $(BASELINE)

clean:
	rm -rf bin/ dist/e2e/
