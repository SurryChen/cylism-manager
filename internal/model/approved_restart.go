package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
)

var ErrApprovedRestartStale = errors.New("审批后应用、发布状态或授权已变更，请重新预览")
var ErrApprovedRestartConflict = errors.New("审批编号已用于其他发布")

// ApprovedRestart records the authorization provenance without storing a bearer
// credential or anything from the rendered deployment configuration.
type ApprovedRestart struct {
	Source, OperationID, RunID, Approver                        string
	OperationKey, RequestDigest, PreviewBinding, SettingsDigest string
}

func ApprovalDigest(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// RestartBinding identifies the state Manager presented for human approval.
func RestartBinding(app *Application, template *ApplicationDeploymentTemplate, active *Release, settingsDigest string) string {
	snapshot, _ := json.Marshal(struct {
		ApplicationID, ProjectID, OwningProjectID, EnvironmentID, ClusterID uint
		Application, Environment, Namespace, WorkloadKind                   string
		TemplateID, TemplateRevision, ReleaseID                             uint
		TemplateDigest, Image, Version, SettingsDigest                      string
	}{
		app.ID, app.ProjectID, app.OwningProjectID(), app.EnvironmentID, app.Environment.ClusterID,
		app.Name, app.Environment.Name, app.Environment.Namespace, app.WorkloadKind,
		template.ID, template.Revision, active.ID,
		ApprovalDigest(template.Spec + "\x00" + template.EncryptedSecrets), active.Image, active.Version, settingsDigest,
	})
	return ApprovalDigest(string(snapshot))
}
