package main

import (
	"encoding/json"
	"io"

	"github.com/tym83/yanetes/pkg/superapp"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func stampTicket(obj map[string]any, ticket string) {
	// Objects built by the CLI contain typed maps; unstructured helpers require
	// JSON-shaped maps at every level, including template labels/annotations.
	data, _ := json.Marshal(obj)
	var normalized map[string]any
	_ = json.Unmarshal(data, &normalized)
	for key, value := range normalized {
		obj[key] = value
	}
	u := &unstructured.Unstructured{Object: obj}
	annotations := u.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations[superapp.Domain+"/ticket"] = ticket
	u.SetAnnotations(annotations)
	if _, found, _ := unstructured.NestedMap(obj, "spec", "template"); found {
		_ = unstructured.SetNestedField(obj, ticket, "spec", "template", "metadata", "annotations", superapp.Domain+"/ticket")
	}
	if _, found, _ := unstructured.NestedMap(obj, "spec", "jobTemplate"); found {
		_ = unstructured.SetNestedField(obj, ticket, "spec", "jobTemplate", "metadata", "annotations", superapp.Domain+"/ticket")
		_ = unstructured.SetNestedField(obj, ticket, "spec", "jobTemplate", "spec", "template", "metadata", "annotations", superapp.Domain+"/ticket")
	}
}

// Helm's post-renderer receives YAML on stdin. Keep release bookkeeping and
// workload templates tied to the same explicitly approved change ticket.
func renderTicket(input io.Reader, output io.Writer, ticket string) error {
	decoder := yaml.NewYAMLOrJSONDecoder(input, 4096)
	for {
		var obj map[string]any
		if err := decoder.Decode(&obj); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		if len(obj) == 0 {
			continue
		}
		stampTicket(obj, ticket)
		if _, err := io.WriteString(output, "---\n"); err != nil {
			return err
		}
		if err := json.NewEncoder(output).Encode(obj); err != nil {
			return err
		}
	}
}
