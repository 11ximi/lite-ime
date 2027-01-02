# 版本与发布流程

Lite IME 使用 [`.github/workflows/build.yml`](.github/workflows/build.yml) 与 [`tools/ci`](tools/ci)（基于 `lite-kit/packaging`）完成检查、Windows x64 打包与公开发布。推送 `v*` tag 后流水线会创建/更新公开 GitHub Release；普通 PR 只运行 `Check and test`。

## 版本规则（SemVer）

- `mygo.json` 的 `version`、`CHANGELOG.md` 顶部 `## [X.Y.Z] - YYYY-MM-DD` 小节、Git tag `vX.Y.Z` 三者一致（CI 自动校验）。
- 已公开的 `v*` tag 不重打、不覆盖；修复直接发下一补丁号。
- `mygo.json` 的 `updates.publicKey` 必须与 `MYGO_UPDATER_PRIVATE_KEY` 配对；私钥只保存在密码管理器与 GitHub Actions Secret，严禁提交到仓库。

## 首次发布前置条件

1. GitHub 仓库 `11ximi/lite-ime` 已创建并推送 `main`。
2. 由于 `data/lite-ime-v10.lm` 体积为 63.44 MB 且不进入 Git，需要先把固定模型作为资产挂到 `model-v10` Release（不要删除）：

   ```sh
   gh release create model-v10 data/lite-ime-v10.lm \
     --title "Lite IME language model v10" \
     --notes "Pinned language model for lite-ime releases; SHA-256 in data/lite-ime-v10.lm.sha256"
   ```

   本地 `go run ./tools/ci fetch-model` 会校验 `data/lite-ime-v10.lm.sha256`，同时从上游拉取并校验 `data/pinyin-testdata.sha256` 对应的两个门禁词典。需要替代模型下载地址时设置 `LITE_IME_MODEL_URL`。
3. 在 GitHub 仓库 Settings → Secrets and variables → Actions 添加：

   | Secret | 用途 |
   | --- | --- |
   | `MYGO_UPDATER_PRIVATE_KEY` | MyGo 自动更新 Ed25519 私钥（对应 `mygo.json` 的 `updates.publicKey`）；`Package` job 缺失时直接失败。私钥文件只保存在本机安全目录/密码管理器，禁止写入仓库、文档或日志。 |

   发布密钥必须在仓库外生成并保存（例如 `mygo keygen -o <安全目录>`）：私钥文件内容配置为 GitHub Secret，公钥写入 `mygo.json` 的 `updates.publicKey`。私钥禁止进入仓库或聊天日志。

## Tag 发版流程

1. 更新 `mygo.json` 的 `version` 与 `CHANGELOG.md`。
2. 在同步后的 `main` 上打 tag 并推送：

   ```sh
   git checkout main && git pull --ff-only origin main
   git tag vX.Y.Z
   git push origin vX.Y.Z
   ```

3. 观察流水线：

   ```sh
   gh run watch
   ```

   - `Check and test`（ubuntu-24.04）：tag 必须指向已合入 `main` 的提交；`go mod verify`；版本与 CHANGELOG 校验；`./tools/gofmt --check .`；`go vet` + `go tool mygo vet .`；cgo-free 全量测试；`make gate` 精度门禁；`-race` 全量测试；六平台交叉编译；`actionlint`。
   - `Package windows-amd64`（ubuntu-24.04 + `nsis` + `mingw-w64`）：下载并校验模型；调用 `go run ./tools/ci build windows/amd64`，生成：
     - `lite-ime-setup-<version>-amd64.exe`（lite-kit 薄 NSIS 自解压壳 + setupui）
     - `lite-ime-<version>-windows-amd64.zip`（便携包）
     - `lite-ime-<version>-windows-amd64.tar.gz`（签名自动更新归档）
     - `update-windows-amd64.json`（签名自动更新清单）
     - `SHA256SUMS-windows-amd64.txt`
   - `Publish GitHub release`：校验 SHA-256，用 CHANGELOG 小节生成说明并发布 Release，最后核对必需资产。

4. 需要测试包但不想发版时，在 Actions 页面手动运行 `workflow_dispatch`：执行检查与打包，产物从 Actions Artifacts 下载（保留 14 天），不会创建 Release。

## 本地验证与打包

```sh
make check                         # 格式、版本/CHANGELOG、vet、全量测试、交叉编译
make model                         # 获取并校验 data/lite-ime-v10.lm
make build-windows                 # 等价于 go run ./tools/ci build windows/amd64
make package-win                   # 同 build-windows，生成安装包/便携包/更新归档/校验和
make gate                          # 精度门禁
```

本地生成签名更新归档时需要私钥环境变量或密钥文件：

```sh
MYGO_UPDATER_PRIVATE_KEY_FILE=/home/suyu/lite-release-signing/lite-ime/mygo-update.key \
  make build-windows
```

未设置私钥时 MyGo 会跳过签名更新归档，只生成安装包与便携包；CI 会用 `MYGO_UPDATER_PRIVATE_KEY` 强制生成。

## 更新与安装机制说明

- 新安装默认写入当前用户 `%LOCALAPPDATA%\Programs\LiteIME`，卸载信息写 HKCU，因此 MyGo 签名更新可在普通用户权限下替换应用文件（exe、模型、TSF DLL 等）。
- TSF DLL 仍需部署到 `System32`/`SysWOW64` 并执行 `regsvr32` 注册；安装器与更新后的同步助手 (`LiteIME.exe --sync-tsf --dir <installDir>`) 会通过 UAC 提权。
- 更新成功后 `InstallFn` 会先调用 MyGo 更新，再比较安装目录与系统目录中的 TSF DLL；只有内容变化时才请求一次管理员权限同步。若用户取消 UAC，更新报错且下次启动会再次检查同步。
- 模型与第三方数据许可见 [NOTICE.md](NOTICE.md)；代码使用 MIT 许可，见 [LICENSE](LICENSE) 与 [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt)。

实时 Windows TSF 注入、Windows Search、AppContainer/LPAC 连接、Win11 Acrylic 观感与自动更新端到端仍需要真机验收，不应以无头测试通过代替。
