// Command engine is what the browser labs compute with: yplanner, two
// controllers of nanny and the namespace services, unchanged, on an API that
// lives in memory (client-go's fake clientset). What yapi, a kubelet and
// Yandex Tank would do is imitated in this file, and only as far as the labs
// need it.
//
// Outside of a browser it reads one request a line.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	admissionv1 "k8s.io/api/admission/v1"
	appsv1 "k8s.io/api/apps/v1"
	authnv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	schedulingv1 "k8s.io/api/scheduling/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/rand"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
	"sigs.k8s.io/yaml"

	"github.com/tym83/yanetes/pkg/nanny"
	"github.com/tym83/yanetes/pkg/superapp"
	"github.com/tym83/yanetes/pkg/yplanner"
)

const namespace = "shop"

var pods = schema.GroupVersionResource{Version: "v1", Resource: "pods"}

type request struct {
	Op       string `json:"op"`
	Lab      string `json:"lab"`
	Manifest string `json:"manifest"`
	Name     string `json:"name"`
	Value    string `json:"value"`
	User     string `json:"user"`
	Seconds  int64  `json:"seconds"`
}

type podView struct {
	Name      string              `json:"name"`
	Node      string              `json:"node"`
	Phase     string              `json:"phase"`
	Ready     bool                `json:"ready"`
	Message   string              `json:"message"`
	Priority  int32               `json:"priority"`
	CPU       string              `json:"cpu"`
	Interview *superapp.Interview `json:"interview,omitempty"`
}

type nodeView struct {
	Name   string `json:"name"`
	CPU    string `json:"cpu"`
	Used   string `json:"used"`
	Taints string `json:"taints"`
}

type answer struct {
	Now      time.Time            `json:"now"`
	Pods     []podView            `json:"pods"`
	Nodes    []nodeView           `json:"nodes"`
	Rows     []superapp.SearchRow `json:"rows,omitempty"`
	Warnings []string             `json:"warnings,omitempty"`
}

// lab is one running cluster; opening another lab replaces it.
type lab struct {
	client *fake.Clientset
	app    *superapp.Server
	stop   context.CancelFunc
	mu     sync.Mutex
	ahead  time.Duration
}

func (l *lab) now() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return time.Now().Add(l.ahead)
}

func (l *lab) serve(ctx context.Context, body string) (string, error) {
	var r request
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		return "", err
	}
	if r.Op != "open" && l.client == nil {
		return "", errors.New("open a lab first")
	}
	var warnings []string
	var err error
	switch r.Op {
	case "open":
		err = l.open(r.Lab)
	case "apply":
		warnings, err = l.apply(ctx, r.User, r.Manifest)
	case "approve":
		err = l.approve(ctx, r.User, r.Value)
	case "delete":
		err = l.client.CoreV1().Pods(namespace).Delete(ctx, r.Name, metav1.DeleteOptions{})
	case "team":
		err = l.annotate(ctx, r.Name, superapp.Domain+"/team", r.Value)
	case "wait":
		err = l.wait(ctx, time.Duration(r.Seconds)*time.Second)
	case "show":
	default:
		err = fmt.Errorf("no such request: %q", r.Op)
	}
	if err != nil {
		return "", err
	}
	a, err := l.settle(ctx)
	if err != nil {
		return "", err
	}
	a.Warnings = warnings
	b, err := json.Marshal(a)
	return string(b), err
}

// open starts a cluster with what the lab needs in it.
func (l *lab) open(name string) error {
	setup, ok := setups[name]
	if !ok {
		return fmt.Errorf("no such lab: %q", name)
	}
	if l.stop != nil {
		l.stop()
	}
	ctx, stop := context.WithCancel(context.Background())
	l.stop, l.ahead, l.client = stop, 0, fake.NewClientset()
	l.client.PrependReactor("create", "*", l.admit)
	l.client.PrependReactor("create", "pods", l.bind)
	l.app = superapp.New(l.client, imitateTank)
	l.app.Now = l.now

	if _, err := l.client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name: namespace, Labels: map[string]string{superapp.Domain + "/enabled": fmt.Sprint(setup.policy != nil)}}}, metav1.CreateOptions{}); err != nil {
		return err
	}
	if setup.policy != nil {
		p := superapp.DefaultPolicy()
		setup.policy(&p)
		if _, err := l.client.CoreV1().ConfigMaps(namespace).Create(ctx, superapp.PolicyMap(namespace, p), metav1.CreateOptions{}); err != nil {
			return err
		}
	}
	factory := informers.NewSharedInformerFactory(l.client, 0)
	planner := yplanner.New(l.client, factory, "default-scheduler")
	controllers := []interface{ Run(context.Context) }{
		nanny.NewReplicaSets(l.client, factory),
		nanny.NewDeployments(l.client, factory),
	}
	factory.Start(ctx.Done())
	factory.WaitForCacheSync(ctx.Done())
	for _, c := range append(controllers, planner) {
		go c.Run(ctx)
	}
	for _, document := range strings.Split(setup.objects, "\n---\n") {
		if _, err := l.create(ctx, document); err != nil {
			return err
		}
	}
	return nil
}

