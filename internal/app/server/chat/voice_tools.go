package chat

import (
	"context"
	"encoding/json"
	"strings"

	mcp "xiaozhi-esp32-server-golang/internal/domain/mcp"
)

type voiceToolKey struct{}

type voiceListParams struct {
	Gender string `json:"gender,omitempty" description:"nam hoặc nữ, bỏ trống nếu không lọc"`
	Region string `json:"region,omitempty" description:"bắc, trung hoặc nam, bỏ trống nếu không lọc"`
}

type voiceNameParams struct {
	Name string `json:"name" description:"Tên đầy đủ của giọng hoặc phong cách được chọn" required:"true"`
}

// Only start a menu or propose a choice. Never pass a tool argument as a
// standalone confirmation: only a subsequent user turn can persist a change.
func voiceToolHandler(name string) mcp.LocalToolHandler {
	return func(ctx context.Context, args string) (string, error) {
		run, ok := ctx.Value(voiceToolKey{}).(func(context.Context, string) string)
		if !ok {
			return NewErrorResponse(name, "Không có phiên robot.", "NO_SESSION", "").ToJSON()
		}
		cmd := ""
		switch name {
		case "list_voices":
			var p voiceListParams
			if args == "" {
				args = "{}"
			}
			if json.Unmarshal([]byte(args), &p) == nil {
				g := voiceText(p.Gender)
				r := strings.TrimPrefix(voiceText(p.Region), "miền ")
				if (g == "" || g == "nam" || g == "nữ") && (r == "" || r == "bắc" || r == "trung" || r == "nam") {
					cmd = "danh sách giọng " + g
					if r != "" {
						cmd += " miền " + r
					}
				}
			}
		case "change_voice", "change_style":
			var p voiceNameParams
			if json.Unmarshal([]byte(args), &p) == nil && voiceText(p.Name) != "" {
				cmd = "đổi giọng " + p.Name
				if name == "change_style" {
					cmd = "đổi phong cách " + p.Name
				}
			}
		}
		if cmd == "" {
			return NewErrorResponse(name, "Thông tin lựa chọn không hợp lệ.", "INVALID_ARGUMENT", "").ToJSON()
		}
		reply := run(ctx, cmd)
		if reply == "" {
			return NewErrorResponse(name, "Phiên này chưa hỗ trợ chọn giọng.", "UNAVAILABLE", "").ToJSON()
		}
		return NewContentResponse(name, nil, reply).ToJSON()
	}
}
