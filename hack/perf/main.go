// perf loads an API server the way a big cluster does and prints what it
// took: creations per second and latency percentiles. The same run against
// yapi on YDB and against kube-apiserver on etcd is the comparison.
//
//	perf -kubeconfig k nodes 30001        # KWOK-managed fake nodes
//	perf -kubeconfig k pods 100000 ns     # pods spread over those nodes
//	perf -kubeconfig k lists 200          # full lists of nodes and pods
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

const kwokNode = "kwok.x-k8s.io/node"

func main() {
	kubeconfig := flag.String("kubeconfig", os.Getenv("KUBECONFIG"), "kubeconfig of the server under test")
	workers := flag.Int("workers", 200, "requests in flight")
	contextName := flag.String("context", "", "kubeconfig context")
	format := flag.String("format", "protobuf", "request and response format: json or protobuf")
	jsonOutput := flag.Bool("json", false, "emit a JSON measurement")
	namespace := flag.String("namespace", "", "namespace to list pods from")
	expectedNodes := flag.Int("expected-nodes", -1, "fail a list with a different number of KWOK nodes")
	expectedPods := flag.Int("expected-pods", -1, "fail a list with a different number of pods")
	flag.Parse()
	if flag.NArg() < 2 {
		fmt.Fprintln(os.Stderr, "usage: perf [flags] nodes|pods|lists COUNT [NAMESPACE]")
		os.Exit(2)
	}
	cfg, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		&clientcmd.ClientConfigLoadingRules{ExplicitPath: *kubeconfig},
		&clientcmd.ConfigOverrides{CurrentContext: *contextName},
	).ClientConfig()
	if err != nil {
		panic(err)
	}
	cfg.QPS, cfg.Burst = -1, 0 // no client-side throttling: the server is what we measure
	cfg.Timeout = 300 * time.Second
	cfg.DisableCompression = true // byte counts describe the chosen representation, without gzip
	switch *format {
	case "json":
		cfg.ContentType = "application/json"
	case "protobuf":
		cfg.ContentType = "application/vnd.kubernetes.protobuf"
	default:
		fmt.Fprintln(os.Stderr, "format must be json or protobuf")
		os.Exit(2)
	}
	cfg.AcceptContentTypes = cfg.ContentType
	wire := &wireStats{types: map[string]int{}}
	cfg.WrapTransport = func(next http.RoundTripper) http.RoundTripper { return &measuredTransport{next, wire} }
	client := kubernetes.NewForConfigOrDie(cfg)
	count, err := strconv.Atoi(flag.Arg(1))
	if err != nil || count < 1 || *workers < 1 {
		fmt.Fprintln(os.Stderr, "COUNT and workers must be positive integers")
		os.Exit(2)
	}
	ctx := context.Background()
	measure := func(what string, concurrency int, do func(int) error) {
		wire.reset()
		result := run(what, count, concurrency, do)
		result.Format = *format
		result.ResponseBytes, result.ContentTypes = wire.snapshot()
		if *jsonOutput {
			if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
				panic(err)
			}
		} else {
			result.print()
		}
		if result.Failed > 0 {
			os.Exit(1)
		}
	}
	switch flag.Arg(0) {
	case "nodes":
		measure("create node", *workers, func(i int) error {
			_, err := client.CoreV1().Nodes().Create(ctx, fakeNode(i), metav1.CreateOptions{})
			return err
		})
	case "pods":
		ns := flag.Arg(2)
		if ns == "" {
			ns = "perf"
		}
		if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}}, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
			panic(err)
		}
		// Pods wait for the namespace's default service account, as admission does.
		ready := false
		for range 300 {
			if _, err := client.CoreV1().ServiceAccounts(ns).Get(ctx, "default", metav1.GetOptions{}); err == nil {
				ready = true
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if !ready {
			fmt.Fprintln(os.Stderr, "default service account did not become available")
			os.Exit(1)
		}
		measure("create pod", *workers, func(i int) error {
			_, err := client.CoreV1().Pods(ns).Create(ctx, fakePod(i), metav1.CreateOptions{})
			return err
		})
	case "lists":
		measure("list nodes+pods", min(*workers, 8), func(int) error {
			nodes, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{LabelSelector: "type=kwok"})
			if err != nil {
				return err
			}
			if *expectedNodes >= 0 && len(nodes.Items) != *expectedNodes {
				return fmt.Errorf("listed %d nodes, expected %d", len(nodes.Items), *expectedNodes)
			}
			pods, err := client.CoreV1().Pods(*namespace).List(ctx, metav1.ListOptions{ResourceVersion: "0"})
			if err != nil {
				return err
			}
			if *expectedPods >= 0 && len(pods.Items) != *expectedPods {
				return fmt.Errorf("listed %d pods, expected %d", len(pods.Items), *expectedPods)
			}
			return nil
		})
	default:
		fmt.Fprintln(os.Stderr, "unknown scenario", flag.Arg(0))
		os.Exit(2)
	}
}