// admit is the part of yapi that fills in new objects: names, UIDs, times and
// the number behind a priority class.
func (l *lab) admit(action clienttesting.Action) (bool, runtime.Object, error) {
	create := action.(clienttesting.CreateAction)
	if create.GetSubresource() != "" {
		return false, nil, nil
	}
	object, err := metaOf(create.GetObject())
	if err != nil {
		return false, nil, nil
	}
	if object.GetName() == "" && object.GetGenerateName() != "" {
		object.SetName(object.GetGenerateName() + rand.String(5))
	}
	object.SetUID(uuid.NewUUID())
	if object.GetCreationTimestamp().Time.IsZero() {
		object.SetCreationTimestamp(metav1.NewTime(l.now()))
	}
	pod, ok := create.GetObject().(*corev1.Pod)
	if !ok {
		return false, nil, nil
	}
	pod.Status.Phase = corev1.PodPending
	if pod.Spec.SchedulerName == "" {
		pod.Spec.SchedulerName = "default-scheduler"
	}
	if name := pod.Spec.PriorityClassName; name != "" {
		class, err := l.client.Tracker().Get(schedulingv1.SchemeGroupVersion.WithResource("priorityclasses"), "", name)
		if err != nil {
			return true, nil, apierrors.NewForbidden(pods.GroupResource(), pod.Name, fmt.Errorf("no PriorityClass with name %s was found", name))
		}
		value := class.(*schedulingv1.PriorityClass).Value
		pod.Spec.Priority = &value
	}
	return false, nil, nil
}

// bind writes yplanner's decision down, and starts the pod as a kubelet would.
func (l *lab) bind(action clienttesting.Action) (bool, runtime.Object, error) {
	create, ok := action.(clienttesting.CreateAction)
	if !ok || action.GetSubresource() != "binding" {
		return false, nil, nil
	}
	binding := create.GetObject().(*corev1.Binding)
	object, err := l.client.Tracker().Get(pods, action.GetNamespace(), binding.Name)
	if err != nil {
		return true, nil, err
	}
	pod := object.(*corev1.Pod).DeepCopy()
	pod.Spec.NodeName = binding.Target.Name
	run(pod, metav1.NewTime(l.now()))
	return true, binding, l.client.Tracker().Update(pods, pod, pod.Namespace)
}

// run marks every container started, and the pod ready when no gate is closed.
func run(pod *corev1.Pod, now metav1.Time) {
	pod.Status.Phase, pod.Status.PodIP = corev1.PodRunning, "10.113.0.2"
	pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionTrue}, {Type: corev1.ContainersReady, Status: corev1.ConditionTrue}}
	pod.Status.ContainerStatuses = nil
	for _, c := range pod.Spec.Containers {
		pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses, corev1.ContainerStatus{Name: c.Name, Ready: true, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: now}}})
	}
	setReady(pod)
}

func setReady(pod *corev1.Pod) bool {
	met := map[corev1.PodConditionType]bool{}
	kept := make([]corev1.PodCondition, 0, len(pod.Status.Conditions)+1)
	was := corev1.ConditionUnknown
	for _, c := range pod.Status.Conditions {
		met[c.Type] = c.Status == corev1.ConditionTrue
		if c.Type == corev1.PodReady {
			was = c.Status
			continue
		}
		kept = append(kept, c)
	}
	ready := corev1.ConditionTrue
	for _, gate := range pod.Spec.ReadinessGates {
		if !met[gate.ConditionType] {
			ready = corev1.ConditionFalse
		}
	}
	pod.Status.Conditions = append(kept, corev1.PodCondition{Type: corev1.PodReady, Status: ready})
	return was != ready
}

