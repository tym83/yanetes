package superapp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	admissionv1 "k8s.io/api/admission/v1"
	authnv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
)

func fixture(p Policy) (*Server, *admissionv1.AdmissionRequest) {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "demo", Labels: map[string]string{Domain + "/enabled": "true"}}}
	s := New(fake.NewSimpleClientset(ns, PolicyMap("demo", p)), nil)
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "demo"}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "web", Image: "example"}}}}
	b, _ := json.Marshal(pod)
	return s, &admissionv1.AdmissionRequest{Namespace: "demo", Operation: admissionv1.Create, Resource: metav1.GroupVersionResource{Version: "v1", Resource: "pods"}, UserInfo: authnv1.UserInfo{Username: "developer"}, Object: runtime.RawExtension{Raw: b}}
}

func TestAdmissionScopeAndApproval(t *testing.T) {
	p := DefaultPolicy()
	p.Tracker, p.Owner = true, "owner"
	s, req := fixture(p)
	ctx := context.Background()
	if got := s.Admission(ctx, req, false); got.Allowed || got.Result.Code != 403 {
		t.Fatal(got)
	}
	var pod corev1.Pod
	_ = json.Unmarshal(req.Object.Raw, &pod)
	pod.Annotations = map[string]string{Domain + "/ticket": "DEV-42"}
	req.Object.Raw, _ = json.Marshal(pod)
	if s.Admission(ctx, req, false).Allowed {
		t.Fatal("unapproved ticket was accepted")
	}
	_, err := s.Client.CoreV1().ConfigMaps("demo").Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "yanetes-tickets"}, Data: map[string]string{"DEV-42": "owner"}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !s.Admission(ctx, req, false).Allowed {
		t.Fatal("owner-approved ticket was rejected")
	}
	req.Namespace = "ordinary"
	_, _ = s.Client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ordinary"}}, metav1.CreateOptions{})
	if !s.Admission(ctx, req, false).Allowed {
		t.Fatal("ordinary namespace was affected")
	}
}

func TestMuseumBlocksDeletionButCanBeReconfigured(t *testing.T) {
	p := DefaultPolicy()
	p.Museum, p.Owner = true, "owner"
	s, req := fixture(p)
	req.Operation = admissionv1.Delete
	req.OldObject = req.Object
	if s.Admission(context.Background(), req, false).Allowed {
		t.Fatal("museum allowed deletion")
	}
	req.Operation = admissionv1.Update
	req.Resource.Resource = "configmaps"
	req.UserInfo.Username = "owner"
	p.Museum = false
	req.Object.Raw, _ = json.Marshal(PolicyMap("demo", p))
	if !s.Admission(context.Background(), req, false).Allowed {
		t.Fatal("owner cannot turn off museum")
	}
	req.UserInfo.Username = "someone-else"
	if s.Admission(context.Background(), req, false).Allowed {
		t.Fatal("non-owner changed policy")
	}
}

func TestInterviewNeedsActualExerciseAndTeam(t *testing.T) {
	p := DefaultPolicy()
	p.StageSeconds, p.MonthSeconds = 1, 10
	now := time.Unix(1000, 0)
	state := NextInterview(Interview{}, p, now, false, false, "")
	if state.Stage != "Algorithms" {
		t.Fatal(state)
	}
	if got := NextInterview(state, p, now.Add(time.Hour), false, false, ""); got.Stage != "Algorithms" {
		t.Fatal("clock alone passed the exercise")
	}
	state = NextInterview(state, p, now, true, true, "")
	state = NextInterview(state, p, now.Add(time.Second), false, false, "")
	state = NextInterview(state, p, now.Add(2*time.Second), false, false, "")
	if state.Stage != "TeamMatching" {
		t.Fatal(state)
	}
	if got := NextInterview(state, p, now.Add(time.Hour), false, false, ""); got.Stage != "TeamMatching" {
		t.Fatal("team matching completed without a team")
	}
	state = NextInterview(state, p, now.Add(3*time.Second), false, false, "Search")
	if state.Stage != "Hired" || state.Team != "Search" {
		t.Fatal(state)
	}
	rejected := NextInterview(Interview{Stage: "Algorithms", Attempt: 1}, p, now, true, false, "")
	if rejected.Stage != "Rejected" || rejected.Next.Sub(now) != time.Minute {
		t.Fatal(rejected)
	}
	if NextInterview(rejected, p, now.Add(59*time.Second), false, false, "").Stage != "Rejected" {
		t.Fatal("backoff expired early")
	}
	if got := NextInterview(rejected, p, now.Add(time.Minute), false, false, ""); got.Stage != "Algorithms" || got.Attempt != 2 {
		t.Fatal(got)
	}
}

