package aitools

import (
	"encoding/json"

	ai "github.com/SurryChen/cylism-ai-sdk-go"
)

const InvokePath = "/api/integrations/cylism-ai/v1/invoke"

const (
	AppStatus   = "application_status"
	AppPods     = "application_pods"
	AppReleases = "application_releases"
	Version     = 1
)

func catalog(exampleApplicationID uint) ([]ai.RegisteredTool, error) {
	definitions := []struct {
		name, title, description string
		timeout                  int
	}{
		{AppStatus, "应用运行状态", "查询已授权 Manager 应用的运行状态、副本数及最近发布摘要", 20},
		{AppPods, "应用 Pod 查询", "查询已授权 Manager 应用的 Pod 状态、就绪情况、异常原因及容器重启次数", 20},
		{AppReleases, "应用发布记录", "查询已授权 Manager 应用的最近十次发布状态", 15},
	}
	tools := make([]ai.RegisteredTool, 0, len(definitions))
	for _, definition := range definitions {
		schema, err := json.Marshal(map[string]any{
			"title": definition.title,
			"type":  "object",
			"properties": map[string]any{
				"application_id": map[string]any{
					"type":        "integer",
					"minimum":     1,
					"description": "填写已在 Manager 授权的应用 ID（正整数）。打开 Manager 应用详情，从地址中的 /applications/<ID> 获取。",
				},
			},
			"required":             []string{"application_id"},
			"additionalProperties": false,
			"examples":             []map[string]uint{{"application_id": exampleApplicationID}},
		})
		if err != nil {
			return nil, err
		}
		tools = append(tools, ai.RegisteredTool{
			Name: definition.name, Version: Version, Description: definition.description,
			InputSchema: schema, Access: "read", TimeoutSeconds: definition.timeout,
		})
	}
	return tools, nil
}
