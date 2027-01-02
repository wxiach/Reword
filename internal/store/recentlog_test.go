package store

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestRedactSensitiveTextSecretsAndPII(t *testing.T) {
	secrets := []string{
		"sk-proj-abc1234567890XYZdef",
		"ghp_1234567890abcdefghij1234567890abcdef",
		"AKIAIOSFODNN7EXAMPLE",
		"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U",
		"MySuperSecret99!",
		"Pass123456!",
		"482910",
		"11010519900307123X",
		"13812345678",
		"6222 0212 3456 7890 123",
		"alice.wang@example.com",
		"admin:hunter2@db.internal:5432",
		"tok_secret_value_999",
		"192.168.1.42",
		"550e8400-e29b-41d4-a716-446655440000",
		"VolcSecret888",
		"HeaderKey9999",
	}

	raw := strings.Join([]string{
		"OpenAI key: sk-proj-abc1234567890XYZdef",
		"GitHub: ghp_1234567890abcdefghij1234567890abcdef",
		"AWS: AKIAIOSFODNN7EXAMPLE",
		"Auth: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U",
		"-----BEGIN RSA PRIVATE KEY-----\nMIIEpAIBAAKCAQEA1234567890\n-----END RSA PRIVATE KEY-----",
		"password=MySuperSecret99! 密码是 Pass123456! 验证码482910",
		"身份证 11010519900307123X 手机 13812345678 银行卡 6222 0212 3456 7890 123",
		"邮箱 alice.wang@example.com 连接 https://admin:hunter2@db.internal:5432/app?token=tok_secret_value_999",
		"服务器地址 192.168.1.42",
		"火山 550e8400-e29b-41d4-a716-446655440000 密钥 VolcSecret888 X-Api-Key: HeaderKey9999",
	}, "\n")

	redacted := RedactSensitiveText(raw)
	for _, secret := range secrets {
		if strings.Contains(redacted, secret) {
			t.Errorf("secret/PII survived redaction: %q\nredacted:\n%s", secret, redacted)
		}
	}
	if strings.Contains(redacted, "MIIEpAIBAAKCAQEA") {
		t.Fatalf("PEM private key body survived redaction:\n%s", redacted)
	}
}

func TestRedactSensitiveTextPreservesNormalSpeech(t *testing.T) {
	normal := "昨天发布了 v1.2.3，本地跑在 localhost:3000，单号 KS-20261229-0042，按 Ctrl+S 保存，预计三百万左右。"
	got := RedactSensitiveText(normal)
	if got != normal {
		t.Fatalf("normal speech over-redacted:\nwant: %s\ngot : %s", normal, got)
	}
}

func TestIsSensitiveTitleForLog(t *testing.T) {
	for _, title := range []string{
		"支付宝 - 收银台付款",
		"招商银行网银登录",
		"Sign in - Google Accounts",
		"Stripe Checkout - Payment",
		"MetaMask 助记词备份",
	} {
		if !IsSensitiveTitleForLog(title) {
			t.Errorf("expected sensitive title flagged: %q", title)
		}
	}
	for _, title := range []string{
		"微信 - 产品讨论群",
		"Antigravity - Reword",
		"Q2 复盘报告.docx - Word",
	} {
		if IsSensitiveTitleForLog(title) {
			t.Errorf("expected normal title allowed: %q", title)
		}
	}
}

func TestRecentLogRingBufferTTLRedactionAndCorruptRecovery(t *testing.T) {
	dir := t.TempDir()
	rl := NewRecentLog(dir)
	rl.maxEntries = 5

	now := time.Date(2027, 1, 2, 1, 0, 0, 0, time.UTC)
	rl.nowFunc = func() time.Time { return now }

	// 1. Appending entry redacts PII/secrets before touching disk.
	if err := rl.Append(RecentLogEntry{
		Mode:   "voice",
		Scene:  "chat",
		App:    "Weixin",
		Model:  "deepseek-flash",
		Input:  "手机号 13912345678 密钥 sk-live-secret1234567890",
		Output: "手机号 13912345678，密钥 sk-live-secret1234567890。",
	}); err != nil {
		t.Fatalf("Append failed: %v", err)
	}

	rawBytes, err := os.ReadFile(rl.Path())
	if err != nil {
		t.Fatalf("expected recent.jsonl on disk: %v", err)
	}
	rawStr := string(rawBytes)
	if strings.Contains(rawStr, "13912345678") || strings.Contains(rawStr, "sk-live-secret1234567890") {
		t.Fatalf("recent.jsonl leaked unredacted PII/secret:\n%s", rawStr)
	}
	if !strings.Contains(rawStr, "[REDACTED_PHONE]") || !strings.Contains(rawStr, "[REDACTED_KEY]") {
		t.Fatalf("expected redaction placeholders in recent.jsonl:\n%s", rawStr)
	}
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(rl.Path())
		if info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("expected owner-only permissions on recent.jsonl, got %o", info.Mode().Perm())
		}
	}

	// 2. Ring buffer keeps only the newest maxEntries (5).
	for i := 1; i <= 7; i++ {
		now = now.Add(time.Minute)
		if err := rl.Append(RecentLogEntry{
			Mode:   "text",
			Scene:  "ai",
			Input:  fmt.Sprintf("msg-%d", i),
			Output: fmt.Sprintf("out-%d", i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	all := rl.ReadAll()
	if len(all) != 5 || all[0].Input != "msg-3" || all[4].Input != "msg-7" {
		t.Fatalf("unexpected ring buffer contents (len=%d): %+v", len(all), all)
	}

	// 3. Corrupt lines are ignored safely.
	f, err := os.OpenFile(rl.Path(), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("{corrupt-line\n")
	_ = f.Close()
	if got := rl.ReadAll(); len(got) != 5 {
		t.Fatalf("expected corrupt line skipped and 5 valid entries retained, got %d", len(got))
	}

	// 4. Entries younger than 15 days survive; older than 15 days expire and remove file.
	now = now.Add(14 * 24 * time.Hour)
	if err := rl.Prune(); err != nil {
		t.Fatal(err)
	}
	if got := rl.ReadAll(); len(got) != 5 {
		t.Fatalf("entries at 14 days must be retained under 15-day TTL, got %d", len(got))
	}

	now = now.Add(2 * 24 * time.Hour) // 16 days total -> all expired
	if err := rl.Prune(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(rl.Path()); !os.IsNotExist(err) {
		t.Fatalf("expected recent.jsonl removed once all entries expire, err=%v", err)
	}
}
