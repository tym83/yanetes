package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	authnv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/util/retry"

	"github.com/tym83/yanetes/pkg/superapp"
)

func (a *app) savePolicy(p superapp.Policy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		maps := a.client.CoreV1().ConfigMaps(a.namespace)
		old, err := maps.Get(a.ctx, superapp.PolicyName, metav1.GetOptions{})
		cm := superapp.PolicyMap(a.namespace, p)
		if apierrors.IsNotFound(err) {
			_, err = maps.Create(a.ctx, cm, metav1.CreateOptions{})
			return err
		}
		if err != nil {
			return err
		}
		cm.ResourceVersion = old.ResourceVersion
		_, err = maps.Update(a.ctx, cm, metav1.UpdateOptions{})
		return err
	})
}

func (a *app) policy(action string, args []string) error {
	p := superapp.DefaultPolicy()
	if action == "policy" {
		loaded, _, err := superapp.LoadPolicy(a.ctx, a.client, a.namespace)
		if err != nil {
			return err
		}
		p = loaded
	}
	flags := flag.NewFlagSet(action, flag.ContinueOnError)
	features := flags.String("features", "hiring,search,taxi,lavka,tracker,captcha", "comma-separated services to enable")
	flags.StringVar(&p.Owner, "owner", p.Owner, "owner's Kubernetes username")
	flags.Float64Var(&p.StageSeconds, "stage-seconds", p.StageSeconds, "minimum time per interview stage")
	flags.Float64Var(&p.MonthSeconds, "month-seconds", p.MonthSeconds, "seconds per month of interview backoff")
	flags.StringVar(&p.BaseCPU, "cpu", p.BaseCPU, "CPU budget before demand pricing")
	flags.Int64Var(&p.BasePods, "pods", p.BasePods, "pod budget")
	flags.Float64Var(&p.RateLimit, "rps", p.RateLimit, "requests per account per second before captcha")
	flags.IntVar(&p.Burst, "burst", p.Burst, "requests allowed in a burst")
	flags.Float64Var(&p.StartDeadlineSeconds, "delivery-seconds", p.StartDeadlineSeconds, "Lavka start promise")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if action == "enable" {
		for _, f := range strings.Split(*features, ",") {
			switch f {
			case "hiring":
				p.Hiring = true
			case "search":
				p.Search = true
			case "taxi":
				p.Taxi = true
			case "lavka":
				p.Lavka = true
			case "tracker":
				p.Tracker = true
			case "captcha":
				p.Captcha = true
			case "plus":
				p.Plus = true
			case "", "none":
			default:
				return fmt.Errorf("unknown service %s", f)
			}
		}
	}
	if p.Owner == "" {
		review, err := a.client.AuthenticationV1().SelfSubjectReviews().Create(a.ctx, &authnv1.SelfSubjectReview{}, metav1.CreateOptions{})
		if err != nil {
			return err
		}
		p.Owner = review.Status.UserInfo.Username
	}
	if _, err := a.client.CoreV1().Namespaces().Get(a.ctx, a.namespace, metav1.GetOptions{}); apierrors.IsNotFound(err) {
		if _, err := a.client.CoreV1().Namespaces().Create(a.ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: a.namespace}}, metav1.CreateOptions{}); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if err := a.savePolicy(p); err != nil {
		return err
	}
	patch, _ := json.Marshal(map[string]any{"metadata": map[string]any{"labels": map[string]string{superapp.Domain + "/enabled": "true"}}})
	if _, err := a.client.CoreV1().Namespaces().Patch(a.ctx, a.namespace, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(p, "", "  ")
	fmt.Printf("%s services:\n%s\n", a.namespace, data)
	return nil
}

