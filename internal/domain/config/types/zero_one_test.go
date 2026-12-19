package types

import (
	"strings"
	"testing"
)

func TestZeroOneProfile(t *testing.T) {
	original := UConfig{SystemPrompt: "Giữ cử chỉ :)", Tts: TtsConfig{Provider: "openai", Config: map[string]any{"model": "vieneu-v3-turbo", "voice": "Adam"}}}
	for _, pair := range []struct{ input, want string }{{"Trúc Ly|hocsinh", "Học sinh"}, {"Quang Sơn|giacatluong", "Gia Cát Lượng"}} {
		c := original
		if !c.ApplyZeroOneProfile(pair.input) || !strings.Contains(c.SystemPrompt, pair.want) || !strings.HasPrefix(c.SystemPrompt, original.SystemPrompt) || c.Tts.Config["voice"] != strings.Split(pair.input, "|")[0] || original.Tts.Config["voice"] != "Adam" {
			t.Fatal(pair.input)
		}
	}
	for _, bad := range []string{"", "Adam|default", "unknown|hocsinh", "Adam|hocsinh|extra", "Adam|custom"} {
		c := original
		if c.ApplyZeroOneProfile(bad) || c.SystemPrompt != original.SystemPrompt {
			t.Fatal(bad)
		}
	}
	original.Tts.Config["model"] = "vieneu-v4"
	if original.ApplyZeroOneProfile("Trúc Ly|hocsinh") {
		t.Fatal("overrode cloud")
	}
}
