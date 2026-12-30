package superapp

import (
	"context"
	"encoding/json"
	"testing"

	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clienttesting "k8s.io/client-go/testing"
)

func readyPlusPod(uid string) corev1.Pod {
	return corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "demo", UID: types.UID(uid)}, Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
}

func TestPlusCreditsSurviveRestartAndRedemptionReplay(t *testing.T) {
	p := DefaultPolicy()
	p.Plus = true
	s, _ := fixture(p)
	ctx := context.Background()
	if err := s.creditPlus(ctx, "demo", []corev1.Pod{readyPlusPod("first")}); err != nil {
		t.Fatal(err)
	}
	s = New(s.Client, nil)
	if err := s.creditPlus(ctx, "demo", []corev1.Pod{readyPlusPod("first"), readyPlusPod("replacement")}); err != nil {
		t.Fatal(err)
	}
	ledger, err := s.redeemPlus(ctx, "demo", "once", 1)
	if err != nil || len(ledger.Credited) != 2 || ledger.Spent() != 1 {
		t.Fatal(ledger, err)
	}
	ledger, err = s.redeemPlus(ctx, "demo", "once", 1)
	if err != nil || ledger.Spent() != 1 {
		t.Fatal("retry spent twice", ledger, err)
	}
	if _, err := s.redeemPlus(ctx, "demo", "once", 2); err == nil {
		t.Fatal("changed replay amount accepted")
	}
	if _, err := s.redeemPlus(ctx, "demo", "too-many", 2); err == nil {
		t.Fatal("overspend accepted")
	}
	if cpu, err := s.plusCPU(ctx, "demo", p); err != nil || cpu != "4100m" {
		t.Fatal(cpu, err)
	}
	p.Plus = false
	if cpu, err := s.plusCPU(ctx, "demo", p); err != nil || cpu != "4" {
		t.Fatal("inactive subscription kept bonus", cpu, err)
	}
}

func TestPlusUnreadyPodsDoNotEarnAndConflictIsRetried(t *testing.T) {
	s, _ := fixture(DefaultPolicy())
	ctx := context.Background()
	pod := readyPlusPod("first")
	pod.Status.Conditions[0].Status = corev1.ConditionFalse
	if err := s.creditPlus(ctx, "demo", []corev1.Pod{pod}); err != nil {
		t.Fatal(err)
	}
	_, ledger, _ := s.loadPlus(ctx, "demo")
	if len(ledger.Credited) != 0 {
		t.Fatal("unready pod earned points")
	}
	if err := s.creditPlus(ctx, "demo", []corev1.Pod{readyPlusPod("first")}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.Client.(interface {
		PrependReactor(string, string, clienttesting.ReactionFunc)
	}).PrependReactor("update", "configmaps", func(action clienttesting.Action) (bool, runtime.Object, error) {
		calls++
		if calls == 1 {
			return true, nil, apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, PlusLedgerName, nil)
		}
		return false, nil, nil
	})
	ledger, err := s.redeemPlus(ctx, "demo", "conflict", 1)
	if err != nil || calls != 2 || ledger.Spent() != 1 {
		t.Fatal(calls, ledger, err)
	}
}

func TestPlusAdmissionPriorityAndProtectedLedger(t *testing.T) {
	p := DefaultPolicy()
	p.Plus, p.Taxi = true, true
	s, req := fixture(p)
	response := s.Admission(context.Background(), req, true)
	var patches []patchOperation
	_ = json.Unmarshal(response.Patch, &patches)
	var priority float64
	for _, patch := range patches {
		if patch.Path == "/spec/priority" {
			priority = patch.Value.(float64)
		}
	}
	if priority != 3000 {
		t.Fatal(priority)
	}
	req.Resource.Resource = "configmaps"
	req.Object.Raw, _ = json.Marshal(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: PlusLedgerName}})
	for _, operation := range []admissionv1.Operation{admissionv1.Create, admissionv1.Update, admissionv1.Delete} {
		req.Operation, req.OldObject = operation, req.Object
		if s.Admission(context.Background(), req, false).Allowed {
			t.Fatal("ledger forgery allowed", operation)
		}
	}
	req.UserInfo.Username = ControllerUser
	if !s.Admission(context.Background(), req, false).Allowed {
		t.Fatal("accounting controller rejected")
	}
}

func TestPlusHTTPRequiresOwnerAndActiveSubscription(t *testing.T) {
	for _, tc := range []struct {
		owner   string
		active  bool
		allowed bool
		want    int
	}{
		{"owner", true, true, 403}, {"robot", false, true, 403}, {"robot", true, false, 403}, {"robot", true, true, 200},
	} {
		p := DefaultPolicy()
		p.Owner, p.Plus = tc.owner, tc.active
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "demo", Labels: map[string]string{Domain + "/enabled": "true"}}}
		s := authenticatedServer(t, tc.allowed, ns, PolicyMap("demo", p))
		if err := s.creditPlus(context.Background(), "demo", []corev1.Pod{readyPlusPod("first")}); err != nil {
			t.Fatal(err)
		}
		w := request(s, "POST", "/api/plus?namespace=demo", "valid", `{"id":"receipt","points":1}`)
		if w.Code != tc.want {
			t.Fatal(tc, w.Code, w.Body.String())
		}
	}
}

func TestPlusOnlyQuotaIsRemovedOnDisable(t *testing.T) {
	ctx := context.Background()
	p := DefaultPolicy()
	p.Plus = true
	s, _ := fixture(p)
	if err := s.reconcileNamespace(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	q, err := s.Client.CoreV1().ResourceQuotas("demo").Get(ctx, "yanetes-demand", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cpu := q.Spec.Hard[corev1.ResourceRequestsCPU]
	if cpu.String() != "4" {
		t.Fatal(q.Spec.Hard)
	}
	p.Plus = false
	if _, err := s.Client.CoreV1().ConfigMaps("demo").Update(ctx, PolicyMap("demo", p), metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := s.reconcileNamespace(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Client.CoreV1().ResourceQuotas("demo").Get(ctx, q.Name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("owned quota survived disabling", err)
	}
	q.Labels = nil
	if _, err := s.Client.CoreV1().ResourceQuotas("demo").Create(ctx, q, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := s.reconcileNamespace(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Client.CoreV1().ResourceQuotas("demo").Get(ctx, q.Name, metav1.GetOptions{}); err != nil {
		t.Fatal("unowned quota removed", err)
	}
}
