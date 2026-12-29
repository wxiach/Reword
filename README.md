# Reword (辞达)

![Go](https://img.shields.io/badge/Go-00ADD8?style=for-the-badge&logo=go&logoColor=white)
[![MyGo](https://img.shields.io/badge/MyGo-D49234?style=for-the-badge)](https://github.com/egoist/mygo)
![macOS](https://img.shields.io/badge/macOS-000000?style=for-the-badge&logo=apple&logoColor=white)
![Windows](https://img.shields.io/badge/Windows-0078D4?style=for-the-badge&logo=data:image/svg%2Bxml;base64,PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciIHZpZXdCb3g9IjAgMCAxNiAxNiIgZmlsbD0iI2ZmZiI%2BPHBhdGggZD0iTTAgMGg3LjV2Ny41SDB6bTguNSAwSDE2djcuNUg4LjV6TTAgOC41aDcuNVYxNkgwem04LjUgMEgxNlYxNkg4LjV6Ii8%2BPC9zdmc%2B)

A small desktop tray app for polishing Chinese text. When you press a shortcut in any input box, it rewrites the selected text (or the whole box) and replaces it directly.

## What it does

- Default shortcut is double-tap `⌥` on macOS or double-tap `Ctrl` on Windows, and you can change it in Settings.
- Supports undoing a rewrite, viewing the last 20 edits, and restoring your previous clipboard after pasting.
- Works with DeepSeek, OpenAI, Qwen, OpenRouter, and local Ollama.

## Notes

- Settings, recent history, and API keys are stored locally. Text is only sent to the AI service you choose.
- On macOS, you need to allow Accessibility access in **System Settings → Privacy & Security → Accessibility** so the app can read the shortcut and replace text.
