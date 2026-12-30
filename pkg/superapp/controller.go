package superapp

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
)

func (s *Server) Run(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		if err := s.Reconcile(ctx); err != nil {
			slog.Error("superapp reconciliation", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) Reconcile(ctx context.Context) error {
	namespaces, err := s.Client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{LabelSelector: Domain + "/enabled=true"})
	if err != nil {
		return err
	}
	for _, ns := range namespaces.Items {
		if ns.DeletionTimestamp != nil {
			continue
		}
		if err := s.reconcileNamespace(ctx, ns.Name); err != nil {
			slog.Error("namespace services", "namespace", ns.Name, "err", err)
		}
	}
	return s.reconcileNodes(ctx)
}

func (s *Server) reconcileNamespace(ctx context.Context, ns string) error {
	p, enabled, err := LoadPolicy(ctx, s.Client, ns)
	if err != nil || !enabled || p.Museum {
		return err
	}
	pods, err := s.Client.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	pending := 0
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.DeletionTimestamp != nil {
			continue
		}
		if pod.Status.Phase == corev1.PodPending {
			pending++
		}
		if p.Hiring && !strings.HasPrefix(pod.Name, "yanetes-lavka-") {
			if err := s.reconcileInterview(ctx, pod, p); err != nil {
				slog.Error("interview", "pod", pod.Name, "err", err)
			}
		}
		if p.Lavka {
			if err := s.delivery(ctx, pod, p); err != nil {
				slog.Error("delivery", "pod", pod.Name, "err", err)
			}
		}
	}
	if p.Plus {
		if err := s.creditPlus(ctx, ns, pods.Items); err != nil {
			return err
		}
	}
	if p.Taxi || p.Plus {
		multiplier, traffic := Demand(pending, len(pods.Items))
		if !p.Taxi {
			multiplier = 1
		}
		baseCPU, err := s.plusCPU(ctx, ns, p)
		if err != nil {
			return err
		}
		return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
			quotas := s.Client.CoreV1().ResourceQuotas(ns)
			q, err := quotas.Get(ctx, "yanetes-demand", metav1.GetOptions{})
			fresh := apierrors.IsNotFound(err)
			if fresh {
				q = &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: "yanetes-demand", Namespace: ns, Labels: map[string]string{Domain + "/owned": "true"}}}
			} else if err != nil {
				return err
			}
			if !fresh && q.Labels[Domain+"/owned"] != "true" {
				return fmt.Errorf("quota yanetes-demand belongs to another owner")
			}
			hard := corev1.ResourceList{corev1.ResourceRequestsCPU: EffectiveCPU(baseCPU, multiplier), corev1.ResourcePods: *resource.NewQuantity(p.BasePods, resource.DecimalSI)}
			annotations := map[string]string{Domain + "/demand": fmt.Sprintf("%.2f", multiplier), Domain + "/traffic": fmt.Sprint(traffic)}
			if reflect.DeepEqual(q.Spec.Hard, hard) && reflect.DeepEqual(q.Annotations, annotations) {
				return nil
			}
			q.Spec.Hard, q.Annotations = hard, annotations
			if fresh {
				_, err = quotas.Create(ctx, q, metav1.CreateOptions{})
			} else {
				_, err = quotas.Update(ctx, q, metav1.UpdateOptions{})
			}
			return err
		})
	}
	quota, err := s.Client.CoreV1().ResourceQuotas(ns).Get(ctx, "yanetes-demand", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if quota.Labels[Domain+"/owned"] == "true" {
		return s.Client.CoreV1().ResourceQuotas(ns).Delete(ctx, quota.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &quota.UID, ResourceVersion: &quota.ResourceVersion}})
	}
	return nil
}

func (s *Server) annotatePod(ctx context.Context, pod *corev1.Pod, key, value string) error {
	if pod.Annotations[key] == value {
		return nil
	}
	b, _ := json.Marshal(map[string]any{"metadata": map[string]any{"uid": pod.UID, "annotations": map[string]string{key: value}}})
	_, err := s.Client.CoreV1().Pods(pod.Namespace).Patch(ctx, pod.Name, types.MergePatchType, b, metav1.PatchOptions{})
	return err
}

