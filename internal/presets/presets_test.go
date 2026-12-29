package presets

import (
	"strings"
	"testing"
)

func TestDetectScene(t *testing.T) {
	if got := DetectTargetAppScene("WeChat"); got != SceneChat {
		t.Fatalf("expected chat for WeChat, got %s", got)
	}
	if got := DetectTargetAppScene("Weixin"); got != SceneChat {
		t.Fatalf("expected chat for Weixin, got %s", got)
	}
	if got := DetectTargetAppScene("ms-teams"); got != SceneChat {
		t.Fatalf("expected chat for ms-teams, got %s", got)
	}
	if got := DetectTargetAppScene("飞书"); got != SceneChat {
		t.Fatalf("expected chat for 飞书, got %s", got)
	}
	if got := DetectTargetAppScene("Outlook"); got != SceneEmail {
		t.Fatalf("expected email for Outlook, got %s", got)
	}
	if got := DetectTargetAppScene("Notepad"); got != SceneGeneral {
		t.Fatalf("expected general for Notepad, got %s", got)
	}
}

func TestBuildMessagesAndSanitize(t *testing.T) {
	chatMsgs := BuildPolishMessages("今天下午3点开会别忘了", "WeChat")
	if len(chatMsgs) != 2 || chatMsgs[0].Role != "system" || chatMsgs[1].Role != "user" {
		t.Fatalf("unexpected message roles: %+v", chatMsgs)
	}
	if !strings.HasPrefix(chatMsgs[0].Content, CoreSystemPrompt) || !strings.Contains(chatMsgs[0].Content, "即时聊天") {
		t.Fatalf("expected chat scene appended to system prompt: %q", chatMsgs[0].Content)
	}
	if chatMsgs[1].Content != "请润色以下内容：\n<text>\n今天下午3点开会别忘了\n</text>" {
		t.Fatalf("expected user message to wrap raw text with polish cue, got %q", chatMsgs[1].Content)
	}

	emailMsgs := BuildPolishMessages("附件已更新", "Outlook")
	if !strings.HasPrefix(emailMsgs[0].Content, CoreSystemPrompt) || !strings.Contains(emailMsgs[0].Content, "邮件输入") {
		t.Fatalf("expected email scene appended to system prompt: %q", emailMsgs[0].Content)
	}

	generalMsgs := BuildPolishMessages("普通笔记", "Notepad")
	if generalMsgs[0].Content != CoreSystemPrompt {
		t.Fatalf("expected general scene to use base system prompt only, got %q", generalMsgs[0].Content)
	}

	if got := SanitizePolishedOutput("<text>今天下午三点开会，别忘了。</text>", "今天下午3点开会别忘了"); got != "今天下午三点开会，别忘了。" {
		t.Fatalf("failed to strip <text> tags: %q", got)
	}

	if got := SanitizePolishedOutput("```text\n今天下午三点开会，别忘了。\n```", "今天下午3点开会别忘了"); got != "今天下午三点开会，别忘了。" {
		t.Fatalf("failed to strip accidental code fence: %q", got)
	}

	// Preserve code fence if the original message contained a code fence.
	origCode := "```go\nfmt.Println(1)\n```"
	if got := SanitizePolishedOutput(origCode, origCode); got != origCode {
		t.Fatalf("should preserve code fence when original had one: %q", got)
	}

	if got := SanitizePolishedOutput("「今天下午三点开会。」", "今天下午3点开会"); got != "今天下午三点开会。" {
		t.Fatalf("failed to strip extra quotes: %q", got)
	}

	if got := SanitizePolishedOutput("「你好」", "「你好」"); got != "「你好」" {
		t.Fatalf("should preserve quotes when original had quotes: %q", got)
	}
}

func TestBuildPolishMessagesWithContext(t *testing.T) {
	// Empty / whitespace context produces identical output to BuildPolishMessages.
	plain := BuildPolishMessages("xinghan那边刚调好", "WeChat")
	emptyCtx := BuildPolishMessagesWithContext("xinghan那边刚调好", "WeChat", "   \n  ")
	if plain[0].Content != emptyCtx[0].Content || plain[1].Content != emptyCtx[1].Content {
		t.Fatalf("whitespace context should not change messages:\nplain=%+v\nempty=%+v", plain, emptyCtx)
	}

	// Non-empty context injects read-only context rules and <context> wrapper.
	withCtx := BuildPolishMessagesWithContext("xinghan那边刚调好", "WeChat", "[对方] 星瀚打印模板啥时候更新？")
	if !strings.Contains(withCtx[0].Content, "<context>") || !strings.Contains(withCtx[0].Content, "屏幕上下文参考") {
		t.Fatalf("expected context rules in system prompt: %q", withCtx[0].Content)
	}
	if !strings.Contains(withCtx[0].Content, "即时聊天") {
		t.Fatalf("expected chat scene hint preserved alongside context rules: %q", withCtx[0].Content)
	}
	if !strings.Contains(withCtx[1].Content, "<context>\n[对方] 星瀚打印模板啥时候更新？\n</context>") ||
		!strings.Contains(withCtx[1].Content, "<text>\nxinghan那边刚调好\n</text>") {
		t.Fatalf("unexpected user prompt with context: %q", withCtx[1].Content)
	}
}
