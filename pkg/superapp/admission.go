package superapp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type patchOperation struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	Value any    `json:"value"`
}

func denied(code int32, reason string) *admissionv1.AdmissionResponse {
	return &admissionv1.AdmissionResponse{Allowed: false, Result: &metav1.Status{Code: code, Message: reason}}
}

func (s *Server) Admission(ctx context.Context, req *admissionv1.AdmissionRequest, mutate bool) *admissionv1.AdmissionResponse {
	allow := &admissionv1.AdmissionResponse{Allowed: true}
	if req.Namespace == "" || req.UserInfo.Username == ControllerUser {
		return allow
	}
	p, enabled, err := LoadPolicy(ctx, s.Client, req.Namespace)
	if err != nil {
		return denied(503, "superapp policy unavailable: "+err.Error())
	}
	if !enabled {
		return allow
	}
	raw := req.Object.Raw
	if req.Operation == admissionv1.Delete {
		raw = req.OldObject.Raw
	}
	var object struct {
		Metadata metav1.ObjectMeta `json:"metadata"`
	}
	if err := json.Unmarshal(raw, &object); err != nil {
		return denied(400, err.Error())
	}
	meta := object.Metadata
	if req.Resource.Group == "" && req.Resource.Resource == "configmaps" && meta.Name == PlusLedgerName {
		return denied(403, "Plus: only the accounting controller can change the points ledger")
	}
	// Namespace bootstrap must finish before applications can be admitted. In
	// particular, the default account and root CA cannot wait for their own ticket.
	if req.Resource.Group == "" && ((req.Resource.Resource == "serviceaccounts" && meta.Name == "default") || (req.Resource.Resource == "configmaps" && meta.Name == "kube-root-ca.crt")) {
		return allow
	}
	var previous struct {
		Metadata metav1.ObjectMeta `json:"metadata"`
	}
	_ = json.Unmarshal(req.OldObject.Raw, &previous)
	if req.Operation != admissionv1.Delete {
		for _, key := range []string{Domain + "/interview", Domain + "/delivery"} {
			if meta.Annotations[key] != previous.Metadata.Annotations[key] {
				return denied(403, "Only the superapp controller can write "+key)
			}
		}
	}
	control := req.Resource.Resource == "configmaps" && (meta.Name == PolicyName || meta.Name == "yanetes-tickets")
	if control {
		if p.Owner != "" && req.UserInfo.Username != p.Owner && !contains(req.UserInfo.Groups, "system:masters") {
			return denied(403, "Only the service owner can change its policy or approvals")
		}
		if meta.Name == PolicyName && req.Operation != admissionv1.Delete {
			var cm corev1.ConfigMap
			if err := json.Unmarshal(raw, &cm); err != nil {
				return denied(400, err.Error())
			}
			next := DefaultPolicy()
			if err := json.Unmarshal([]byte(cm.Data["policy.json"]), &next); err != nil {
				return denied(422, err.Error())
			}
			if err := next.Validate(); err != nil {
				return denied(422, err.Error())
			}
		}
		return allow
	}
	if req.SubResource != "" {
		return allow
	}
	if p.Museum {
		return denied(403, "Q: this namespace is a museum. Existing content remains available for reading.")
	}
	if mutate {
		return s.mutate(req, p, raw)
	}
	if p.Tracker && requiresTicket(req.Resource) {
		ticket := meta.Annotations[Domain+"/ticket"]
		if ticket == "" && req.Resource.Group == "" && req.Resource.Resource == "secrets" {
			ticket = helmTicket(raw)
		}
		if !ValidTicket(ticket) {
			return denied(403, "Tracker: attach a ticket in QUEUE-123 format")
		}
		ledger, err := s.Client.CoreV1().ConfigMaps(req.Namespace).Get(ctx, "yanetes-tickets", metav1.GetOptions{})
		if err != nil || ledger.Data[ticket] != p.Owner {
			return denied(403, "ABC: ticket "+ticket+" is waiting for approval from "+p.Owner)
		}
	}
	if p.Captcha && !s.takeRequest(req.Namespace, req.UserInfo.Username, p, req.DryRun != nil && *req.DryRun) {
		return denied(429, "Requests from your account look automated. SmartCaptcha: run ya captcha in this namespace, then retry.")
	}
	if p.Search && req.Resource.Resource == "services" && meta.Annotations[Domain+"/paid-links"] == "true" {
		return denied(403, "Minusinsk: paid service links are not included in the index. Develop a service for people. Platon Shchukin.")
	}
	return allow
}

