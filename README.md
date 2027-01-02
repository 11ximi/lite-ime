# lite-ime

极简、纯离线、零广告的 Go 语言中文拼音输入法核心引擎与统计 N-gram 语言模型训练管线（`CGO_ENABLED=0`，零外部依赖）。

> **技术说明**：本项目当前使用的是**纯统计 3-gram 语言模型**（Modified Kneser-Ney 风格三级折扣平滑 + 启发式信息增益剪枝，扁平零指针二进制 `.lm` 格式），**不包含任何神经网络 / ONNX 依赖**，专为低内存、毫秒级响应、纯本地离线桌面输入法设计。

## 核心能力

- **离线统计 3-gram 引擎**（`internal/model`, `internal/engine`）：63.44 MB 扁平二进制模型，约 35–55 ms 冷启动加载，零 Go 堆指针；短查询列表排序器不增加模型结构或运行时依赖。
- **全拼 + 简拼 + 混拼 + 翘舌简拼**：支持 `jintiantianqizhenhao`、`bzd`、`ces` / `caoz` / `zguo` / `jintiantq`、`zhg` / `shj` / `chx`，以及带隔音符歧义切分（`xian` → 先/现/线 vs `xi'an` → 西安）。
- **三大双拼方案**（`internal/shuangpin`）：小鹤双拼（`xiaohe`）、自然码（`zrm`）、微软双拼（`ms`）。
- **可配置模糊音**（`internal/pinyin/fuzzy.go`）：`z/zh`, `c/ch`, `s/sh`, `l/n`, `f/h`, `r/l`, `an/ang`, `en/eng`, `in/ing`, `ian/iang`, `uan/uang`。
- **有限跨上屏上下文**（`internal/engine/context.go`, `internal/ipc/context.go`）：同一连续输入流内保留最近两个词作为残差重排，权重 0.5、差值上限 1.5、最小翻转门槛 0.5 log10；失焦/切窗/密码框/回车/Esc/标点/模式切换/鼠标点击/删除/方向键/10 秒超时立即清空。困难集词组逐段 Top-1 77.01%→77.65%，固定 2 字 52.94%→54.01%。
- **本地用户自学习词库**（`internal/userdict`）：选词记忆、分段自造词、相邻词 Bigram 提权、60 天时间衰减、`Ctrl+K` 删错词降权、TSV 导入导出。
- **中英混输 + 智能标点**（`internal/engine/punct.go`）：无法拼读为中文的英文词首位直出（`Docker` / `VSCode` / `GitHub` / `ok` / `bug`），中文合法音节不被英文抢占（`an` / `he` / `ai` / `me`）；数字/字母后自动半角标点（`3.14`、`12:30`），成对中式引号。
- **候选翻页**：默认产出最多 45 个候选（默认每页 5 项 × 9 页，可在设置中切换每页 5/7/9 项），终端模拟器支持 `=` / `-` 翻页。

## 快速体验

```bash
# 编译全部工具（纯 Go, CGO_ENABLED=0）
make build

# 运行单元测试 + L1 Golden 回归测试
make test

# 运行性能微基准（耗时与内存分配）
make bench

# 启动实时终端打字模拟器（请先将系统输入法切至英文）
make cli
```

终端模拟器快捷键：`Space / 1-9` 选词上屏、`= / -` 翻页、`Enter` 上英文、`Ctrl+K` 删错词降权、`Tab` 切换全拼/小鹤/自然码/微软双拼、`Ctrl+F` 开关模糊音、`Esc` 清空、`Ctrl+C` 退出。

## 桌面发行、安装与自动更新

- Windows x64 安装包、便携 ZIP 与签名自动更新由 `tools/ci`（基于 `lite-kit/packaging` 与 `lite-ui/setupui`）生成，GitHub Actions 在推送 `v*` tag 后发布 Release，详见 [RELEASING.md](RELEASING.md)。
- 应用文件安装在当前用户 `%LOCALAPPDATA%\Programs\LiteIME`，卸载信息写 HKCU；MyGo 签名更新可无提权替换 exe、模型与 TSF DLL。TSF DLL 部署到 `System32`/`SysWOW64` 需要管理员权限，安装器会提权；更新后仅当 TSF DLL 内容变化时才请求一次 UAC 同步（`LiteIME.exe --sync-tsf --dir <installDir>`）。
- 本地构建：

```bash
make model                 # 获取并校验模型与门禁词典（SHA-256 固定）
make check                 # 格式、版本/CHANGELOG、vet、测试、交叉编译
make build-windows         # 生成安装包/便携包/更新归档/校验和到 dist/release
make gate                  # 精度与资源门禁
```

