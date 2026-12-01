package modelservice

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestLiveLocalPrivacySemanticAndExactRestoration(t *testing.T) {
	model := os.Getenv("DEEPSENTRY_LIVE_PRIVACY_MODEL")
	if model == "" {
		t.Skip("set DEEPSENTRY_LIVE_PRIVACY_MODEL to test an installed model")
	}
	address := os.Getenv("DEEPSENTRY_LIVE_PRIVACY_URL")
	if address == "" {
		address = "http://127.0.0.1:1234/v1"
	}
	privacyDetectorFixture(t, PrivacyRuntimeConfig{Engine: "local_ai", LocalAI: LocalPrivacyConfig{Provider: "lmstudio", APIURL: address, ModelName: model, OnFailure: "pause", TimeoutSec: 30}})
	input := "请配置 SSH 服务器（123.123.123.123:22），登录用 root / 123123（前者账号，后者密码），联系人张云帆住在北京市建国路18号。"
	for attempt := 0; attempt < 2; attempt++ {
		r, _ := NewRedactor(nil)
		started := time.Now()
		masked, err := r.WithContext(t.Context()).Mask(input)
		elapsed := time.Since(started)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"123.123.123.123", "root", "123123", "张云帆", "北京市建国路18号"} {
			if strings.Contains(masked, secret) {
				t.Errorf("local model missed required synthetic entity %q", secret)
			}
		}
		original, err := r.Restore(masked)
		if err != nil || original != input {
			t.Fatal("mapping failed byte-exact restoration", err)
		}
		t.Logf("local model pass=%d elapsed=%s mappings=%d exact_roundtrip=true", attempt+1, elapsed, len(r.LocalMappings()))
	}
}
