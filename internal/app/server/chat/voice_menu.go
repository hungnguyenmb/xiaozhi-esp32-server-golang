package chat

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/viper"
	userconfig "xiaozhi-esp32-server-golang/internal/domain/config"
	"xiaozhi-esp32-server-golang/internal/domain/config/types"
)

type voicePreferences interface {
	RobotVoices(context.Context) ([]types.RobotVoice, error)
	SaveRobotPreference(context.Context, string, string, string, string) error
}

// ASR turns and local tool calls share one menu protected by voiceMenuMu.
type voiceMenu struct {
	until          time.Time
	all, filtered  []types.RobotVoice
	offset         int
	gender, region string
	pending        types.RobotVoice
	style          bool
}

const voicePageSize = 5

var voiceCommand = regexp.MustCompile(`^((em ơi|robot ơi|em|robot|bạn|hãy|cho anh|cho tôi|anh muốn|tôi muốn|giúp anh|giúp tôi) )*(đổi (cho anh |cho tôi )?giọng|thay đổi giọng|chọn giọng|chuyển giọng|đổi sang giọng|((lấy lại|lấy|đọc) )?danh sách (các )?giọng|liệt kê (các )?giọng|có những giọng|đổi phong cách|chọn phong cách)( |$)`)

func voiceText(text string) string {
	text = strings.ReplaceAll(strings.ToLower(text), ",", " ")
	return strings.Join(strings.Fields(strings.Trim(text, " \n\t.!?;:")), " ")
}

func (s *ChatSession) supportsVoiceMenu() bool {
	state := s.clientState
	cfg := state.DeviceConfig
	return state.IsActivated && !cfg.RealtimeEnabled && cfg.Tts.Provider == "openai" && cfg.Tts.Config["model"] == "vieneu-v3-turbo"
}

