package k8s

import (
	"context"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// CheckApplicationNamespaceParallel verifies that the source can keep serving
// while a complete target replica is started alongside it.
func (c *Client) CheckApplicationNamespaceParallel(ctx context.Context, move ApplicationNamespaceMove, plan *ApplicationNamespaceMaintenancePlan) error {
	if plan == nil || plan.Kind != "deployment" || len(plan.Claims) != 0 {
		return fmt.Errorf("%w: 并行迁移仅支持无本地卷的 Deployment", ErrNamespaceMoveNeedsMaintenance)
	}
	source, err := c.sourceNamespaceMaintenanceWorkload(ctx, move, plan)
	if err != nil {
		return err
	}
	if source.dep == nil {
		return fmt.Errorf("%w: 并行迁移仅支持 Deployment", ErrNamespaceMoveNeedsMaintenance)
	}
	if source.replicas == nil || *source.replicas != plan.Replicas {
		return fmt.Errorf("%w: 源工作负载需要保持运行", ErrNamespaceMoveNeedsMaintenance)
	}
	return validateNamespaceMoveDeployment(source.dep)
}

// StartApplicationNamespaceParallel starts the prepared target while leaving
// the source replicas running. Routes stay on the source until switching.
func (c *Client) StartApplicationNamespaceParallel(ctx context.Context, move ApplicationNamespaceMove, plan *ApplicationNamespaceMaintenancePlan, marker string) error {
	source, err := c.sourceNamespaceMaintenanceWorkload(ctx, move, plan)
	if err != nil {
		return err
	}
	if source.replicas == nil || *source.replicas != plan.Replicas {
		return fmt.Errorf("并行迁移期间源工作负载必须保持运行")
	}
	if err := c.prepareNamespaceMoveResources(ctx, move, source, plan, marker, false); err != nil {
		return err
	}
	target, err := c.targetNamespaceMaintenanceWorkload(ctx, move, source, plan, marker)
	if err != nil {
		return err
	}
	if target.replicas == nil {
		return fmt.Errorf("目标工作负载副本数无法确认")
	}
	if *target.replicas == plan.Replicas {
		return nil
	}
	return c.scaleNamespaceMaintenanceWorkload(ctx, target, plan.Replicas)
}

// CheckApplicationNamespaceTargetReady verifies the target without requiring
// the source to be stopped, so it is usable by both migration modes.
func (c *Client) CheckApplicationNamespaceTargetReady(ctx context.Context, move ApplicationNamespaceMove, plan *ApplicationNamespaceMaintenancePlan, marker string) (bool, error) {
	source, err := c.sourceNamespaceMaintenanceWorkload(ctx, move, plan)
	if err != nil {
		return false, err
	}
	target, err := c.targetNamespaceMaintenanceWorkload(ctx, move, source, plan, marker)
	if err != nil {
		return false, err
	}
	service, err := c.Clientset.CoreV1().Services(move.TargetNamespace).Get(ctx, move.Name, metav1.GetOptions{})
	if err != nil {
		return false, err
	}
	if err := checkNamespaceMoveResource(service, nil, marker); err != nil {
		return false, err
	}
	return c.namespaceMaintenanceReady(ctx, move, target, plan)
}

// StopApplicationNamespaceSource is used by parallel migrations at adoption
// and is idempotent for the already stopped maintenance-mode source.
func (c *Client) StopApplicationNamespaceSource(ctx context.Context, move ApplicationNamespaceMove, plan *ApplicationNamespaceMaintenancePlan, marker string) error {
	source, err := c.sourceNamespaceMaintenanceWorkload(ctx, move, plan)
	if err != nil {
		return err
	}
	if source.replicas == nil {
		return fmt.Errorf("源工作负载副本数无法确认")
	}
	if *source.replicas == 0 {
		return nil
	}
	if *source.replicas != plan.Replicas {
		return fmt.Errorf("源工作负载副本数自预检后已变更")
	}
	if err := c.scaleNamespaceMaintenanceWorkload(ctx, source, 0); err != nil {
		return err
	}
	return c.waitNamespaceMaintenanceStopped(ctx, source)
}
