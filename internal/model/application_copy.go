package model

import "errors"

var ErrApplicationCopyConflict = errors.New("应用复制冲突")

// ApplicationCopy carries a checked snapshot into the atomic copy operation.
// TemplateCopies contain newly encrypted values and must never be serialized.
type ApplicationCopy struct {
	Source         Application
	Target         Environment
	Templates      []ApplicationDeploymentTemplate
	TemplateCopies []ApplicationDeploymentTemplate
	ManagedFiles   []ApplicationManagedFile
	OwnerID        uint
}