模型文件不进入 Git；首次发布前需按 [RELEASING.md](RELEASING.md) 将固定模型上传为 `model-v10` Release 资产，并配置 `MYGO_UPDATER_PRIVATE_KEY` Secret。

## 语音输入（可选组件）

设置 → 语音输入：点击「下载语音模型」下载离线语音组件（约 113 MB，含标点模型，SHA-256 校验后解压到 `%APPDATA%\Lite IME\voice-zipformer-ctc-small\`），下载完成后即可打开「语音输入」开关。

- **触发**：托盘菜单「开始/停止语音输入」或全局热键（**默认右 Ctrl**，按一下开始、再按一下结束并识别；可在设置里点「更改」后按下新的组合自定义，支持 `F1`~`F24`、`Ctrl+Alt+V` 这类组合；开关关闭时不注册热键）
- 单独按住右 Ctrl 约 120 毫秒即可启动，松手后继续录音，再按一次结束。浮窗显示「聆听中…」时就可以说话。若在右 Ctrl 松开前按下其他键，输入法会丢弃这次临时录音。
- **取消**：聆听中或识别中按 `Esc` 取消本次输入，不上屏也不写入剪贴板。
- **上屏与剪贴板**：识别结果走 TSF 的 `pendingCommit` → `poll_commit` 通路上屏到当前焦点应用（与鼠标选词同一条通路），密码框内自动抑制；默认只上屏到当前应用；可在「设置 → 语音输入 → 识别后同时复制到剪贴板」选择是否覆盖系统剪贴板（供 Lite Clip 等工具记录）。
- **隐私**：不保存最近一次录音，日志不记录识别正文，只记录字符数与目标窗口。
- **引擎**：常驻 helper（`voice-helper.exe`，sherpa-onnx C API）+ **Zipformer-CTC small zh INT8** 识别模型 + **ct-transformer int8** 标点模型（量化版，apache-2.0，从 `k2-fsa/sherpa-onnx` 发布获取）。按开始录音时后台预热（加载约 2.5s，与说话并行），停止后推理+标点 ~0.1s；空闲 60 秒 helper 自动退出释放 ~200MB 内存
- **精度**：AISHELL-1 dev 300 条子集 CER 对比（去标点）：自研 lite-asr 5.58% / 6.74% / 11.98% → Zipformer-CTC small **2.27% / 2.52% / 2.95%**（原始 / 1.2x / 1.35x 语速）；同为 sherpa-onnx 的 Paraformer-zh INT8 为 1.79% / 2.16% / 2.27% 但组件包 222 MB，默认选用小包
- **组件资产**：`asr-model-v4` Release 的 `lite-ime-voice-zipformer-ctc-small-punct-v1.zip`（118 MB，SHA-256 `4e38a8b848ca7aee531be6eb2cfeaa5ba02edf23824e6fc5b2bfde5c9c6502f7`），内含 `voice-helper.exe`、`sherpa-onnx-c-api.dll`、`onnxrt128.dll`（onnxruntime 1.28 改名）、`onnxruntime_providers_shared.dll`、`model.int8.onnx`、`tokens.txt`、`punct.int8.onnx`（ct-transformer 294MB fp32 量化成 int8 75.5MB）；离线环境可手动解压到 `%APPDATA%\Lite IME\voice-zipformer-ctc-small\`
- **历史**：0.3.4 用自研 lite-asr small/char（`asr-model-v1`，16.9 MB）；0.3.5 sherpa-onnx Paraformer-zh（`asr-model-v2`，222 MB）；0.3.6 Zipformer-CTC small（`asr-model-v3`，56.5 MB）；0.3.11 起常驻 helper + ct-transformer int8 标点（`asr-model-v4`，118 MB）

## 四层评测与防退化门禁

为了避免「改好一个词、退化一片词」或在评测集上过拟合，项目采用 **Train / Dev / Hold-out Eval 三分离** + **四层门禁**：

1. **L1 · Golden 底线测试**（`testdata/golden.json`，随 `make test` 运行）：高频单字防英文抢占、歧义切分、核心词、简拼/混拼、中英混输、分页，要求 **100% PASS**。
2. **L2 · 短词与混拼专项集**（`testdata/short_words.tsv`）：覆盖 1~4 字高频短词、全简混拼与纯简拼。
3. **L3 · 多领域 Hold-out 长句标准榜**（与 `gaboolic/rime-schema-compare` 同协议，**严禁用于调参**）：
   - `articles_2026_12_21` / `articles_2026_12_28`（科技文章）
   - `zhihu_2026_11_18`（知乎热榜完整回答）
   - `lccc_chat_test`（日常口语对话）
4. **L4 · 性能与体积红线**：模型大小上限、加载延迟、p50/p99 延迟与 `go test -bench`。

```bash
# 诊断性困难真实场景集（testdata/hard，独立于训练/门禁；结果与局限见 testdata/hard/RESULTS.md）
make hard-eval