func (s *ChatSession) handleVoiceMenu(ctx context.Context, text string) string {
	if !s.supportsVoiceMenu() {
		return ""
	}
	s.voiceMenuMu.Lock()
	defer s.voiceMenuMu.Unlock()
	if ctx.Err() != nil {
		return ""
	}
	state := s.clientState
	m := &s.voiceMenu
	text = voiceText(text)
	if time.Now().After(m.until) && !voiceCommand.MatchString(text) {
		return ""
	}
	provider, err := userconfig.GetProvider(viper.GetString("config_provider.type"))
	store, ok := provider.(voicePreferences)
	if err != nil || !ok {
		return "Hiện chưa thể đổi giọng trên hệ thống này."
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	reply, kind, value := m.turn(ctx, text, store, state.DeviceID, state.AgentID)
	if kind == "voice" {
		state.SessionVoice.Store(value)
	}
	if kind == "style" {
		state.SessionStyle.Store(value)
	}
	return reply
}

func (m *voiceMenu) turn(ctx context.Context, text string, store voicePreferences, device, agent string) (string, string, string) {
	say := func(s string) (string, string, string) { return s, "", "" }
	if time.Now().After(m.until) {
		*m = voiceMenu{}
	}
	cmd := voiceCommand.FindString(text)
	// A selection like "chọn giọng số hai" refers to the current spoken page.
	if len(m.all) > 0 && strings.HasPrefix(text, "chọn giọng ") {
		cmd = ""
	}
	if cmd != "" {
		*m = voiceMenu{style: strings.Contains(cmd, "phong cách")}
		text = strings.TrimSpace(strings.TrimPrefix(text, cmd))
		for _, prefix := range []string{"nói ", "cho anh ", "cho tôi ", "sang "} {
			text = strings.TrimPrefix(text, prefix)
		}
		text = strings.TrimSuffix(text, " nào")
		if !m.style {
			voices, err := store.RobotVoices(ctx)
			if err != nil || len(voices) == 0 {
				return say("Em chưa lấy được danh sách giọng. Anh thử lại sau nhé.")
			}
			m.all = voices
		}
	} else if m.until.IsZero() {
		return say("")
	}
	m.until = time.Now().Add(2 * time.Minute)
	switch text {
	case "hủy", "hủy đi", "không", "thôi", "bỏ qua", "không đổi", "thôi không đổi":
		*m = voiceMenu{}
		return say("Đã hủy, em giữ nguyên cài đặt.")
	case "ok", "ô kê", "okie", "okay", "đồng ý", "đúng rồi", "xác nhận", "có", "ok em", "lưu đi", "anh đồng ý", "tôi đồng ý":
		if m.pending.ID != "" {
			kind := "voice"
			if m.style {
				kind = "style"
			}
			if err := store.SaveRobotPreference(ctx, device, agent, kind, m.pending.ID); err != nil {
				return say("Em chưa lưu được. Anh nói đồng ý để thử lại hoặc hủy nhé.")
			}
			choice := m.pending
			*m = voiceMenu{}
			return "Đã chuyển sang " + choice.Name + ".", kind, choice.ID
		}
	}
	if m.style {
		switch strings.TrimPrefix(text, "chọn ") {
		case "gia cát lượng", "một", "số một", "1":
			m.pending = types.RobotVoice{ID: "giacatluong", Name: "Gia Cát Lượng"}
		case "học sinh", "hai", "số hai", "2":
			m.pending = types.RobotVoice{ID: "hocsinh", Name: "Học sinh"}
		default:
			if cmd == "" {
				*m = voiceMenu{}
				return say("")
			}
			return say("Anh muốn chọn phong cách Gia Cát Lượng hay Học sinh?")
		}
	} else {
		m.pending = types.RobotVoice{}
		if choice := m.choose(text); choice.ID != "" {
			m.pending = choice
		} else if m.filter(text) || cmd != "" {
			if m.gender == "" && m.region == "" && !strings.Contains(cmd, "danh sách") && !strings.Contains(cmd, "liệt kê") && !strings.Contains(cmd, "có những") {
				m.filtered = nil // no numbers have been read yet
				return say("Anh muốn giọng nam hay nữ, miền Bắc, miền Trung hay miền Nam? Anh cũng có thể nói tên giọng hoặc nói đọc tất cả.")
			}
			if m.filtered == nil && m.gender == "" && m.region == "" {
				m.filter("")
			}
			return say(m.page())
		} else {
			switch text {
			case "tiếp", "tiếp theo", "đọc tiếp", "đọc tiếp đi", "nghe thêm":
				if m.offset+voicePageSize >= len(m.filtered) {
					return say("Đã hết nhóm này. Anh chọn tên, số hoặc nhóm khác nhé.")
				}
				m.offset += voicePageSize
			case "đọc lại", "đọc lại đi":
				if len(m.filtered) == 0 {
					return say("Anh chọn giọng nam hay nữ và miền nào?")
				}
			case "tất cả", "đọc tất cả", "liệt kê tất cả":
				m.gender, m.region = "", ""
				m.filter("")
			default:
				*m = voiceMenu{}
				return say("") // unrelated speech continues through normal chat
			}
			return say(m.page())
		}
	}
	return say("Anh chọn " + m.pending.Name + ". Nói đồng ý để lưu hoặc hủy nhé.")
}

func (m *voiceMenu) choose(text string) types.RobotVoice {
	for _, prefix := range []string{"anh ", "tôi ", "chọn ", "giọng ", "số ", "thứ "} {
		text = strings.TrimPrefix(text, prefix)
	}
	text = strings.TrimSuffix(text, " đi")
	for i, num := range []string{"một", "hai", "ba", "bốn", "năm"} {
		if (text == num || text == fmt.Sprint(i+1)) && m.offset+i < len(m.filtered) {
			return m.filtered[m.offset+i]
		}
	}
	for _, v := range m.all {
		if voiceText(v.Name) == text {
			return v
		}
	}
	return types.RobotVoice{}
}

func (m *voiceMenu) filter(text string) bool {
	for _, prefix := range []string{"anh ", "tôi ", "muốn ", "chọn "} {
		text = strings.TrimPrefix(text, prefix)
	}
	text = strings.TrimPrefix(text, "nói ")
	text = strings.TrimPrefix(text, "giọng ")
	text = strings.TrimSuffix(text, " đi")
	gender, region := "", ""
	switch text {
	case "nam", "nữ":
		gender = text
	case "miền bắc", "miền trung", "miền nam":
		region = strings.TrimPrefix(text, "miền ")
	default:
		for _, g := range []string{"nam", "nữ"} {
			for _, r := range []string{"bắc", "trung", "nam"} {
				if text == g+" miền "+r || text == g+" "+r || text == "miền "+r+" "+g {
					gender, region = g, r
				}
			}
		}
	}
	if gender == "" && region == "" && text != "" {
		return false
	}
	if gender != "" {
		m.gender, m.region = gender, ""
	}
	if region != "" {
		m.region = region
	}
	m.offset = 0
	m.filtered = nil
	for _, v := range m.all {
		g, r := voiceText(v.Gender), voiceText(v.Region)
		switch g {
		case "male":
			g = "nam"
		case "female":
			g = "nữ"
		}
		switch r {
		case "north":
			r = "bắc"
		case "central":
			r = "trung"
		case "south":
			r = "nam"
		}
		if (m.gender == "" || m.gender == g) && (m.region == "" || m.region == strings.TrimPrefix(r, "miền ")) {
			m.filtered = append(m.filtered, v)
		}
	}
	return gender != "" || region != ""
}

func (m *voiceMenu) page() string {
	if len(m.filtered) == 0 {
		return "Nhóm này chưa có giọng. Anh chọn nhóm khác nhé."
	}
	var lines []string
	end := min(m.offset+voicePageSize, len(m.filtered))
	for i, v := range m.filtered[m.offset:end] {
		lines = append(lines, fmt.Sprintf("%d, %s", i+1, v.Name))
	}
	suffix := "Anh chọn tên hoặc số nhé."
	if end < len(m.filtered) {
		suffix = "Anh chọn tên, số hoặc nói đọc tiếp nhé."
	}
	return strings.Join(lines, ". ") + ". " + suffix
}