func (s *Server) reconcileInterview(ctx context.Context, pod *corev1.Pod, p Policy) error {
	var current Interview
	_ = json.Unmarshal([]byte(pod.Annotations[Domain+"/interview"]), &current)
	next := NextInterview(current, p, s.Now(), false, false, pod.Annotations[Domain+"/team"])
	if !reflect.DeepEqual(current, next) {
		b, _ := json.Marshal(next)
		if err := s.annotatePod(ctx, pod, Domain+"/interview", string(b)); err != nil {
			return err
		}
	}
	if next.Stage == "Algorithms" && pod.Status.Phase == corev1.PodRunning && pod.Status.PodIP != "" {
		s.startTank(ctx, pod, p, next)
	}
	status := corev1.ConditionFalse
	if next.Stage == "Hired" {
		status = corev1.ConditionTrue
	}
	completed := map[string]int{"AdvancedCode": 1, "Architecture": 2, "TeamMatching": 3, "Hired": 4}[next.Stage]
	for i, gate := range InterviewGates[:4] {
		passed := corev1.ConditionFalse
		if completed > i {
			passed = corev1.ConditionTrue
		}
		if err := s.podCondition(ctx, pod, gate, passed, next.Stage, next.Reason); err != nil {
			return err
		}
	}
	return s.podCondition(ctx, pod, HiringGate, status, next.Stage, next.Reason)
}

func (s *Server) startTank(ctx context.Context, pod *corev1.Pod, p Policy, interview Interview) {
	key := string(pod.UID)
	s.mu.Lock()
	if s.jobs[key] {
		s.mu.Unlock()
		return
	}
	s.jobs[key] = true
	s.mu.Unlock()
	copy := pod.DeepCopy()
	go func() {
		defer func() { s.mu.Lock(); delete(s.jobs, key); s.mu.Unlock() }()
		select {
		case s.tankSlots <- struct{}{}:
			defer func() { <-s.tankSlots }()
		case <-ctx.Done():
			return
		}
		result := TankResult{Error: "Tank runner is not configured"}
		if s.Tank != nil {
			result = s.Tank(ctx, copy)
		}
		interview = NextInterview(interview, p, s.Now(), true, result.Passed, "")
		interview.TankReport = result.Report
		if result.Error != "" {
			interview.Reason = result.Error
		}
		b, _ := json.Marshal(interview)
		if err := s.annotatePod(ctx, copy, Domain+"/interview", string(b)); err != nil && !apierrors.IsNotFound(err) {
			slog.Error("save Tank result", "pod", copy.Name, "err", err)
		}
	}()
}

func (s *Server) podCondition(ctx context.Context, pod *corev1.Pod, kind corev1.PodConditionType, status corev1.ConditionStatus, reason, message string) error {
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		current, err := s.Client.CoreV1().Pods(pod.Namespace).Get(ctx, pod.Name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if current.UID != pod.UID {
			return fmt.Errorf("pod was replaced")
		}
		condition := corev1.PodCondition{Type: kind, Status: status, Reason: reason, Message: message, LastTransitionTime: metav1.NewTime(s.Now())}
		found := false
		for i, c := range current.Status.Conditions {
			if c.Type != kind {
				continue
			}
			if c.Status == status && c.Reason == reason && c.Message == message {
				return nil
			}
			if c.Status == status {
				condition.LastTransitionTime = c.LastTransitionTime
			}
			current.Status.Conditions[i], found = condition, true
		}
		if !found {
			current.Status.Conditions = append(current.Status.Conditions, condition)
		}
		_, err = s.Client.CoreV1().Pods(pod.Namespace).UpdateStatus(ctx, current, metav1.UpdateOptions{})
		return err
	})
}