func (s *Server) mutate(req *admissionv1.AdmissionRequest, p Policy, raw []byte) *admissionv1.AdmissionResponse {
	response := &admissionv1.AdmissionResponse{Allowed: true}
	if req.Resource.Resource != "pods" || req.Operation != admissionv1.Create {
		return response
	}
	var pod corev1.Pod
	if err := json.Unmarshal(raw, &pod); err != nil {
		return denied(400, err.Error())
	}
	var patches []patchOperation
	annotations := pod.Annotations
	if annotations == nil {
		annotations = map[string]string{}
	}
	if p.Hiring {
		gates := pod.Spec.ReadinessGates
		for _, kind := range InterviewGates {
			found := false
			for _, gate := range gates {
				if gate.ConditionType == kind {
					found = true
				}
			}
			if !found {
				gates = append(gates, corev1.PodReadinessGate{ConditionType: kind})
			}
		}
		patches = append(patches, patchOperation{"add", "/spec/readinessGates", gates})
		annotations[Domain+"/application"] = "Received"
	}
	if p.Lavka {
		annotations[Domain+"/delivery-deadline-seconds"] = fmt.Sprint(p.StartDeadlineSeconds)
	}
	if p.Taxi {
		class, priority := "ya-economy", int32(1000)
		if annotations[Domain+"/class"] == "comfort-plus" {
			class, priority = "ya-comfort-plus", 2000
			selector := pod.Spec.NodeSelector
			if selector == nil {
				selector = map[string]string{}
			}
			selector[Domain+"/class"] = "comfort-plus"
			patches = append(patches, patchOperation{"add", "/spec/nodeSelector", selector})
		}
		patches = append(patches, patchOperation{"add", "/spec/priorityClassName", class}, patchOperation{"add", "/spec/priority", priority})
	}
	if p.Search {
		for _, finding := range SearchFindings(&pod, 1, 0) {
			response.Warnings = append(response.Warnings, finding.Filter+": "+finding.Reason)
		}
	}
	if p.Plus {
		patches = append(patches, patchOperation{"add", "/spec/priorityClassName", "ya-plus"}, patchOperation{"add", "/spec/priority", int32(3000)})
	}
	if len(annotations) > 0 {
		patches = append(patches, patchOperation{"add", "/metadata/annotations", annotations})
	}
	if len(patches) > 0 {
		t := admissionv1.PatchTypeJSONPatch
		response.PatchType = &t
		response.Patch, _ = json.Marshal(patches)
	}
	return response
}

type bucket struct {
	Tokens      float64
	At          time.Time
	SolvedUntil time.Time
	A, B        int
}

func (s *Server) takeRequest(ns, user string, p Policy, dry bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	key := ns + "/" + user
	b := s.buckets[key]
	if b == nil {
		b = &bucket{Tokens: float64(p.Burst), At: now}
		if !dry {
			s.buckets[key] = b
		}
	}
	if now.Before(b.SolvedUntil) {
		return true
	}
	tokens := min(float64(p.Burst), b.Tokens+now.Sub(b.At).Seconds()*p.RateLimit)
	allowed := tokens >= 1
	if !dry {
		b.At = now
		b.Tokens = tokens
		if allowed {
			b.Tokens--
		}
	}
	return allowed
}

func contains(values []string, wanted string) bool {
	for _, v := range values {
		if v == wanted {
			return true
		}
	}
	return false
}

func (s *Server) admissionHTTP(mutate bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var review admissionv1.AdmissionReview
		if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&review) != nil || review.Request == nil {
			http.Error(w, "expected AdmissionReview", 400)
			return
		}
		response := s.Admission(r.Context(), review.Request, mutate)
		response.UID = review.Request.UID
		review.Request, review.Response = nil, response
		writeJSON(w, 200, review)
	}
}

func pointer(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1") }
