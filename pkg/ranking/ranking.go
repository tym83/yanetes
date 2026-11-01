// Package ranking applies the distribution's exported CatBoost ranking model.
package ranking

import (
	_ "embed"
	"encoding/json"
	"hash/fnv"
	"math"
	"strings"
	"sync"

	corev1 "k8s.io/api/core/v1"
)

const FeatureCount = 1922

//go:embed model.json
var modelBytes []byte

type split struct {
	Feature int     `json:"float_feature_index"`
	Border  float64 `json:"border"`
	Type    string  `json:"split_type"`
}
type tree struct {
	Splits []split   `json:"splits"`
	Leaves []float64 `json:"leaf_values"`
}
type model struct {
	Trees     []tree            `json:"oblivious_trees"`
	ScaleBias []json.RawMessage `json:"scale_and_bias"`
}

var loaded model
var once sync.Once

// Score evaluates float-only oblivious trees, with the same scale and bias as
// CatBoost. Golden predictions are produced by CatBoost, not by this evaluator.
func Score(features [FeatureCount]float64) float64 {
	once.Do(func() {
		if err := json.Unmarshal(modelBytes, &loaded); err != nil {
			panic(err)
		}
	})
	total := 0.0
	for _, tree := range loaded.Trees {
		index := 0
		for bit, split := range tree.Splits {
			if split.Type != "FloatFeature" {
				panic("ranking model contains a non-float split")
			}
			if features[split.Feature] > split.Border {
				index |= 1 << bit
			}
		}
		total += tree.Leaves[index]
	}
	scale, bias := 1.0, []float64{0}
	if len(loaded.ScaleBias) == 2 {
		_ = json.Unmarshal(loaded.ScaleBias[0], &scale)
		_ = json.Unmarshal(loaded.ScaleBias[1], &bias)
	}
	return total*scale + bias[0]
}

func identity(features *[FeatureCount]float64, text string) {
	h := fnv.New32a()
	_, _ = h.Write([]byte(text))
	features[8+int(h.Sum32())%(FeatureCount-8)]++
}

func PodFeatures(pod *corev1.Pod, requests int64, query string) [FeatureCount]float64 {
	var f [FeatureCount]float64
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue {
			f[0] = 1
		}
	}
	f[1], f[2] = 1, 1
	f[3] = math.Min(1, math.Log1p(float64(requests))/10)
	f[4] = math.Min(1, float64(len(pod.Labels))/64)
	for _, c := range pod.Status.ContainerStatuses {
		f[5] += float64(c.RestartCount) / 10
	}
	f[5] = math.Min(1, f[5])
	if query == "" || strings.Contains(strings.ToLower(pod.Name), strings.ToLower(query)) {
		f[6] = 1
	}
	if pod.DeletionTimestamp != nil {
		f[7] = 1
	}
	identity(&f, "pod="+pod.Name)
	identity(&f, "namespace="+pod.Namespace)
	for k, v := range pod.Labels {
		identity(&f, k+"="+v)
		if query != "" && strings.Contains(strings.ToLower(k+"="+v), strings.ToLower(query)) {
			f[6] = 1
		}
	}
	return f
}

func NodeScore(pod *corev1.Pod, node *corev1.Node, freeCPU, freeMemory float64) float64 {
	f := PodFeatures(pod, 0, "")
	f[0], f[1], f[2] = 1, math.Max(0, math.Min(1, freeCPU)), math.Max(0, math.Min(1, freeMemory))
	identity(&f, "node="+node.Name)
	for k, v := range node.Labels {
		identity(&f, "node:"+k+"="+v)
	}
	return Score(f)
}