func (s *Server) delivery(ctx context.Context, pod *corev1.Pod, p Policy) error {
	if strings.HasPrefix(pod.Annotations[Domain+"/delivery"], "Delivered in ") {
		return nil
	}
	elapsed := s.Now().Sub(pod.CreationTimestamp.Time).Seconds()
	started := time.Time{}
	for _, expected := range pod.Spec.Containers {
		containerStarted := time.Time{}
		for _, status := range pod.Status.ContainerStatuses {
			if status.Name != expected.Name {
				continue
			}
			if status.State.Running != nil {
				containerStarted = status.State.Running.StartedAt.Time
			}
			if status.State.Terminated != nil {
				containerStarted = status.State.Terminated.StartedAt.Time
			}
		}
		if containerStarted.IsZero() {
			started = time.Time{}
			break
		}
		if containerStarted.After(started) {
			started = containerStarted
		}
	}
	message := "On the way"
	if !started.IsZero() {
		elapsed = started.Sub(pod.CreationTimestamp.Time).Seconds()
		message = fmt.Sprintf("Delivered in %.1fs", elapsed)
	}
	if elapsed > p.StartDeadlineSeconds {
		message = fmt.Sprintf("Late: %.1fs against %.1fs promise", elapsed, p.StartDeadlineSeconds)
	}
	if started.IsZero() && elapsed <= p.StartDeadlineSeconds {
		return nil
	}
	if started.IsZero() && strings.HasPrefix(pod.Annotations[Domain+"/delivery"], "Late:") {
		return nil
	}
	return s.annotatePod(ctx, pod, Domain+"/delivery", message)
}

// Nodes enrolled by ya receive an interview taint. A real HTTP candidate runs on
// each selected node; its Tank report and hiring gates decide when that taint lifts.
func (s *Server) reconcileNodes(ctx context.Context) error {
	nodes, err := s.Client.CoreV1().Nodes().List(ctx, metav1.ListOptions{LabelSelector: Domain + "/interview=true"})
	if err != nil {
		return err
	}
	for _, node := range nodes.Items {
		name := "interview-" + node.Name
		pod, err := s.Client.CoreV1().Pods(SystemNamespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			pod = &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: SystemNamespace, Labels: map[string]string{Domain + "/owned": "true"}, Annotations: map[string]string{Domain + "/team": node.Annotations[Domain+"/team"]}},
				Spec: corev1.PodSpec{NodeName: node.Name, Containers: []corev1.Container{{Name: "candidate", Image: "registry.k8s.io/e2e-test-images/agnhost:2.57", Args: []string{"netexec", "--http-port=8080"}, Ports: []corev1.ContainerPort{{ContainerPort: 8080}}}}}}
			pod, err = s.Client.CoreV1().Pods(SystemNamespace).Create(ctx, pod, metav1.CreateOptions{})
		}
		if err != nil {
			return err
		}
		if team := node.Annotations[Domain+"/team"]; pod.Annotations[Domain+"/team"] != team {
			if err := s.annotatePod(ctx, pod, Domain+"/team", team); err != nil {
				return err
			}
			if pod.Annotations == nil {
				pod.Annotations = map[string]string{}
			}
			pod.Annotations[Domain+"/team"] = team
		}
		p := DefaultPolicy()
		p.Hiring = true
		if seconds := node.Annotations[Domain+"/stage-seconds"]; seconds != "" {
			_, _ = fmt.Sscan(seconds, &p.StageSeconds)
		}
		if err := s.reconcileInterview(ctx, pod, p); err != nil {
			return err
		}
		var state Interview
		_ = json.Unmarshal([]byte(pod.Annotations[Domain+"/interview"]), &state)
		if node.Annotations[Domain+"/interview-state"] != state.Stage {
			b, _ := json.Marshal(map[string]any{"metadata": map[string]any{"uid": node.UID, "annotations": map[string]string{Domain + "/interview-state": state.Stage, Domain + "/tank-report": state.TankReport}}})
			if _, err := s.Client.CoreV1().Nodes().Patch(ctx, node.Name, types.MergePatchType, b, metav1.PatchOptions{}); err != nil {
				return err
			}
		}
		if state.Stage == "Hired" {
			taints := make([]corev1.Taint, 0, len(node.Spec.Taints))
			for _, t := range node.Spec.Taints {
				if t.Key != Domain+"/interview" {
					taints = append(taints, t)
				}
			}
			if len(taints) != len(node.Spec.Taints) {
				b, _ := json.Marshal(map[string]any{"spec": map[string]any{"taints": taints}, "metadata": map[string]any{"resourceVersion": node.ResourceVersion}})
				if _, err := s.Client.CoreV1().Nodes().Patch(ctx, node.Name, types.MergePatchType, b, metav1.PatchOptions{}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
