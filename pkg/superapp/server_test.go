package superapp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	authnv1 "k8s.io/api/authentication/v1"
	authzv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
)

func authenticatedServer(t *testing.T, allowed bool, objects ...runtime.Object) *Server {
	t.Helper()
	client := fake.NewSimpleClientset(objects...)
	client.PrependReactor("create", "tokenreviews", func(action clienttesting.Action) (bool, runtime.Object, error) {
		obj := action.(clienttesting.CreateAction).GetObject().(*authnv1.TokenReview)
		return true, &authnv1.TokenReview{Status: authnv1.TokenReviewStatus{Authenticated: obj.Spec.Token == "valid", User: authnv1.UserInfo{Username: "robot", Groups: []string{"developers"}}}}, nil
	})
	client.PrependReactor("create", "subjectaccessreviews", func(action clienttesting.Action) (bool, runtime.Object, error) {
		obj := action.(clienttesting.CreateAction).GetObject().(*authzv1.SubjectAccessReview)
		if obj.Spec.User != "robot" || obj.Spec.ResourceAttributes.Namespace != "demo" || len(obj.Spec.Groups) != 1 {
			t.Errorf("authorization lost caller or scope: %+v", obj.Spec)
		}
		return true, &authzv1.SubjectAccessReview{Status: authzv1.SubjectAccessReviewStatus{Allowed: allowed}}, nil
	})
	return New(client, nil)
}

func request(s *Server, method, path, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func TestHTTPRequiresIdentityAndNamespacePermission(t *testing.T) {
	for _, tc := range []struct {
		token   string
		allowed bool
		code    int
	}{{"", true, 401}, {"invalid", true, 401}, {"valid", false, 403}, {"valid", true, 200}} {
		s := authenticatedServer(t, tc.allowed)
		if w := request(s, "GET", "/api/search?namespace=demo", tc.token, ""); w.Code != tc.code {
			t.Errorf("%+v: %d %s", tc, w.Code, w.Body.String())
		}
	}
}

func TestCaptchaNeedsChallengeAndCannotBeReplayed(t *testing.T) {
	s := authenticatedServer(t, true)
	path := "/api/captcha?namespace=demo"
	if w := request(s, "POST", path, "valid", `{"answer":0}`); w.Code != 403 {
		t.Fatal(w.Code)
	}
	w := request(s, "GET", path, "valid", "")
	var challenge struct{ Question string }
	if err := json.Unmarshal(w.Body.Bytes(), &challenge); err != nil {
		t.Fatal(err)
	}
	var a, b int
	if _, err := fmt.Sscanf(challenge.Question, "%d + %d = ?", &a, &b); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"answer":%d}`, a+b)
	if w := request(s, "POST", path, "valid", body); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request(s, "POST", path, "valid", body); w.Code != 403 {
		t.Fatal("challenge replay accepted")
	}
	p := DefaultPolicy()
	p.Burst, p.RateLimit = 1, .01
	for range 10 {
		if !s.takeRequest("demo", "robot", p, false) {
			t.Fatal("solved account was throttled")
		}
	}
	if !s.takeRequest("demo", "other", p, false) || s.takeRequest("demo", "other", p, false) {
		t.Fatal("solution crossed account boundary")
	}
}

func TestRankedProxyExcludesUnreadyAndPreservesQuery(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprint(w, r.URL.String()) }))
	defer backend.Close()
	hostport := strings.Split(strings.TrimPrefix(backend.URL, "http://"), ":")
	port, _ := strconv.Atoi(hostport[1])
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "ready", Namespace: "demo", UID: "ready", Labels: map[string]string{"app": "web"}}, Status: corev1.PodStatus{PodIP: hostport[0], Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
	unready := pod.DeepCopy()
	unready.Name, unready.UID, unready.Status.Conditions[0].Status = "unready", "unready", corev1.ConditionFalse
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "demo"}, Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "web"}, Ports: []corev1.ServicePort{{Port: 80, TargetPort: intstr.FromInt(port)}}}}
	s := authenticatedServer(t, true, pod, unready, svc)
	w := request(s, "GET", "/api/proxy/web/inspect?namespace=demo&message=hello", "valid", "")
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), []byte("/inspect?message=hello")) || w.Header().Get("X-Yanetes-Endpoint") != "ready" {
		t.Fatal(w.Code, w.Body.String(), w.Header())
	}
	if s.traffic["ready"].Requests != 1 || s.traffic["unready"].Requests != 0 {
		t.Fatal(s.traffic)
	}
}
