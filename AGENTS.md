# Reword

桌面托盘中文文本润色与语音输入应用（Windows / macOS，纯 Go + MyGo，零 CGO）。

## 架构与模块边界

- `main.go` / `voice_flow.go`：应用入口、托盘与窗口生命周期、全局快捷键编排、润色与语音主流程。
- `internal/presets/`：核心/语音/OCR 提示词、应用进程与窗口标题场景路由、`<text>`/`<context>` 定界符隔离与输出清洗。
- `internal/llm/`：OpenAI 兼容流式 `/chat/completions` 与 `/models` 发现、并发取消控制、在线 Golden Eval（`polish_eval_test.go`）。
- `internal/asr/`：DeepSeek 整段上传与火山引擎 WebSocket V3 二进制帧流式语音识别。
- `internal/audio/`：16 kHz PCM 麦克风采集、dBFS 响度计算、48 kHz 提示音合成、Windows 录音期间其他应用静音与崩溃恢复。
- `internal/osbridge/`：跨平台前景窗口检测、剪贴板快照/延时恢复、全局双击/长按监听、可编辑焦点探测与本机 OCR（Windows WinRT / macOS Vision）。
- `internal/store/`：`settings.json` 与 `secrets.json` 原子持久化、15 天脱敏滚动日志（`logs/recent.jsonl`）。
- `internal/uiapp/`：设置页（主设置/润色模型/语音转文字/关于）与底部悬浮 HUD 视图。
- `internal/providers/`、`internal/shortcut/`、`internal/doubletap/`、`internal/icons/`：服务商目录与错误人性化、快捷键格式化、双击/长按状态机、内嵌图标。

## 验证命令

```pwsh
# 静态检查（Windows + macOS 交叉）
go vet ./...
$env:CGO_ENABLED='0'; $env:GOOS='darwin'; $env:GOARCH='arm64'; go vet ./...

# 离线单测（默认跳过付费在线评测）
go test -count=1 ./...

# 版本一致性校验
go run scripts/version.go --check

# 本地打包
.\scripts\package-windows.ps1
# macOS: ./scripts/package-macos.sh
```

在线提示词回归评测会真实调用已配置模型并产生费用，仅在显式授权时手动运行：

```pwsh
$env:REWORD_RUN_EVAL='1'; go test -v -count=1 -run TestPolishPromptEval ./internal/llm
```

## 分支、版本与发版

- 分支模型：单主干 `main` + 用完即删的需求分支（每次从 `main` 切短分支开发，验证通过后本地 Squash Merge 合入 `main` 并即刻删除需求分支，不维护常驻 `dev` 分支）。
- 版本模式：`lockstep`（全仓库共享单一 SemVer，当前已发版基线 `0.1.0`）。
- 单一真源脚本：`scripts/version.go`，同步以下 5 个目标：
  - `main.go`（`appVersion`）
  - `internal/uiapp/settings.go`（`defaultAppVersion`）
  - `scripts/package-macos.sh`（`VERSION` 默认值）
  - `scripts/package-windows.ps1`（`$Version` 默认值）
  - `tools/genicons/main.go`（`defaultAppVersion`，写入 Windows `.syso` 版本资源）
- 发版流程：常规开发提交禁止修改版本号；发版前更新 `CHANGELOG.md`，运行 `go run scripts/version.go <X.Y.Z>`，提交 `chore(release): vX.Y.Z` 并推送 tag 触发 `.github/workflows/release.yml`（Draft Release 待 Windows + macOS 全量产物上传成功后自动发布）。

## 关键约定与覆盖项

- **安全与隐私边界**：密码管理器、终端、无痕浏览器及登录/支付窗口必须跳过 OCR 与本地日志；所有落盘日志必须先过 `store.RedactSensitiveText`；不可信上下文与窗口标题拼接到提示词前必须中和 `<text>`/`<context>` 定界符。
- **UI 阴影覆盖**：悬浮 HUD 胶囊与关于页图标框保留轻微平台阴影以贴合 Windows 11 Mica / macOS 浮层规范，主设置卡片保持扁平无阴影。