func TestCaptchaIsPerAccountAndDryRunIsSideEffectFree(t *testing.T) {
	p := DefaultPolicy()
	p.Burst, p.RateLimit = 1, .1
	s, _ := fixture(p)
	now := time.Unix(1000, 0)
	s.Now = func() time.Time { return now }
	for range 3 {
		if !s.takeRequest("demo", "service-account", p, true) {
			t.Fatal("dry run consumed capacity")
		}
	}
	if !s.takeRequest("demo", "service-account", p, false) || s.takeRequest("demo", "service-account", p, false) {
		t.Fatal("burst was not enforced")
	}
	if !s.takeRequest("demo", "other-account", p, false) {
		t.Fatal("accounts shared a bucket")
	}
	now = now.Add(10 * time.Second)
	if !s.takeRequest("demo", "service-account", p, false) {
		t.Fatal("bucket did not refill")
	}
}

func TestDemandUsesOriginalBudgetAndConversionRoundTrips(t *testing.T) {
	multiplier, traffic := Demand(4, 4)
	cpu := EffectiveCPU("4", multiplier)
	if traffic != 10 || cpu.MilliValue() != 1481 {
		t.Fatalf("%v %v %v", multiplier, traffic, cpu.String())
	}
	if next := EffectiveCPU("4", multiplier); next.Cmp(cpu) != 0 {
		t.Fatal("quota drifts")
	}
	old := map[string]any{"apiVersion": "products.yanetes.io/v1alpha1", "kind": "Product", "metadata": map[string]any{"name": "ride", "uid": "same"}, "spec": map[string]any{"brand": "Taxi", "rides": []any{map[string]any{"id": "42"}}}}
	current, err := ConvertProduct(old, "products.yanetes.io/v1")
	if err != nil {
		t.Fatal(err)
	}
	if current["spec"].(map[string]any)["brand"] != "Go" {
		t.Fatal(current)
	}
	back, err := ConvertProduct(current, "products.yanetes.io/v1alpha1")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(old)
	b, _ := json.Marshal(back)
	if string(a) != string(b) {
		t.Fatalf("round trip changed identity or data: %s", b)
	}
}

func TestProtectedResultsAndNamespaceFinalization(t *testing.T) {
	p := DefaultPolicy()
	p.Hiring = true
	s, req := fixture(p)
	var pod corev1.Pod
	_ = json.Unmarshal(req.Object.Raw, &pod)
	pod.Annotations = map[string]string{Domain + "/interview": `{"stage":"Hired"}`}
	req.Object.Raw, _ = json.Marshal(pod)
	if s.Admission(context.Background(), req, false).Allowed {
		t.Fatal("forged controller result accepted")
	}
	ns, _ := s.Client.CoreV1().Namespaces().Get(context.Background(), "demo", metav1.GetOptions{})
	now := metav1.Now()
	ns.DeletionTimestamp = &now
	_, _ = s.Client.CoreV1().Namespaces().Update(context.Background(), ns, metav1.UpdateOptions{})
	_ = s.Client.CoreV1().ConfigMaps("demo").Delete(context.Background(), PolicyName, metav1.DeleteOptions{})
	req.Operation, req.OldObject = admissionv1.Delete, req.Object
	if got := s.Admission(context.Background(), req, false); !got.Allowed {
		t.Fatal("deleted policy prevents namespace finalization", got)
	}
}

func TestDeliveryWaitsForEveryApplicationContainer(t *testing.T) {
	ctx := context.Background()
	p := DefaultPolicy()
	now := time.Now().UTC().Truncate(time.Second)
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "demo", UID: "same", CreationTimestamp: metav1.NewTime(now.Add(-10 * time.Second))}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}, {Name: "sidecar"}}}, Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "app", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(now.Add(-5 * time.Second))}}}}}}
	s := New(fake.NewSimpleClientset(pod), nil)
	s.Now = func() time.Time { return now }
	if err := s.delivery(ctx, pod, p); err != nil {
		t.Fatal(err)
	}
	current, _ := s.Client.CoreV1().Pods("demo").Get(ctx, "web", metav1.GetOptions{})
	if current.Annotations[Domain+"/delivery"] != "" {
		t.Fatal("partial startup reported as delivered")
	}
	pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses, corev1.ContainerStatus{Name: "sidecar", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(now)}}})
	if err := s.delivery(ctx, pod, p); err != nil {
		t.Fatal(err)
	}
	current, _ = s.Client.CoreV1().Pods("demo").Get(ctx, "web", metav1.GetOptions{})
	if current.Annotations[Domain+"/delivery"] != "Delivered in 10.0s" {
		t.Fatal(current.Annotations)
	}
}
