package llm

import (
	"context"
	"sort"

	log "xiaozhi-esp32-server-golang/logger"

	"github.com/cloudwego/eino/schema"
)

// ConvertMCPToolsToEinoTools 将MCP工具转换为Eino ToolInfo格式
// 按工具名称稳定排序，避免 map 遍历随机顺序破坏 OpenAI / DeepSeek Prompt Caching 前缀。
func ConvertMCPToolsToEinoTools(ctx context.Context, mcpTools map[string]interface{}) ([]*schema.ToolInfo, error) {
	if len(mcpTools) == 0 {
		return nil, nil
	}

	toolNames := make([]string, 0, len(mcpTools))
	for toolName := range mcpTools {
		toolNames = append(toolNames, toolName)
	}
	sort.Strings(toolNames)

	einoTools := make([]*schema.ToolInfo, 0, len(toolNames))
	for _, toolName := range toolNames {
		mcpTool := mcpTools[toolName]
		// 尝试获取工具信息
		if invokableTool, ok := mcpTool.(interface {
			Info(context.Context) (*schema.ToolInfo, error)
		}); ok {
			toolInfo, err := invokableTool.Info(ctx)
			if err != nil {
				log.Errorf("获取工具 %s 信息失败: %v", toolName, err)
				continue
			}
			einoTools = append(einoTools, toolInfo)
		} else {
			log.Warnf("工具 %s 不支持Info接口，跳过转换", toolName)
		}
	}

	log.Infof("成功转换了 %d 个MCP工具为Eino工具", len(einoTools))
	return einoTools, nil
}
