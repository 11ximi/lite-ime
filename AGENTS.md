# AGENTS.md — Lite IME 开发与工程规范

Lite IME 是 Lite 家族（Layer 2）中基于 Go + [MyGo 1.0](https://github.com/egoist/mygo) Native UI + [`lite-kit`](https://github.com/11ximi/lite-kit)（Layer 0）+ [`lite-ui`](https://github.com/11ximi/lite-ui)（Layer 1）构建的 Windows 优先本地中文输入法。完整家族分层规范见 `lite-kit/ARCHITECTURE.md` / `lite-ui/ARCHITECTURE.md`。

## 1. 技术栈与版本锁定

| 项 | 版本 / 约定 |
| --- | --- |
| Go | `1.27.4` |
| MyGo | `github.com/egoist/mygo v1.0.0-beta.15`（锁定一致，禁止 WebView / HTML 前端页） |
| 底座库 | `github.com/11ximi/lite-kit v0.6.1`、`github.com/11ximi/lite-ui v0.10.0` |
| 构建约束 | `CGO_ENABLED=0`；Windows 构建固定 `-tags mygo_nowebview -gcflags=all=-l` 与 `-H=windowsgui` |
| 版本来源 | `mygo.json` 的 `version` 为单一事实来源，与 `CHANGELOG.md` 顶部发行节和 Git tag `vX.Y.Z` 一致；发版见 [`RELEASING.md`](RELEASING.md) |
| 发布与更新 | Windows x64 NSIS 安装包 + 便携 zip + 签名更新归档/清单（`MYGO_UPDATER_PRIVATE_KEY` Secret）；tag 推送自动公开 Release |

## 2. 目录结构与依赖方向

```text
cmd/lite-ime/            主程序入口、托盘、IPC 服务、设置页、Setup CLI 与更新接线
internal/engine/         纯 Go 拼音输入引擎（无 MyGo 依赖）：lattice、beam search、候选、重排、上下文、用户词库个性化
internal/model/          纯 Go .lm 二进制模型读写与 n-gram 查询（无 MyGo 依赖）
internal/userdict/       纯 Go 用户词库、学习、衰减、快照与持久化（零 cgo）
internal/pinyin/         纯 Go 全拼/模糊音/双拼与音节 lattice
internal/shuangpin/      纯 Go 双拼方案
internal/settings/       纯 Go 设置 Schema 与原子持久化
internal/ipc/            Named Pipe / Unix Socket IPC、会话、提交与上下文边界
internal/desktop/        MyGo 1.0 保留式 UI：候选窗、设置页、托盘
internal/setup/          Lite IME 业务安装扩展：TSF 部署/注册、提权同步、per-user 安装后端
internal/i18n/           中英双语目录（复用 lite-kit/i18n，由 i18ncheck 静态审计）
tsf/                     Windows TSF 32/64 DLL C++ 源码与注册脚本
tools/ci/                包装 lite-kit/packaging 的发布校验、模型获取、TSF 构建与打包命令
tools/gofmt/             使用 go.mod 工具链的 gofmt 封装（--check 用于 CI/钩子）
scripts/                 辅助脚本与图标生成工具
assets/                  LiteIME.ico 与候选窗资源
data/lite-ime-v10.lm      默认模型（不入 Git；用 make model 获取并校验）
data/lite-ime-v10.lm.sha256  固定模型校验和
installer/lite-ime.nsi   旧版自解压脚本（保留作应急参考，正式发布使用 lite-kit/packaging）
.github/                 CI 与发布流水线、PR/Issue 模板
CHANGELOG.md             版本记录
RELEASING.md             版本规则、tag 流程、Secrets 与本地打包
```

**严格依赖红线**：
- `internal/engine`、`internal/model`、`internal/userdict`、`internal/pinyin`、`internal/shuangpin`、`internal/settings` 及输入法核心算法**严禁** import `github.com/egoist/mygo` 或 `mygo/ui`，确保 Linux 无头单测、`-race` 与跨平台复核。
- 通用设置模块（`startupui`、`appearanceui`、`languageui`、`updateui`）、安装/卸载窗口（`setupui`）、薄桥接（`appkit`）、托盘（`trayui`）和设计令牌（`tokens`）一律复用 `lite-ui`，禁止在本仓库重新实现。
- 输入法 TSF 注入、候选窗、用户词库与模型排名规则属于 Layer 2 业务能力，保留在本仓库；不得污染 `lite-kit`/`lite-ui`。
- 不允许针对具体字词、拼音或输入长度增加硬编码特例；训练集、开发集、保留集严格分离，保留集不用于调参，不删除断言或弱化门禁。
- 保持纯 Go、`CGO_ENABLED=0`、离线运行、低延迟、模型预算 65 MB；保留旧模型与用户词库兼容，不清空用户词库。
- 用户界面图标由 `assets/LiteIME.ico` 与应用内嵌 PNG 提供，不向 `lite-ui/icons` 塞业务图标。

## 3. 输入法与 TSF 纪律

- 候选窗与输入行为必须适配 Windows Search/SearchHost 等 AppContainer/LPAC 高 ZBID 宿主；命名管道 ACL 必须保留 AppContainer 兼容授权，不能退回只授权当前用户。
- 键盘路径不得因候选窗或远端对话框卡住宿主；TSF IPC 保持严格超时与离线熔断。
- 用户学习区分主动选择、默认空格与自动提交；模糊音启用时用户词库需按有限模糊音节改写查找，避免跨读音学习失效。
- 自动更新后必须检查安装目录与 System32/SysWOW64 中的 TSF DLL 内容，有差异时通过 `--sync-tsf` 提权同步；应用文件安装到 per-user LocalAppData，以便 MyGo 更新无提权替换。

## 4. 提交前必跑验证

```sh
make check
CGO_ENABLED=1 go test -race -count=1 ./...
```

涉及引擎或模型改动时额外运行：

```sh
make gate
```

手工/真机验收（Windows）：安装/升级/卸载、TSF 注册、Windows Search 输入、候选窗、开机自启、用户词库保留、自动更新、TSF 同步提权失败恢复。

发版、Secrets、模型资产与 CI 行为见 [`RELEASING.md`](RELEASING.md)。
