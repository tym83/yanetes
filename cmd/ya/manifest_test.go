package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/tym83/yanetes/pkg/superapp"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func TestHelmRendererPreservesContentAndStampsPodTemplate(t *testing.T) {
	obj := object("apps/v1", "Deployment", "web", "demo", map[string]any{"spec": map[string]any{"template": map[string]any{"metadata": map[string]any{"annotations": map[string]string{"existing": "kept"}}, "spec": map[string]any{"containers": []any{map[string]any{"name": "web", "image": "example"}}}}}})
	stampTicket(obj, "DEV-42")
	b, _ := json.Marshal(obj)
	var output bytes.Buffer
	if err := renderTicket(strings.NewReader("---\n"+string(b)+"\n---\n"), &output, "OPS-7"); err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := yaml.NewYAMLOrJSONDecoder(&output, 4096).Decode(&decoded); err != nil {
		t.Fatal(err)
	}
	ticket, _, _ := unstructured.NestedString(decoded, "spec", "template", "metadata", "annotations", superapp.Domain+"/ticket")
	existing, _, _ := unstructured.NestedString(decoded, "spec", "template", "metadata", "annotations", "existing")
	if ticket != "OPS-7" || existing != "kept" {
		t.Fatal(decoded)
	}
	containers, _, _ := unstructured.NestedSlice(decoded, "spec", "template", "spec", "containers")
	if len(containers) != 1 || containers[0].(map[string]any)["image"] != "example" {
		t.Fatal(decoded)
	}
}