func (a *app) disable() error {
	patch, _ := json.Marshal(map[string]any{"metadata": map[string]any{"labels": map[string]any{superapp.Domain + "/enabled": nil}}})
	_, err := a.client.CoreV1().Namespaces().Patch(a.ctx, a.namespace, types.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return err
	}
	pods, err := a.client.CoreV1().Pods(a.namespace).List(a.ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	for _, pod := range pods.Items {
		err := retry.RetryOnConflict(retry.DefaultBackoff, func() error {
			current, err := a.client.CoreV1().Pods(a.namespace).Get(a.ctx, pod.Name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			changed := false
			for _, gate := range current.Spec.ReadinessGates {
				if !strings.HasPrefix(string(gate.ConditionType), superapp.Domain+"/") {
					continue
				}
				condition := corev1.PodCondition{Type: gate.ConditionType, Status: corev1.ConditionTrue, Reason: "ServicesDisabled", LastTransitionTime: metav1.Now()}
				found := false
				for i, c := range current.Status.Conditions {
					if c.Type == gate.ConditionType {
						current.Status.Conditions[i] = condition
						found = true
					}
				}
				if !found {
					current.Status.Conditions = append(current.Status.Conditions, condition)
				}
				changed = true
			}
			if changed {
				_, err = a.client.CoreV1().Pods(a.namespace).UpdateStatus(a.ctx, current, metav1.UpdateOptions{})
			}
			return err
		})
		if err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	q, err := a.client.CoreV1().ResourceQuotas(a.namespace).Get(a.ctx, "yanetes-demand", metav1.GetOptions{})
	if err == nil && q.Labels[superapp.Domain+"/owned"] == "true" {
		err = a.client.CoreV1().ResourceQuotas(a.namespace).Delete(a.ctx, q.Name, metav1.DeleteOptions{})
	}
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	fmt.Println("Services disabled; interview gates released and the owned demand quota removed for", a.namespace)
	return nil
}

func (a *app) approve(args []string) error {
	if err := require(args, 1, "approve QUEUE-123"); err != nil {
		return err
	}
	if !superapp.ValidTicket(args[0]) {
		return fmt.Errorf("ticket must have QUEUE-123 format")
	}
	p, _, err := superapp.LoadPolicy(a.ctx, a.client, a.namespace)
	if err != nil {
		return err
	}
	err = retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		maps := a.client.CoreV1().ConfigMaps(a.namespace)
		cm, err := maps.Get(a.ctx, "yanetes-tickets", metav1.GetOptions{})
		fresh := apierrors.IsNotFound(err)
		if fresh {
			cm = &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "yanetes-tickets", Namespace: a.namespace}}
		} else if err != nil {
			return err
		}
		if cm.Data == nil {
			cm.Data = map[string]string{}
		}
		cm.Data[args[0]] = p.Owner
		if fresh {
			_, err = maps.Create(a.ctx, cm, metav1.CreateOptions{})
		} else {
			_, err = maps.Update(a.ctx, cm, metav1.UpdateOptions{})
		}
		return err
	})
	if err == nil {
		fmt.Printf("%s approved by the service owner %s\n", args[0], p.Owner)
	}
	return err
}

func (a *app) apply(args []string) error {
	flags := flag.NewFlagSet("apply", flag.ContinueOnError)
	file := flags.String("f", "", "manifest file")
	ticket := flags.String("ticket", "", "approved Tracker ticket")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *file == "" {
		return fmt.Errorf("apply requires -f FILE")
	}
	input, err := os.Open(*file)
	if err != nil {
		return err
	}
	defer input.Close()
	decoder := yaml.NewYAMLOrJSONDecoder(input, 4096)
	var out bytes.Buffer
	for {
		var obj map[string]any
		err := decoder.Decode(&obj)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if len(obj) == 0 {
			continue
		}
		if *ticket != "" {
			u := &unstructured.Unstructured{Object: obj}
			annotations := u.GetAnnotations()
			if annotations == nil {
				annotations = map[string]string{}
			}
			annotations[superapp.Domain+"/ticket"] = *ticket
			u.SetAnnotations(annotations)
			if _, found, _ := unstructured.NestedMap(obj, "spec", "template"); found {
				_ = unstructured.SetNestedField(obj, *ticket, "spec", "template", "metadata", "annotations", superapp.Domain+"/ticket")
			}
			if _, found, _ := unstructured.NestedMap(obj, "spec", "jobTemplate"); found {
				_ = unstructured.SetNestedField(obj, *ticket, "spec", "jobTemplate", "metadata", "annotations", superapp.Domain+"/ticket")
				_ = unstructured.SetNestedField(obj, *ticket, "spec", "jobTemplate", "spec", "template", "metadata", "annotations", superapp.Domain+"/ticket")
			}
		}
		if err := json.NewEncoder(&out).Encode(obj); err != nil {
			return err
		}
	}
	return a.kubectl(&out, "apply", "-f", "-")
}

