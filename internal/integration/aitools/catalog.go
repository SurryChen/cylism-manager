package aitools

import (
	"encoding/json"

	ai "github.com/SurryChen/cylism-ai-sdk-go"
)

const InvokePath = "/api/integrations/cylism-ai/v1/invoke"

const (
	AppStatus     = "application_status"
	AppPods       = "application_pods"
	AppReleases   = "application_releases"
	AppRestart    = "application_restart"
	ReleaseStatus = "release_status"
	Version       = 1
)

func catalog(settings Settings) ([]ai.RegisteredTool, error) {
	type definition struct {
		name, title, description string
		timeout                  int
		exampleID                uint
		access                   string
	}
	definitions := []definition{
		{AppStatus, "应用运行状态", "查询已授权 Manager 应用的运行状态、副本数及最近发布摘要", 20, settings.ApplicationIDs[0], "read"},
		{AppPods, "应用 Pod 查询", "查询已授权 Manager 应用的 Pod 状态、就绪情况、异常原因及容器重启次数", 20, settings.ApplicationIDs[0], "read"},
		{AppReleases, "应用发布记录", "查询已授权 Manager 应用的最近十次发布状态", 15, settings.ApplicationIDs[0], "read"},
		{ReleaseStatus, "查询发布状态", "按应用和发布 ID 查询发布进度及结果", 15, settings.ApplicationIDs[0], "read"},
	}
	if len(settings.RestartApplicationIDs) > 0 && settings.ApprovalPublicKey != "" {
		definitions = append(definitions, definition{AppRestart, "滚动重启应用", "请求滚动重启已授权的 Manager 应用。需要管理员审批，执行使用最近成功发布的镜像和当前默认上线模板，不运行数据库迁移。返回发布 ID 后可查询发布状态", 60, settings.RestartApplicationIDs[0], "write"})
	}
	tools := make([]ai.RegisteredTool, 0, len(definitions))
	for _, definition := range definitions {
		properties := map[string]any{
			"application_id": map[string]any{
				"type": "integer", "minimum": 1,
				"description": "填写已在 Manager 授权的应用 ID（正整数）。打开 Manager 应用详情，从地址中的 /applications/<ID> 获取。",
			},
		}
		required := []string{"application_id"}
		example := map[string]uint{"application_id": definition.exampleID}
		if definition.name == ReleaseStatus {
			properties["release_id"] = map[string]any{
				"type": "integer", "minimum": 1,
				"description": "填写工具返回的发布 ID，也可从 Manager 发布详情的 URL 获取。",
			}
			required = append(required, "release_id")
			example["release_id"] = 42
		}
		schema, err := json.Marshal(map[string]any{
			"title": definition.title, "type": "object", "properties": properties,
			"required": required, "additionalProperties": false, "examples": []map[string]uint{example},
		})
		if err != nil {
			return nil, err
		}
		tools = append(tools, ai.RegisteredTool{
			Name: definition.name, Version: Version, Description: definition.description,
			InputSchema: schema, Access: definition.access, TimeoutSeconds: definition.timeout,
		})
	}
	return tools, nil
}