// imitateTank answers for Yandex Tank, which is a Python program and has
// nothing to shoot at here: the server of every pod in the labs listens on 8080.
func imitateTank(_ context.Context, pod *corev1.Pod) superapp.TankResult {
	for _, c := range pod.Spec.Containers {
		if len(c.Ports) > 0 {
			if c.Ports[0].ContainerPort == 8080 {
				return superapp.TankResult{Passed: true, Requests: 9}
			}
			return superapp.TankResult{Requests: 9, Errors: 9, Error: fmt.Sprintf("connection refused on port %d", c.Ports[0].ContainerPort)}
		}
	}
	return superapp.TankResult{Error: "Pod declares no container port"}
}

func (l *lab) annotate(ctx context.Context, name, key, value string) error {
	b, err := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]string{key: value}}})
	if err != nil {
		return err
	}
	_, err = l.client.CoreV1().Pods(namespace).Patch(ctx, name, types.MergePatchType, b, metav1.PatchOptions{})
	return err
}

// wait moves the clock and lets the services make one pass, twice, because a
// load exercise reports between two passes.
func (l *lab) wait(ctx context.Context, d time.Duration) error {
	l.mu.Lock()
	l.ahead += d
	l.mu.Unlock()
	for range 2 {
		if err := l.app.Reconcile(ctx); err != nil {
			return err
		}
		time.Sleep(30 * time.Millisecond)
	}
	list, err := l.client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return err
	}
	for i := range list.Items {
		if pod := &list.Items[i]; pod.Status.Phase == corev1.PodRunning && setReady(pod) {
			if _, err := l.client.CoreV1().Pods(namespace).UpdateStatus(ctx, pod, metav1.UpdateOptions{}); err != nil {
				return err
			}
		}
	}
	return nil
}

// approve writes the ledger as the user. Whether the user may is the decision
// of the services' own admission.
func (l *lab) approve(ctx context.Context, user, ticket string) error {
	if !superapp.ValidTicket(ticket) {
		return fmt.Errorf("%q is not a ticket: the format is QUEUE-123", ticket)
	}
	ledger := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "yanetes-tickets", Namespace: namespace}, Data: map[string]string{}}
	old, err := l.client.CoreV1().ConfigMaps(namespace).Get(ctx, ledger.Name, metav1.GetOptions{})
	fresh := apierrors.IsNotFound(err)
	if err != nil && !fresh {
		return err
	}
	if !fresh {
		ledger = old.DeepCopy()
	}
	ledger.Data[ticket] = user
	if _, err := l.review(ctx, user, metav1.GroupVersionResource{Version: "v1", Resource: "configmaps"}, admissionv1.Update, ledger); err != nil {
		return err
	}
	if fresh {
		_, err = l.client.CoreV1().ConfigMaps(namespace).Create(ctx, ledger, metav1.CreateOptions{})
	} else {
		_, err = l.client.CoreV1().ConfigMaps(namespace).Update(ctx, ledger, metav1.UpdateOptions{})
	}
	return err
}

// review asks the services' admission, as yapi does on every write.
func (l *lab) review(ctx context.Context, user string, gvr metav1.GroupVersionResource, op admissionv1.Operation, object any) ([]string, error) {
	raw, err := json.Marshal(object)
	if err != nil {
		return nil, err
	}
	ask := &admissionv1.AdmissionRequest{Namespace: namespace, Operation: op, Resource: gvr, UserInfo: authnv1.UserInfo{Username: user}, Object: runtime.RawExtension{Raw: raw}}
	var warnings []string
	for _, mutate := range []bool{true, false} {
		response := l.app.Admission(ctx, ask, mutate)
		if !response.Allowed {
			return nil, errors.New(response.Result.Message)
		}
		warnings = append(warnings, response.Warnings...)
	}
	return warnings, nil
}

func (l *lab) apply(ctx context.Context, user, manifest string) ([]string, error) {
	if user == "" {
		user = "masha"
	}
	var kind metav1.PartialObjectMetadata
	if err := yaml.Unmarshal([]byte(manifest), &kind); err != nil {
		return nil, err
	}
	gvr, ok := map[string]metav1.GroupVersionResource{
		"Pod":        {Version: "v1", Resource: "pods"},
		"Service":    {Version: "v1", Resource: "services"},
		"Deployment": {Group: "apps", Version: "v1", Resource: "deployments"},
	}[kind.Kind]
	if !ok {
		return nil, fmt.Errorf("this lab takes a Pod, a Service or a Deployment, not %q", kind.Kind)
	}
	if kind.Namespace != "" && kind.Namespace != namespace {
		return nil, fmt.Errorf("this lab has one namespace, %s", namespace)
	}
	var object any
	if err := yaml.Unmarshal([]byte(manifest), &object); err != nil {
		return nil, err
	}
	warnings, err := l.review(ctx, user, gvr, admissionv1.Create, object)
	if err != nil {
		return nil, err
	}
	_, err = l.create(ctx, manifest)
	return warnings, err
}

