package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	log "xiaozhi-esp32-server-golang/logger"
)

const localMcpMusicControlToolName = "control_music_playback"

func init() {
	if err := RegisterLocalMcpFunc(
		localMcpMusicControlToolName,
		"Sử dụng khi người dùng muốn điều khiển nhạc hoặc âm thanh đang phát trên thiết bị (tiếp tục phát, tạm dừng, dừng phát, bài trước, bài tiếp theo, phát danh sách phát, thêm vào danh sách phát). Không dùng công cụ này khi người dùng muốn tìm hoặc phát một bài hát mới.",
		MusicPlaybackControlParams{},
		musicPlaybackControlHandler,
	); err != nil {
		log.Errorf("注册媒体控制本地MCP工具失败: %v", err)
	}
}

func musicPlaybackControlHandler(ctx context.Context, argumentsInJSON string) (string, error) {
	log.Infof("执行媒体控制工具, args=%s", argumentsInJSON)

	var params MusicPlaybackControlParams
	if argumentsInJSON != "" {
		if err := json.Unmarshal([]byte(argumentsInJSON), &params); err != nil {
			response := NewErrorResponse(localMcpMusicControlToolName, "Không thể phân tích tham số", "PARSE_ERROR", "Vui lòng kiểm tra định dạng tham số action")
			return response.ToJSON()
		}
	}

	chatSessionOperatorValue := ctx.Value("chat_session_operator")
	if chatSessionOperatorValue == nil {
		return "", fmt.Errorf("从context中未找到chat_session_operator")
	}

	chatSessionOperator, ok := chatSessionOperatorValue.(ChatSessionOperator)
	if !ok {
		return "", fmt.Errorf("从context中获取的chat_session_operator不是ChatSessionOperator类型")
	}

	result, err := chatSessionOperator.LocalMcpControlMusicPlayback(ctx, &params)
	if err != nil {
		log.Errorf("媒体控制失败: %v", err)
		response := NewErrorResponse(localMcpMusicControlToolName, fmt.Sprintf("Điều khiển phát nhạc thất bại: %v", err), "MEDIA_CONTROL_FAILED", "Vui lòng kiểm tra trạng thái phát hiện tại và thử lại")
		return response.ToJSON()
	}
	if result == nil {
		result = &MusicPlaybackControlResult{
			Action:          normalizeMusicPlaybackAction(params.Action),
			Status:          "unknown",
			SilenceResponse: true,
		}
	}

	action := normalizeMusicPlaybackAction(params.Action)
	if result != nil && result.Action != "" {
		action = result.Action
	}

	response := NewActionResponse(
		localMcpMusicControlToolName,
		action,
		buildMusicPlaybackControlMessage(result),
		result.Status,
		false,
	)
	response.NoFurtherResponse = result.SilenceResponse
	response.SilenceLLM = result.SilenceResponse
	response.Metadata = buildMusicPlaybackControlMetadata(result)

	return response.ToJSON()
}

func buildMusicPlaybackControlMessage(result *MusicPlaybackControlResult) string {
	if result == nil {
		return "Đã hoàn tất điều khiển phát nhạc"
	}

	switch result.Action {
	case "resume":
		if result.CurrentTitle != "" {
			return fmt.Sprintf("Đã tiếp tục phát: %s", result.CurrentTitle)
		}
		return "Đã tiếp tục phát"
	case "pause":
		if result.CurrentTitle != "" {
			return fmt.Sprintf("Đã tạm dừng: %s", result.CurrentTitle)
		}
		return "Đã tạm dừng phát"
	case "stop":
		if result.CurrentTitle != "" {
			return fmt.Sprintf("Đã dừng phát: %s", result.CurrentTitle)
		}
		return "Đã dừng phát"
	case "prev":
		if result.CurrentTitle != "" {
			return fmt.Sprintf("Đã chuyển về bài trước: %s", result.CurrentTitle)
		}
		return "Đã chuyển về bài trước"
	case "next":
		if result.CurrentTitle != "" {
			return fmt.Sprintf("Đã chuyển sang bài tiếp theo: %s", result.CurrentTitle)
		}
		return "Đã chuyển sang bài tiếp theo"
	case "play_playlist":
		if result.CurrentTitle != "" {
			return fmt.Sprintf("Đã bắt đầu phát danh sách phát: %s", result.CurrentTitle)
		}
		return "Đã bắt đầu phát danh sách phát"
	case "enqueue_current":
		if result.AddedTitle != "" {
			return fmt.Sprintf("Đã thêm bài đang phát vào danh sách phát: %s", result.AddedTitle)
		}
		return "Đã thêm bài đang phát vào danh sách phát"
	default:
		return "Đã hoàn tất điều khiển phát nhạc"
	}
}

func buildMusicPlaybackControlMetadata(result *MusicPlaybackControlResult) map[string]string {
	if result == nil {
		return nil
	}

	metadata := map[string]string{
		"action":          result.Action,
		"status":          result.Status,
		"current_title":   result.CurrentTitle,
		"current_index":   strconv.Itoa(result.CurrentIndex),
		"playlist_length": strconv.Itoa(result.PlaylistLength),
		"current_source":  result.CurrentSource,
		"position_ms":     strconv.FormatInt(result.PositionMs, 10),
	}
	if result.AddedTitle != "" {
		metadata["added_title"] = result.AddedTitle
	}
	return metadata
}
