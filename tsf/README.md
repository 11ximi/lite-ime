# Lite IME Windows TSF Shim (`LiteImeTSF`)

极薄、零外部依赖、静态 CRT（`/MT`）的 Windows TSF 进程内 COM DLL。

## 职责边界（锁死最小化）
- 只做 4 件事：按键拦截（`ITfKeyEventSink`）、行内拼音组合（`ITfComposition`）、光标矩形获取（`GetTextExt` + `TF_E_NOLAYOUT` 异步重试 + `GetGUIThreadInfo` 兜底）、通过命名管道 `\\.\pipe\lite-ime-<SessionId>` 与 `LiteIME.exe` 同步通信（80ms 严格超时 + 1.5s 离线熔断，确保后台异常时绝不卡死宿主软件）。
- **零引擎代码、零候选窗绘制**：词库、解码、候选窗（MyGo 无焦点窗口）、设置与用户词库 100% 留在 `LiteIME.exe` 独立 Go 进程中。

## 在 Windows 上编译与注册

正式发布由 `go run ./tools/ci build windows/amd64` 使用 llvm-mingw（x86_64/i686）构建双架构 TSF DLL，并交给 `lite-kit/setup` 与 `lite-ui/setupui` 安装/注册。旧的手工脚本保留作离线应急参考：

```powershell
# 应急手工编译 x64 + x86 (WOW64) TSF DLL（输出到 dist\windows-amd64\）
.\tsf\scripts\build-tsf.ps1

# 以管理员身份注册进 Windows 系统输入法（Win+Space）
.\tsf\scripts\register-tsf.ps1

# 启动 Go 引擎与 MyGo 候选窗常驻进程（确保同目录有当前 lite-ime-v10.lm）
.\dist\windows-amd64\LiteIME.exe
```

卸载：
```powershell
.\tsf\scripts\unregister-tsf.ps1
```
