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

func catalog() []ai.RegisteredTool {
	schema := json.RawMessage(`{"type":"object","properties":{"application_id":{"type":"integer","minimum":1}},"required":["application_id"],"additionalProperties":false}`)
	return []ai.RegisteredTool{
		{Name: AppStatus, Version: Version, Description: "查询已授权 Manager 应用的运行状态、副本数及最近发布摘要", InputSchema: schema, Access: "read", TimeoutSeconds: 20},
		{Name: AppPods, Version: Version, Description: "查询已授权 Manager 应用的 Pod 状态、就绪情况、异常原因及容器重启次数", InputSchema: schema, Access: "read", TimeoutSeconds: 20},
		{Name: AppReleases, Version: Version, Description: "查询已授权 Manager 应用的最近十次发布状态", InputSchema: schema, Access: "read", TimeoutSeconds: 15},
	}
}
