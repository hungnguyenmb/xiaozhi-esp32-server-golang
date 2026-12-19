package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"xiaozhi-esp32-server-golang/internal/domain/config/types"
	mcp "xiaozhi-esp32-server-golang/internal/domain/mcp"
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

func TestRobotVoiceRequests(t *testing.T) {
	p := new(testPreferences)
	var m voiceMenu
	for _, c := range []struct{ query, want string }{
		{"đổi giọng nói cho anh", "miền Bắc"},
		{"hãy đổi cho anh giọng miền nam nữ", "Mỹ Duyên"},
		{"có những giọng nữ nào", "Trúc Ly"},
		{"hãy lấy lại danh sách giọng nói cho anh", "Hải Đăng"},
		{"danh sách các giọng nói là gì", "Hải Đăng"},
	} {
		got, _, _ := m.turn(context.Background(), voiceText(c.query), p, "robot", "42")
		if !strings.Contains(got, c.want) {
			t.Errorf("%s: %s", c.query, got)
		}
	}
	if p.saves != 0 {
		t.Fatal("unexpected write")
	}
}

func TestVoiceTools(t *testing.T) {
	InitChatLocalMCPTools()
	p := new(testPreferences)
	var menu voiceMenu
	run := func(ctx context.Context, text string) string {
		reply, _, _ := menu.turn(ctx, voiceText(text), p, "robot", "42")
		return reply
	}
	ctx := context.WithValue(context.Background(), voiceToolKey{}, run)
	invoke := func(name, args, want string) {
		t.Helper()
		tool, ok := mcp.GetLocalMCPManager().GetToolByName(name)
		if !ok {
			t.Fatal(name)
		}
		info, err := tool.Info(ctx)
		if err != nil || info.Name != name {
			t.Fatal(err, name)
		}
		schema, err := info.ParamsOneOf.ToOpenAPIV3()
		if err != nil || schema == nil {
			t.Fatal(name, err)
		}
		if name == "list_voices" {
			if schema.Properties["gender"] == nil || schema.Properties["region"] == nil || len(schema.Required) != 0 {
				t.Fatal(schema.Properties, schema.Required)
			}
		} else if schema.Properties["name"] == nil {
			t.Fatal(name)
		}
		result, err := tool.InvokableRun(ctx, args)
		if err != nil || !strings.Contains(result, want) {
			t.Fatal(result, err)
		}
	}
	invoke("list_voices", `{"gender":"nữ","region":"miền nam"}`, "Mỹ Duyên")
	if len(menu.filtered) != 1 || !strings.Contains(run(ctx, "chọn số một"), "Mỹ Duyên") {
		t.Fatal(menu)
	}
	invoke("change_voice", `{"name":"đồng ý"}`, "miền Bắc")
	invoke("change_voice", `{"name":"Trúc Ly"}`, "đồng ý")
	if p.saves != 0 || menu.pending.ID != "v7" {
		t.Fatal(menu)
	}
	if !strings.Contains(run(ctx, "đồng ý"), "Trúc Ly") || p.saves != 1 {
		t.Fatal(menu)
	}
	invoke("change_style", `{"name":"Học sinh"}`, "đồng ý")
	run(ctx, "hủy")
	invoke("list_voices", `{}`, "đọc tiếp")
	if !strings.Contains(run(ctx, "đọc tiếp"), "Quốc Tuấn") {
		t.Fatal(menu)
	}
	invoke("list_voices", `{"gender":"invalid"}`, "INVALID_ARGUMENT")
	p.failed = true
	invoke("list_voices", `{}`, "chưa lấy được")
	if p.saves != 1 {
		t.Fatal("unexpected write")
	}
}
