package k8s

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func traefikUsesJSONAccessLogs(gateway *appsv1.Deployment) bool {
	for _, container := range gateway.Spec.Template.Spec.Containers {
		if container.Name != "traefik" {
			continue
		}
		enabled, jsonFormat := false, false
		for _, arg := range container.Args {
			switch {
			case strings.EqualFold(arg, "--accesslog"), strings.EqualFold(arg, "--accesslog=true"):
				enabled = true
			case strings.EqualFold(arg, "--accesslog.format=json"):
				jsonFormat = true
			case strings.HasPrefix(strings.ToLower(arg), "--accesslog.filepath="):
				return false
			}
		}
		return enabled && jsonFormat
	}
	return false
}

func (c *Client) verifyEnvironmentCopyTraffic(ctx context.Context, move ApplicationNamespaceMove, ingress *networkingv1.Ingress) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	gateway, err := c.environmentCopyPriorityGateway(ctx)
	if err != nil {
		return err
	}
	// Without JSON access logs the confirmation in the UI is the operator's
	// evidence. There is no need to change the cluster-wide logging settings.
	if !traefikUsesJSONAccessLogs(gateway) {
		return nil
	}
	if gateway.Spec.Selector == nil {
		return fmt.Errorf("无法确认 Traefik 的日志来源")
	}
	selector, err := metav1.LabelSelectorAsSelector(gateway.Spec.Selector)
	if err != nil {
		return err
	}
	pods, err := c.Clientset.CoreV1().Pods(gateway.Namespace).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
	if err != nil {
		return fmt.Errorf("无法读取 Traefik 副本: %w", err)
	}
	since, err := time.Parse(time.RFC3339Nano, ingress.Annotations[environmentCopyRoutedAtAnnotation])
	if err != nil {
		return fmt.Errorf("无法确认切流时间")
	}
	verified := int32(0)
	limit := int64(2000)
	for _, pod := range pods.Items {
		if pod.DeletionTimestamp != nil || !slices.ContainsFunc(pod.Status.Conditions, func(condition corev1.PodCondition) bool {
			return condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue
		}) {
			continue
		}
		raw, err := c.Clientset.CoreV1().Pods(gateway.Namespace).GetLogs(pod.Name, &corev1.PodLogOptions{
			Container: "traefik", SinceTime: &metav1.Time{Time: since}, TailLines: &limit,
		}).DoRaw(ctx)
		if err != nil {
			return fmt.Errorf("无法读取 Traefik 访问日志: %w", err)
		}
		if !environmentCopyTrafficObserved(raw, move.TargetNamespace, ingress, since) {
			return fmt.Errorf("Traefik 尚未记录所有目标入口的成功请求，请访问公开域名验证后重试接管")
		}
		verified++
	}
	if verified < desiredReplicas(gateway.Spec.Replicas) {
		return fmt.Errorf("尚未核对所有 Traefik 副本的访问日志")
	}
	return nil
}

func environmentCopyTrafficObserved(raw []byte, namespace string, ingress *networkingv1.Ingress, since time.Time) bool {
	var expected int
	for _, rule := range ingress.Spec.Rules {
		expected += len(rule.HTTP.Paths)
	}
	seen := map[string]bool{}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		var entry struct {
			StartUTC         time.Time
			RequestHost      string
			RequestPath      string
			RequestScheme    string
			ServiceName      string
			DownstreamStatus int
			OriginStatus     int
		}
		if json.Unmarshal(scanner.Bytes(), &entry) != nil || entry.StartUTC.Before(since) ||
			entry.DownstreamStatus < 200 || entry.DownstreamStatus >= 400 || entry.OriginStatus < 200 || entry.OriginStatus >= 400 {
			continue
		}
		requestPath, _, _ := strings.Cut(entry.RequestPath, "?")
		for _, rule := range ingress.Spec.Rules {
			if entry.RequestHost != rule.Host {
				continue
			}
			if slices.ContainsFunc(ingress.Spec.TLS, func(tls networkingv1.IngressTLS) bool { return slices.Contains(tls.Hosts, rule.Host) }) &&
				entry.RequestScheme != "https" {
				continue
			}
			for _, route := range rule.HTTP.Paths {
				backend := route.Backend.Service
				serviceName := fmt.Sprintf("%s-%s-%d@kubernetes", namespace, backend.Name, backend.Port.Number)
				if entry.ServiceName == serviceName && (requestPath == route.Path ||
					(*route.PathType == networkingv1.PathTypePrefix && strings.HasPrefix(requestPath, route.Path))) {
					seen[rule.Host+"/"+route.Path] = true
				}
			}
		}
		if len(seen) == expected {
			return expected > 0
		}
	}
	return false
}
