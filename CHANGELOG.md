# Changelog

All notable user-facing changes to Reword are documented in this file.

## Unreleased

## v0.1.0 (2027-01-02)

- 新增跨平台桌面托盘文本润色与长按语音输入（默认双击 `Alt`/`⌥` 润色、长按 `Alt`/`⌥` 说话，单次最长 60 秒并带最后 10 秒倒计时提示）。
- 支持 DeepSeek、OpenAI、通义千问、OpenRouter、本地 Ollama 润色模型，以及 DeepSeek / 火山引擎豆包流式语音识别。
- 支持本机系统 OCR 窗口上下文识别、按应用场景路由润色风格、录音期间自动静音其他应用与粘贴后自动还原剪贴板。
- 新增 15 天滚动脱敏本地日志（`logs/recent.jsonl`）与敏感窗口自动跳过保护。
