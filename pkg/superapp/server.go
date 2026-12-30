package superapp

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	authnv1 "k8s.io/api/authentication/v1"
	authzv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"

	"github.com/tym83/yanetes/pkg/ranking"
)

type Traffic struct {
	Requests int64     `json:"requests"`
	Last     time.Time `json:"last"`
	TotalMS  float64   `json:"total_ms"`
	Errors   int64     `json:"errors"`
}
type TankResult struct {
	Passed   bool   `json:"passed"`
	Requests int    `json:"requests"`
	Errors   int    `json:"errors"`
	Report   string `json:"report"`
	Error    string `json:"error,omitempty"`
}
type TankRunner func(context.Context, *corev1.Pod) TankResult

type Server struct {
	Client    kubernetes.Interface
	Now       func() time.Time
	Tank      TankRunner
	mu        sync.Mutex
	buckets   map[string]*bucket
	traffic   map[string]Traffic
	jobs      map[string]bool
	tankSlots chan struct{}
}

func New(client kubernetes.Interface, tank TankRunner) *Server {
	return &Server{Client: client, Now: time.Now, Tank: tank, buckets: map[string]*bucket{}, traffic: map[string]Traffic{}, jobs: map[string]bool{}, tankSlots: make(chan struct{}, 2)}
}

func writeJSON(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	mux.HandleFunc("/mutate", s.admissionHTTP(true))
	mux.HandleFunc("/validate", s.admissionHTTP(false))
	mux.HandleFunc("/convert", conversionHTTP)
	mux.HandleFunc("/api/status", s.authorized("list", "pods", s.statusHTTP))
	mux.HandleFunc("/api/search", s.authorized("list", "pods", s.searchHTTP))
	mux.HandleFunc("/api/captcha", s.authorized("create", "pods", s.captchaHTTP))
	mux.HandleFunc("/api/proxy/", s.authorized("get", "services/proxy", s.proxyHTTP))
	mux.HandleFunc("/api/plus", func(w http.ResponseWriter, r *http.Request) {
		verb := "get"
		if r.Method == http.MethodPost {
			verb = "update"
		}
		s.authorized(verb, "configmaps", s.plusHTTP)(w, r)
	})
	return mux
}

type userKey struct{}

// The extension checks both identity and namespace permissions; knowing its URL
// is not permission to inspect workloads or route traffic through them.
func (s *Server) authorized(verb, resource string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ns := r.URL.Query().Get("namespace")
		if ns == "" {
			http.Error(w, "namespace is required", 400)
			return
		}
		header := r.Header.Get("Authorization")
		if !strings.HasPrefix(header, "Bearer ") {
			http.Error(w, "bearer token required", 401)
			return
		}
		review, err := s.Client.AuthenticationV1().TokenReviews().Create(r.Context(), &authnv1.TokenReview{Spec: authnv1.TokenReviewSpec{Token: strings.TrimPrefix(header, "Bearer ")}}, metav1.CreateOptions{})
		if err != nil || !review.Status.Authenticated {
			http.Error(w, "authentication failed", 401)
			return
		}
		u := review.Status.User
		parts := strings.SplitN(resource, "/", 2)
		attrs := &authzv1.ResourceAttributes{Namespace: ns, Verb: verb, Resource: parts[0]}
		if len(parts) == 2 {
			attrs.Subresource = parts[1]
		}
		extra := map[string]authzv1.ExtraValue{}
		for k, v := range u.Extra {
			extra[k] = authzv1.ExtraValue(v)
		}
		access, err := s.Client.AuthorizationV1().SubjectAccessReviews().Create(r.Context(), &authzv1.SubjectAccessReview{Spec: authzv1.SubjectAccessReviewSpec{User: u.Username, UID: u.UID, Groups: u.Groups, Extra: extra, ResourceAttributes: attrs}}, metav1.CreateOptions{})
		if err != nil || !access.Status.Allowed {
			http.Error(w, "namespace access denied", 403)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u.Username)))
	}
}