// create creates an object, or replaces the one with its name.
func (l *lab) create(ctx context.Context, manifest string) (runtime.Object, error) {
	var kind metav1.PartialObjectMetadata
	if err := yaml.Unmarshal([]byte(manifest), &kind); err != nil {
		return nil, err
	}
	if kind.Name == "" {
		return nil, errors.New("metadata.name is missing")
	}
	read := func(into runtime.Object) error { return yaml.UnmarshalStrict([]byte(manifest), into) }
	switch kind.Kind {
	case "Node":
		var o corev1.Node
		if err := read(&o); err != nil {
			return nil, err
		}
		o.Labels = map[string]string{"kubernetes.io/hostname": o.Name}
		o.Status.Allocatable = o.Status.Capacity
		o.Status.Allocatable[corev1.ResourcePods] = resource.MustParse("110")
		o.Status.Allocatable[corev1.ResourceMemory] = resource.MustParse("8Gi")
		o.Status.Conditions = []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}}
		return l.client.CoreV1().Nodes().Create(ctx, &o, metav1.CreateOptions{})
	case "PriorityClass":
		var o schedulingv1.PriorityClass
		if err := read(&o); err != nil {
			return nil, err
		}
		return l.client.SchedulingV1().PriorityClasses().Create(ctx, &o, metav1.CreateOptions{})
	case "Service":
		var o corev1.Service
		if err := read(&o); err != nil {
			return nil, err
		}
		o.Namespace = namespace
		if err := l.client.CoreV1().Services(namespace).Delete(ctx, o.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return nil, err
		}
		return l.client.CoreV1().Services(namespace).Create(ctx, &o, metav1.CreateOptions{})
	case "Pod":
		var o corev1.Pod
		if err := read(&o); err != nil {
			return nil, err
		}
		if len(o.Spec.Containers) == 0 {
			return nil, errors.New("spec.containers is empty")
		}
		o.Namespace = namespace
		// Pods of the lab itself may start in the past, those of a learner not.
		if o.Annotations["lab/age"] != "" {
			age, err := time.ParseDuration(o.Annotations["lab/age"])
			if err != nil {
				return nil, err
			}
			o.CreationTimestamp = metav1.NewTime(l.now().Add(-age))
			delete(o.Annotations, "lab/age")
		}
		if err := l.client.CoreV1().Pods(namespace).Delete(ctx, o.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return nil, err
		}
		gates := l.gates(ctx)
		o.Spec.ReadinessGates = append(o.Spec.ReadinessGates, gates...)
		return l.client.CoreV1().Pods(namespace).Create(ctx, &o, metav1.CreateOptions{})
	case "Deployment":
		var o appsv1.Deployment
		if err := read(&o); err != nil {
			return nil, err
		}
		if o.Spec.Selector == nil || len(o.Spec.Template.Spec.Containers) == 0 {
			return nil, errors.New("the Deployment needs a selector and a container")
		}
		selector, err := metav1.LabelSelectorAsSelector(o.Spec.Selector)
		if err != nil {
			return nil, err
		}
		// Every change starts from nothing: a rolling update would keep old
		// pods beside the new ones, and the lab is about placing.
		zero := int64(0)
		o.Namespace = namespace
		if err := l.client.AppsV1().Deployments(namespace).Delete(ctx, o.Name, metav1.DeleteOptions{GracePeriodSeconds: &zero}); err != nil && !apierrors.IsNotFound(err) {
			return nil, err
		}
		pause() // nanny makes a deleted ReplicaSet again as long as it knows the Deployment
		sets, err := l.client.AppsV1().ReplicaSets(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
		if err != nil {
			return nil, err
		}
		for _, rs := range sets.Items {
			if err := l.client.AppsV1().ReplicaSets(namespace).Delete(ctx, rs.Name, metav1.DeleteOptions{}); err != nil {
				return nil, err
			}
		}
		pause()
		old, err := l.client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
		if err != nil {
			return nil, err
		}
		for _, pod := range old.Items {
			if err := l.client.CoreV1().Pods(namespace).Delete(ctx, pod.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
				return nil, err
			}
		}
		if o.Spec.Replicas == nil {
			one := int32(1)
			o.Spec.Replicas = &one
		}
		if *o.Spec.Replicas < 0 || *o.Spec.Replicas > 50 {
			return nil, errors.New("this lab runs 0 to 50 replicas")
		}
		if o.Spec.Strategy.Type == "" {
			o.Spec.Strategy.Type = appsv1.RecreateDeploymentStrategyType
		}
		return l.client.AppsV1().Deployments(namespace).Create(ctx, &o, metav1.CreateOptions{})
	}
	return nil, fmt.Errorf("a %q has no place in this lab", kind.Kind)
}

