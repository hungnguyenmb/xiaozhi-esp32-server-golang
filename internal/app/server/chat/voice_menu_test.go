package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"xiaozhi-esp32-server-golang/internal/domain/config/types"
)

type testPreferences struct {
	calls  int
	saves  int
	failed bool
}

func (p *testPreferences) RobotVoices(context.Context) ([]types.RobotVoice, error) {
	p.calls++
	if p.failed {
		return nil, errors.New("offline")
	}
	var result []types.RobotVoice
	for _, name := range []string{"Hải Đăng", "Minh Đức", "Thiện Minh", "Phạm Tuyên", "Thanh Bình", "Quốc Tuấn"} {
		result = append(result, types.RobotVoice{ID: name, Name: name, Gender: "male", Region: "Bắc"})
	}
	return append(result, types.RobotVoice{ID: "v7", Name: "Trúc Ly", Gender: "female", Region: "north"}, types.RobotVoice{ID: "v8", Name: "Mỹ Duyên", Gender: "female", Region: "Nam"}), nil
}

func (p *testPreferences) SaveRobotPreference(_ context.Context, device, agent, kind, value string) error {
	if device != "robot" || agent != "42" || p.failed {
		return errors.New("rejected")
	}
	p.saves++
	return nil
}

func TestVoiceMenu(t *testing.T) {
	var m voiceMenu
	p := new(testPreferences)
	turn := func(text string) string {
		t.Helper()
		reply, _, _ := m.turn(context.Background(), voiceText(text), p, "robot", "42")
		return reply
	}
	for _, text := range []string{"Xin chào", "đổi server", "không đổi giọng", "giọng nói của em rất hay", "hôm nay thế nào"} {
		if turn(text) != "" {
			t.Fatal(text)
		}
	}
	if p.calls != 0 {
		t.Fatal("unexpected catalog fetch")
	}
	if !strings.Contains(turn("Em ơi, đổi giọng nói cho anh."), "miền Bắc") {
		t.Fatal("no group prompt")
	}
	first := turn("Anh muốn giọng nam miền Bắc")
	if !strings.Contains(first, "Hải Đăng") || strings.Contains(first, "Quốc Tuấn") || !strings.Contains(first, "đọc tiếp") {
		t.Fatal(first)
	}
	if !strings.Contains(turn("Đọc tiếp"), "Quốc Tuấn") || !strings.Contains(turn("chọn giọng số một"), "Quốc Tuấn") {
		t.Fatal("page selection")
	}
	turn("Hủy")
	if p.saves != 0 || p.calls != 1 {
		t.Fatal(p)
	}
	turn("Đổi giọng nữ miền Nam")
	if !strings.Contains(turn("Mỹ Duyên"), "đồng ý") || p.saves != 0 {
		t.Fatal("missing confirmation")
	}
	p.failed = true
	if !strings.Contains(turn("ok"), "chưa lưu") {
		t.Fatal("failed save")
	}
	p.failed = false
	_, kind, id := m.turn(context.Background(), "đồng ý", p, "robot", "42")
	if kind != "voice" || id != "v8" || p.saves != 1 {
		t.Fatal(kind, id, p)
	}
	turn("Đổi giọng Trúc Ly")
	m.until = time.Now().Add(-time.Second)
	if turn("ok") != "" || p.saves != 1 {
		t.Fatal("stale selection")
	}
	turn("Đổi phong cách")
	turn("Học sinh")
	_, kind, id = m.turn(context.Background(), "ok", p, "robot", "42")
	if kind != "style" || id != "hocsinh" || p.calls != 3 {
		t.Fatal(kind, id, p)
	}
}