type SearchRow struct {
	Name      string          `json:"name"`
	Node      string          `json:"node"`
	Phase     corev1.PodPhase `json:"phase"`
	Sponsored bool            `json:"sponsored"`
	Score     float64         `json:"score"`
	Findings  []SearchFinding `json:"findings"`
	Traffic   Traffic         `json:"traffic"`
	Interview Interview       `json:"interview"`
	Delivery  string          `json:"delivery"`
}

func (s *Server) Rows(ctx context.Context, ns, query string) ([]SearchRow, error) {
	pods, err := s.Client.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	traffic := make(map[string]Traffic, len(s.traffic))
	for k, v := range s.traffic {
		traffic[k] = v
	}
	s.mu.Unlock()
	rows := make([]SearchRow, 0, len(pods.Items))
	for _, pod := range pods.Items {
		tr := traffic[string(pod.UID)]
		requests := tr.Requests
		if s.Now().Sub(tr.Last) > 15*time.Minute {
			requests = 0
		}
		features := ranking.PodFeatures(&pod, requests, query)
		sponsored := pod.Annotations[Domain+"/sponsored"] == "true"
		if query != "" && features[6] == 0 && !sponsored {
			continue
		}
		findings := SearchFindings(&pod, requests, s.Now().Sub(pod.CreationTimestamp.Time))
		score := ranking.Score(features)
		for _, f := range findings {
			score -= f.Penalty
		}
		var interview Interview
		_ = json.Unmarshal([]byte(pod.Annotations[Domain+"/interview"]), &interview)
		rows = append(rows, SearchRow{Name: pod.Name, Node: pod.Spec.NodeName, Phase: pod.Status.Phase, Sponsored: sponsored,
			Score: score, Findings: findings, Traffic: tr, Interview: interview, Delivery: pod.Annotations[Domain+"/delivery"]})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Sponsored != rows[j].Sponsored {
			return rows[i].Sponsored
		}
		if rows[i].Score == rows[j].Score {
			return rows[i].Name < rows[j].Name
		}
		return rows[i].Score > rows[j].Score
	})
	return rows, nil
}

func (s *Server) searchHTTP(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Rows(r.Context(), r.URL.Query().Get("namespace"), r.URL.Query().Get("q"))
	if err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	writeJSON(w, 200, map[string]any{"rows": rows, "factors": ranking.FeatureCount, "model": "CatBoost/YetiRank", "signature": "Platon Shchukin"})
}

func (s *Server) statusHTTP(w http.ResponseWriter, r *http.Request) {
	ns := r.URL.Query().Get("namespace")
	p, enabled, err := LoadPolicy(r.Context(), s.Client, ns)
	if err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	rows, err := s.Rows(r.Context(), ns, "")
	if err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	pending := 0
	for _, row := range rows {
		if row.Phase == corev1.PodPending {
			pending++
		}
	}
	multiplier, traffic := Demand(pending, len(rows))
	if !p.Taxi {
		multiplier = 1
	}
	baseCPU, err := s.plusCPU(r.Context(), ns, p)
	if err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	cpu := EffectiveCPU(baseCPU, multiplier)
	writeJSON(w, 200, map[string]any{"namespace": ns, "enabled": enabled, "policy": p, "pods": rows,
		"demand": multiplier, "traffic": traffic, "effectiveCPU": cpu.String(), "observedAt": s.Now()})
}

