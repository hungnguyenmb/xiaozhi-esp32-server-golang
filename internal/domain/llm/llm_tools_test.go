package llm

import (
	"context"
	"reflect"
	"testing"

	"github.com/cloudwego/eino/schema"
)

type stubMCPTool struct {
	name string
}

func (s stubMCPTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name: s.name,
		Desc: "desc-" + s.name,
	}, nil
}

func TestConvertMCPToolsToEinoToolsDeterministicOrder(t *testing.T) {
	mcpTools := map[string]interface{}{
		"zeta_tool":   stubMCPTool{name: "zeta_tool"},
		"alpha_tool":  stubMCPTool{name: "alpha_tool"},
		"music_play":  stubMCPTool{name: "music_play"},
		"weather_get": stubMCPTool{name: "weather_get"},
		"exit_chat":   stubMCPTool{name: "exit_chat"},
		"alarm_set":   stubMCPTool{name: "alarm_set"},
		"volume_set":  stubMCPTool{name: "volume_set"},
		"kb_search":   stubMCPTool{name: "kb_search"},
	}

	want := []string{
		"alarm_set",
		"alpha_tool",
		"exit_chat",
		"kb_search",
		"music_play",
		"volume_set",
		"weather_get",
		"zeta_tool",
	}

	for i := 0; i < 20; i++ {
		tools, err := ConvertMCPToolsToEinoTools(context.Background(), mcpTools)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		got := make([]string, 0, len(tools))
		for _, tool := range tools {
			got = append(got, tool.Name)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("iteration %d: got %v, want %v", i, got, want)
		}
	}
}
