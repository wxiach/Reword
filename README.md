# 辞达

[![Release](https://img.shields.io/github/v/release/wxiach/Reword)](https://github.com/wxiach/Reword/releases/latest)
[![CI](https://img.shields.io/github/actions/workflow/status/wxiach/Reword/ci.yml?branch=main)](https://github.com/wxiach/Reword/actions/workflows/ci.yml)
[![License](https://img.shields.io/github/license/wxiach/Reword)](LICENSE)

一款开源的中文文本润色与语音输入工具。聊天、写邮件或写代码时，按下快捷键即可润色当前输入框里的文字；或者按住说话，松开后去掉多余的口头语、整理断句，直接填入当前输入框。

支持 Windows 10/11 与 macOS 13.0+。API 密钥保存在本机，文字和语音只发往你配置的服务商，不经过第三方服务器。

## 使用说明

首次打开后，先在设置中填入模型服务商的 API 密钥：

- **双击 `Alt`**（macOS 为 **`⌥`**）：润色选中的文字；未选中时自动全选当前输入框并原地替换，粘贴后恢复剪贴板原有内容。
- **长按 `Alt`**（macOS 为 **`⌥`**）：按住说话，松开自动整理并填入；光标不在输入框内时，结果自动复制到剪贴板。录音期间会自动将本机正在播放的音乐或视频静音，松开恢复。
- **按 `Esc`**：在录音或润色过程中随时取消。

润色模型支持 DeepSeek、OpenAI、通义千问、OpenRouter 与本地 Ollama；语音识别支持 DeepSeek（复用润色密钥）与火山引擎豆包流式。

应用会根据当前窗口自动调整润色语气：即时聊天不乱加句号和客套词，编辑器与 AI 对话保留代码和技术术语，文档与邮件保持得体分段。开启「读取当前窗口文字」后，会通过系统自带的本机 OCR 识别窗口上下文（截图不上传），辅助纠正人名与专有名词；密码管理器、终端与无痕浏览窗口会自动跳过。

## 安装

从 [Releases](https://github.com/wxiach/Reword/releases/latest) 下载对应系统的压缩包：

- **Windows**：解压运行 `Reword.exe`（使用「读取当前窗口文字」需系统已安装中文语言包）。
- **macOS**：将 `Reword.app` 拖入 `/Applications`。应用未做 Apple 公证，首次打开若受系统拦截，右键点「打开」或在终端执行 `xattr -dr com.apple.quarantine /Applications/Reword.app`；随后在「系统设置 → 隐私与安全性」中开启**辅助功能**与**麦克风**权限（开启窗口文字识别还需开启**屏幕录制**）。

## 构建

需要 Go `1.27+`：

```pwsh
.\scripts\package-windows.ps1   # Windows，输出 dist/Reword.exe
```

```bash
./scripts/package-macos.sh      # macOS，输出 dist/Reword.app（加 INSTALL=1 直接安装到 /Applications）
```