func fakeNode(i int) *corev1.Node {
	capacity := corev1.ResourceList{
		corev1.ResourceCPU:    resource.MustParse("32"),
		corev1.ResourceMemory: resource.MustParse("256Gi"),
		corev1.ResourcePods:   resource.MustParse("110"),
	}
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:        fmt.Sprintf("kwok-%05d", i),
			Labels:      map[string]string{"type": "kwok", "kubernetes.io/hostname": fmt.Sprintf("kwok-%05d", i)},
			Annotations: map[string]string{kwokNode: "fake", "node.alpha.kubernetes.io/ttl": "0"},
		},
		Spec: corev1.NodeSpec{Taints: []corev1.Taint{{Key: kwokNode, Value: "fake", Effect: corev1.TaintEffectNoSchedule}}},
		Status: corev1.NodeStatus{
			Capacity: capacity, Allocatable: capacity,
			NodeInfo: corev1.NodeSystemInfo{KubeletVersion: "fake", OperatingSystem: "linux", Architecture: "amd64"},
		},
	}
}

func fakePod(i int) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: fmt.Sprintf("perf-%07d", i), Labels: map[string]string{"app": "perf"}},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{
				Name: "app", Image: "fake",
				Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("64Mi"),
				}},
			}},
			NodeSelector: map[string]string{"type": "kwok"},
			Tolerations:  []corev1.Toleration{{Key: kwokNode, Operator: corev1.TolerationOpExists, Effect: corev1.TaintEffectNoSchedule}},
		},
	}
}

// run does count requests with workers in flight and reports throughput
// and latency percentiles.
func run(what string, count, workers int, do func(int) error) measurement {
	latencies := make([]time.Duration, count)
	var next, failed atomic.Int64
	var firstErr error
	var once sync.Once
	start := time.Now()
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1) - 1)
				if i >= count {
					return
				}
				t := time.Now()
				if err := do(i); err != nil {
					failed.Add(1)
					once.Do(func() { firstErr = err })
				}
				latencies[i] = time.Since(t)
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)
	sort.Slice(latencies, func(a, b int) bool { return latencies[a] < latencies[b] })
	pct := func(p float64) time.Duration { return latencies[min(len(latencies)-1, int(float64(len(latencies))*p))] }
	result := measurement{Scenario: what, Count: count, Workers: workers, Seconds: elapsed.Seconds(),
		PerSecond: float64(count-int(failed.Load())) / elapsed.Seconds(), Failed: failed.Load(),
		LatencyMS: map[string]float64{}}
	for label, duration := range map[string]time.Duration{"p50": pct(.5), "p90": pct(.9), "p99": pct(.99), "max": latencies[len(latencies)-1]} {
		result.LatencyMS[label] = float64(duration) / float64(time.Millisecond)
	}
	if firstErr != nil {
		result.FirstError = firstErr.Error()
	}
	return result
}

type measurement struct {
	Scenario      string             `json:"scenario"`
	Format        string             `json:"format"`
	Count         int                `json:"count"`
	Workers       int                `json:"workers"`
	Seconds       float64            `json:"seconds"`
	PerSecond     float64            `json:"successful_per_second"`
	Failed        int64              `json:"failed"`
	FirstError    string             `json:"first_error,omitempty"`
	LatencyMS     map[string]float64 `json:"latency_ms"`
	ResponseBytes int64              `json:"response_bytes"`
	ContentTypes  map[string]int     `json:"response_content_types"`
}

func (m measurement) print() {
	fmt.Printf("%s: %d in %.3fs, %.0f/s, p50 %.0fms, p90 %.0fms, p99 %.0fms, max %.0fms, failed %d\n",
		m.Scenario, m.Count, m.Seconds, m.PerSecond, m.LatencyMS["p50"], m.LatencyMS["p90"], m.LatencyMS["p99"], m.LatencyMS["max"], m.Failed)
	if m.FirstError != "" {
		fmt.Println("  first error:", m.FirstError)
	}
}

type wireStats struct {
	mu    sync.Mutex
	bytes atomic.Int64
	types map[string]int
}

func (w *wireStats) reset() {
	w.bytes.Store(0)
	w.mu.Lock()
	w.types = map[string]int{}
	w.mu.Unlock()
}

func (w *wireStats) snapshot() (int64, map[string]int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.bytes.Load(), w.types
}

type measuredTransport struct {
	next http.RoundTripper
	wire *wireStats
}

func (t *measuredTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	response, err := t.next.RoundTrip(r)
	if err == nil {
		t.wire.mu.Lock()
		t.wire.types[response.Header.Get("Content-Type")]++
		t.wire.mu.Unlock()
		response.Body = &measuredBody{response.Body, &t.wire.bytes}
	}
	return response, err
}

type measuredBody struct {
	io.ReadCloser
	bytes *atomic.Int64
}

func (b *measuredBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.bytes.Add(int64(n))
	return n, err
}