// pause lets the controllers see what has changed.
func pause() { time.Sleep(100 * time.Millisecond) }

// gates are the ones the services put on every new pod of the namespace.
func (l *lab) gates(ctx context.Context) []corev1.PodReadinessGate {
	p, enabled, err := superapp.LoadPolicy(ctx, l.client, namespace)
	if err != nil || !enabled || !p.Hiring {
		return nil
	}
	var gates []corev1.PodReadinessGate
	for _, kind := range superapp.InterviewGates {
		gates = append(gates, corev1.PodReadinessGate{ConditionType: kind})
	}
	return gates
}

// settle waits until nothing has moved for a while, then says what there is.
func (l *lab) settle(ctx context.Context) (*answer, error) {
	last, since := "", time.Now()
	for until := time.Now().Add(5 * time.Second); ; time.Sleep(25 * time.Millisecond) {
		a, waiting, err := l.show(ctx)
		if err != nil {
			return nil, err
		}
		b, err := json.Marshal([]any{a.Pods, a.Nodes})
		if err != nil {
			return nil, err
		}
		if string(b) != last {
			last, since = string(b), time.Now()
		}
		if still := time.Since(since); !waiting && still > 200*time.Millisecond || time.Now().After(until) {
			return a, nil
		}
	}
}

// show also says whether a pod still waits for its first answer.
func (l *lab) show(ctx context.Context) (*answer, bool, error) {
	a := &answer{Now: l.now().UTC(), Pods: []podView{}, Nodes: []nodeView{}}
	list, err := l.client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, false, err
	}
	used, waiting := map[string]*resource.Quantity{}, false
	for i := range list.Items {
		pod := &list.Items[i]
		v := podView{Name: pod.Name, Node: pod.Spec.NodeName, Phase: string(pod.Status.Phase)}
		if pod.Spec.Priority != nil {
			v.Priority = *pod.Spec.Priority
		}
		cpu := resource.NewQuantity(0, resource.DecimalSI)
		for _, c := range pod.Spec.Containers {
			cpu.Add(*c.Resources.Requests.Cpu())
		}
		v.CPU = cpu.String()
		if used[v.Node] == nil {
			used[v.Node] = resource.NewQuantity(0, resource.DecimalSI)
		}
		used[v.Node].Add(*cpu)
		for _, c := range pod.Status.Conditions {
			if c.Type == corev1.PodReady {
				v.Ready = c.Status == corev1.ConditionTrue
			}
			if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse {
				v.Message = c.Message
			}
		}
		if raw := pod.Annotations[superapp.Domain+"/interview"]; raw != "" {
			v.Interview = &superapp.Interview{}
			if err := json.Unmarshal([]byte(raw), v.Interview); err != nil {
				return nil, false, err
			}
		}
		waiting = waiting || v.Node == "" && v.Message == ""
		a.Pods = append(a.Pods, v)
	}
	sort.Slice(a.Pods, func(i, j int) bool { return a.Pods[i].Name < a.Pods[j].Name })
	nodes, err := l.client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, false, err
	}
	for _, n := range nodes.Items {
		v := nodeView{Name: n.Name, CPU: n.Status.Allocatable.Cpu().String(), Used: "0"}
		if u := used[n.Name]; u != nil {
			v.Used = u.String()
		}
		var taints []string
		for _, t := range n.Spec.Taints {
			taints = append(taints, t.ToString())
		}
		v.Taints = strings.Join(taints, ", ")
		a.Nodes = append(a.Nodes, v)
	}
	if a.Rows, err = l.app.Rows(ctx, namespace, ""); err != nil {
		return nil, false, err
	}
	return a, waiting, nil
}

func metaOf(o runtime.Object) (metav1.Object, error) {
	m, ok := o.(metav1.Object)
	if !ok {
		return nil, errors.New("not an object with metadata")
	}
	return m, nil
}