func (s *Server) captchaHTTP(w http.ResponseWriter, r *http.Request) {
	ns, user := r.URL.Query().Get("namespace"), r.Context().Value(userKey{}).(string)
	s.mu.Lock()
	defer s.mu.Unlock()
	key := ns + "/" + user
	b := s.buckets[key]
	if b == nil {
		b = &bucket{At: s.Now()}
		s.buckets[key] = b
	}
	if r.Method == http.MethodGet {
		var random [8]byte
		if _, err := rand.Read(random[:]); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		b.A, b.B = int(binary.LittleEndian.Uint32(random[:4])%90)+10, int(binary.LittleEndian.Uint32(random[4:])%90)+10
		writeJSON(w, 200, map[string]any{"question": fmt.Sprintf("%d + %d = ?", b.A, b.B), "account": user})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "GET or POST required", 405)
		return
	}
	var answer struct {
		Answer int `json:"answer"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&answer) != nil || b.A == 0 || answer.Answer != b.A+b.B {
		http.Error(w, "answer is incorrect or no challenge exists", 403)
		return
	}
	b.A, b.B, b.SolvedUntil = 0, 0, s.Now().Add(time.Hour)
	writeJSON(w, 200, map[string]any{"solvedUntil": b.SolvedUntil, "account": user})
}

// Proxy uses the same ranking as search to choose a ready service endpoint.
// Counters are observations of real requests, not annotations supplied as traffic.
func (s *Server) proxyHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET required", 405)
		return
	}
	ns := r.URL.Query().Get("namespace")
	path := strings.TrimPrefix(r.URL.Path, "/api/proxy/")
	name, tail, _ := strings.Cut(path, "/")
	svc, err := s.Client.CoreV1().Services(ns).Get(r.Context(), name, metav1.GetOptions{})
	if err != nil || len(svc.Spec.Selector) == 0 || len(svc.Spec.Ports) == 0 {
		http.Error(w, "service has no selectable endpoints", 503)
		return
	}
	pods, err := s.Client.CoreV1().Pods(ns).List(r.Context(), metav1.ListOptions{LabelSelector: labels.SelectorFromSet(svc.Spec.Selector).String()})
	if err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	var chosen *corev1.Pod
	best := -1e100
	for i := range pods.Items {
		pod := &pods.Items[i]
		f := ranking.PodFeatures(pod, 0, "")
		if f[0] != 1 || pod.Status.PodIP == "" || pod.DeletionTimestamp != nil {
			continue
		}
		s.mu.Lock()
		tr := s.traffic[string(pod.UID)]
		s.mu.Unlock()
		f = ranking.PodFeatures(pod, tr.Requests, "")
		score := ranking.Score(f)
		for _, finding := range SearchFindings(pod, tr.Requests, s.Now().Sub(pod.CreationTimestamp.Time)) {
			score -= finding.Penalty
		}
		if score > best {
			chosen, best = pod, score
		}
	}
	if chosen == nil {
		http.Error(w, "AGS: no ready service endpoints", 503)
		return
	}
	port := svc.Spec.Ports[0].TargetPort.IntValue()
	if port == 0 {
		for _, c := range chosen.Spec.Containers {
			for _, p := range c.Ports {
				if p.Name == svc.Spec.Ports[0].TargetPort.StrVal {
					port = int(p.ContainerPort)
				}
			}
		}
	}
	if port == 0 {
		port = int(svc.Spec.Ports[0].Port)
	}
	query := r.URL.Query()
	query.Del("namespace")
	target := url.URL{Scheme: "http", Host: net.JoinHostPort(chosen.Status.PodIP, strconv.Itoa(port)), Path: "/" + tail, RawQuery: query.Encode()}
	request, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, target.String(), nil)
	start := time.Now()
	response, err := (&http.Client{Timeout: 10 * time.Second}).Do(request)
	s.mu.Lock()
	tr := s.traffic[string(chosen.UID)]
	tr.Requests++
	tr.Last = s.Now()
	tr.TotalMS += float64(time.Since(start)) / float64(time.Millisecond)
	if err != nil || response.StatusCode >= 500 {
		tr.Errors++
	}
	s.traffic[string(chosen.UID)] = tr
	s.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	defer response.Body.Close()
	w.Header().Set("X-Yanetes-Endpoint", chosen.Name)
	w.Header().Set("Content-Type", response.Header.Get("Content-Type"))
	w.WriteHeader(response.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(response.Body, 4<<20))
}