# 调参只在独立 Dev 集上进行（public_articles_2026-11-19/23 + lccc_valid）
make gate-dev

# 每次发版/合入前跑完整门禁，自动对比 benchmarks/baseline.json，任意单域跌超 0.5% 即 FAIL
make gate
```

## 最新实测（lite-ime-v10.lm，63.44 MB 纯 Go 统计 3-gram + 短查询排序器 + 地名词典 + 简码词典）

模型使用 20 万基础词表 + 追加的 6 万个万象地名词条、320 万 Bigram、320 万 Trigram；LM 主表、基础词表、分词表和语料计数保持 v6 基线。v10 在地名词典基础上，于模型元数据追加万象简码词典（8,108 个编码、词表内 11,074 条词条 + 23,007 条词表外文本候选；仅补充前五名之后的候选槽位，不挤占标准首字母前五名）。模型保留独立词典先验字段、短查询列表排序参数（训练与推理共享 14 维路径特征，见 internal/engine/choice.go）和桌面 IPC 的有限跨上屏上下文。完整多词句仍由 3-gram 解码；双拼和已经完整切分的多词句不使用短查询排序器。

| 评测集 | 规模 | Top-1 | Top-5 | 文字正确率 | p50 | p99 |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: |
| **L1 Golden 底线** | 103 条 | **100%** | — | — | — | — |
| **L2 短词全拼** | 100 条 | 92.00% | 100.00% | — | 0.64 ms | 4.27 ms |
| **L2 混拼** | 30 条 | 93.33% | 100.00% | — | 0.89 ms | 3.84 ms |
| **L2 简拼** | 20 条 | **55.00%**（v5 45%） | 95.00% | — | 2.61 ms | 7.84 ms |
| **L3 科技周刊 2026-12-21** | 158 句 | 76.58% | 85.44% | 95.36% | 2.70 ms | 7.21 ms |
| **L3 科技周刊 2026-12-28** | 204 句 | 76.96% | 85.78% | 95.69% | 2.52 ms | 6.30 ms |
| **L3 知乎热榜 2026-11-18** | 2,784 句 | 74.57% | 85.74% | 95.22% | 2.31 ms | 7.41 ms |
| **L3 LCCC 日常口语测试** | 1,000 句 | 77.40% | 88.40% | 94.72% | 1.98 ms | 9.18 ms |

四组 L3 保留集共 4,146 条，相对 benchmarks/baseline.json 仅知乎 Top-1 +0.04、Top-5 +0.07 个百分点，其余 Top-1、Top-5、文字正确率差为 0.00；短词简拼 +10 个百分点。开发集相对 v5：Top-1 持平，lccc_valid Top-5 为 89.60%（v5 89.70%，差 1 条样本）。困难集地名 Top-1 从 32.78% 升到 **49.83%**，Top-5 55.52%→**73.58%**，Top-45 74.92%→**89.63%**；简码实体 Top-1 从 8.84% 升到 **12.05%**、Top-5 27.31%→**43.37%**、Top-45 53.01%→**89.96%**；标准简拼专项仍为 Top-1 55.00%、Top-5 95.00%，整句 Top-1 保持 66.74%。

词级合成回放（开发语料 12,688 条 + 独立检查子集；不是真人日志）中，v6 相对 v5：开发部分 Top-1 净增 59、Top-5 净增 59，检查部分 Top-1 净增 3、Top-5 净增 33。简拼、混拼、翘舌增益较明显，但检查子集混拼 Top-1 减少 5 条、开发子集长混拼/简拼句减少 7 条，仍属于已知弱点。方向和样本局限见 TODO.md。

> 默认运行文件为 data/lite-ime-v10.lm，主程序按 v10 → v9 → v8 → v6 → v5 → v4 → v3 查找，data/lite-ime-v9.lm、v8、v6 与 v5 保留用于回滚和对比。模型文件不进入 Git（见 .gitignore），可用 `make model` 获取固定校验和资产，或用 `make train-v8` / `make add-abbrev-model` 在本地重建；安装包与更新归档会携带模型。

## 开源数据与署名

所有词库与语料均采用 MIT / Apache-2.0 / CC-BY-4.0 / ODC-BY 许可，详见 [NOTICE.md](NOTICE.md)。
