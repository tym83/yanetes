package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func ask(t *testing.T, l *lab, r request) answer {
	t.Helper()
	a, err := try(t, l, r)
	if err != nil {
		t.Fatalf("%+v: %v", r, err)
	}
	return a
}

func try(t *testing.T, l *lab, r request) (answer, error) {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	out, err := l.serve(context.Background(), string(b))
	var a answer
	if err == nil {
		if err := json.Unmarshal([]byte(out), &a); err != nil {
			t.Fatal(err)
		}
	}
	return a, err
}

// Applied again, a Deployment leaves no pod of its former self.
func TestApplyReplaces(t *testing.T) {
	l := &lab{}
	ask(t, l, request{Op: "open", Lab: "placement"})
	manifest := `
kind: Deployment
metadata: {name: search}
spec:
  replicas: 3
  selector: {matchLabels: {app: search}}
  template:
    metadata: {labels: {app: search}}
    spec: {containers: [{name: main, image: example, resources: {requests: {cpu: 1500m}}}]}`
	for range 3 {
		if n := len(ask(t, l, request{Op: "apply", Manifest: manifest}).Pods); n != 4 {
			t.Fatalf("%d pods, want ledger and 3 replicas", n)
		}
	}
	a := ask(t, l, request{Op: "apply", Manifest: strings.ReplaceAll(manifest, "1500m", "100m")})
	for _, p := range a.Pods {
		if p.Name != "ledger" && p.CPU != "100m" {
			t.Errorf("%s is left over with %s", p.Name, p.CPU)
		}
	}
}

func TestRefusals(t *testing.T) {
	l := &lab{}
	if _, err := try(t, l, request{Op: "show"}); err == nil {
		t.Error("answered before a lab was opened")
	}
	ask(t, l, request{Op: "open", Lab: "priority"})
	for _, manifest := range []string{"kind: Node\nmetadata: {name: big}", "kind: Pod\nmetadata: {}", "kind: Pod\nmetadata: {name: a}\nspec: {}", "kind: [", "kind: Pod\nmetadata: {name: a}\nspec: {priorityClassName: none, containers: [{name: a}]}", "kind: Pod\nmetadata: {name: a}\nspec: {containers: [{name: a, cpu: 1}]}"} {
		if _, err := try(t, l, request{Op: "apply", Manifest: manifest}); err == nil {
			t.Errorf("accepted %q", manifest)
		}
	}
}