func (a *app) team(args []string) error {
	if err := require(args, 2, "team POD TEAM"); err != nil {
		return err
	}
	patch, _ := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]string{superapp.Domain + "/team": args[1]}}})
	_, err := a.client.CoreV1().Pods(a.namespace).Patch(a.ctx, args[0], types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}

func (a *app) museum(args []string) error {
	if err := require(args, 1, "museum on|off"); err != nil {
		return err
	}
	if args[0] != "on" && args[0] != "off" {
		return fmt.Errorf("expected on or off")
	}
	p, _, err := superapp.LoadPolicy(a.ctx, a.client, a.namespace)
	if err != nil {
		return err
	}
	p.Museum = args[0] == "on"
	if err := a.savePolicy(p); err != nil {
		return err
	}
	fmt.Printf("Q museum: %s\n", args[0])
	return nil
}

func (a *app) node(args []string) error {
	if err := require(args, 2, "node interview|withdraw|comfort-plus|economy NODE [TEAM]"); err != nil {
		return err
	}
	err := retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		node, err := a.client.CoreV1().Nodes().Get(a.ctx, args[1], metav1.GetOptions{})
		if err != nil {
			return err
		}
		if node.Labels == nil {
			node.Labels = map[string]string{}
		}
		if node.Annotations == nil {
			node.Annotations = map[string]string{}
		}
		switch args[0] {
		case "interview":
			node.Labels[superapp.Domain+"/interview"] = "true"
			if len(args) > 2 {
				node.Annotations[superapp.Domain+"/team"] = args[2]
			}
			found := false
			for _, taint := range node.Spec.Taints {
				if taint.Key == superapp.Domain+"/interview" {
					found = true
				}
			}
			if !found {
				node.Spec.Taints = append(node.Spec.Taints, corev1.Taint{Key: superapp.Domain + "/interview", Value: "pending", Effect: corev1.TaintEffectNoSchedule})
			}
		case "comfort-plus", "economy":
			node.Labels[superapp.Domain+"/class"] = args[0]
		case "withdraw":
			delete(node.Labels, superapp.Domain+"/interview")
			for _, key := range []string{"team", "stage-seconds", "interview-state", "tank-report"} {
				delete(node.Annotations, superapp.Domain+"/"+key)
			}
			taints := []corev1.Taint{}
			for _, taint := range node.Spec.Taints {
				if taint.Key != superapp.Domain+"/interview" {
					taints = append(taints, taint)
				}
			}
			node.Spec.Taints = taints
		default:
			return fmt.Errorf("unknown node action %s", args[0])
		}
		_, err = a.client.CoreV1().Nodes().Update(a.ctx, node, metav1.UpdateOptions{})
		return err
	})
	if err != nil || args[0] != "withdraw" {
		return err
	}
	pods := a.client.CoreV1().Pods(superapp.SystemNamespace)
	probe, err := pods.Get(a.ctx, "interview-"+args[1], metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if probe.Labels[superapp.Domain+"/owned"] != "true" {
		return fmt.Errorf("interview probe belongs to another owner")
	}
	return pods.Delete(a.ctx, probe.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &probe.UID}})
}

var products = schema.GroupVersionResource{Group: "products.yanetes.io", Version: "v1", Resource: "products"}

func (a *app) product(action string, args []string) error {
	if err := require(args, 2, action+" NAME BRAND"); err != nil {
		return err
	}
	client := a.dynamic.Resource(products).Namespace(a.namespace)
	if action == "product" {
		obj := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "products.yanetes.io/v1alpha1", "kind": "Product", "metadata": map[string]any{"name": args[0], "namespace": a.namespace}, "spec": map[string]any{"brand": args[1], "rides": []any{map[string]any{"from": "pending", "to": "running"}}}}}
		old := products
		old.Version = "v1alpha1"
		out, err := a.dynamic.Resource(old).Namespace(a.namespace).Create(a.ctx, obj, metav1.CreateOptions{})
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(out)
	}
	obj, err := client.Get(a.ctx, args[0], metav1.GetOptions{})
	if err != nil {
		return err
	}
	if err := unstructured.SetNestedField(obj.Object, args[1], "spec", "brand"); err != nil {
		return err
	}
	if _, err := client.Update(a.ctx, obj, metav1.UpdateOptions{}); err != nil {
		return err
	}
	fmt.Println("Product rebranded; the previous API version remains available through conversion")
	return nil
}
