package main

import (
	"fmt"
	"strings"

	"github.com/tym83/yanetes/pkg/superapp"
)

type setup struct {
	policy  func(*superapp.Policy)
	objects string
}

func node(name, cpu, spec string) string {
	return fmt.Sprintf("kind: Node\nmetadata: {name: %s}\nspec: {%s}\nstatus: {capacity: {cpu: %q}}", name, spec, cpu)
}

func pod(name, meta, cpu, spec string) string {
	return fmt.Sprintf("kind: Pod\nmetadata: {name: %s%s}\nspec:\n  containers: [{name: main, image: example, resources: {requests: {cpu: %q}}}]%s", name, meta, cpu, spec)
}

func class(name string, value int) string {
	return fmt.Sprintf("kind: PriorityClass\nmetadata: {name: %s}\nvalue: %d", name, value)
}

func objects(documents ...string) string { return strings.Join(documents, "\n---\n") }

func manyLabels() string {
	labels := make([]string, 70)
	for i := range labels {
		labels[i] = fmt.Sprintf("best-shop-%d: cheap", i)
	}
	return "{" + strings.Join(labels, ", ") + "}"
}

const pinned = "\n  nodeSelector: {kubernetes.io/hostname: %s}"

var setups = map[string]setup{
	"placement": {objects: objects(
		node("oak", "4", `taints: [{key: dedicated, value: index, effect: NoSchedule}]`),
		node("elm", "2", ""),
		node("ash", "2", ""),
		pod("ledger", "", "1500m", fmt.Sprintf(pinned, "ash")),
	)},
	"priority": {objects: objects(
		class("ordinary", 100), class("important", 2000),
		class("batch", 1), class("books", 500), class("sales", 1000),
		node("oak", "4", ""), node("elm", "4", ""),
		pod("shop", "", "4", "\n  priorityClassName: sales"+fmt.Sprintf(pinned, "oak")),
		pod("report", "", "2", "\n  priorityClassName: batch"+fmt.Sprintf(pinned, "elm")),
		pod("ledger", "", "1", "\n  priorityClassName: books"+fmt.Sprintf(pinned, "elm")),
	)},
	"search": {policy: func(p *superapp.Policy) { p.Search = true }, objects: objects(
		node("oak", "8", ""),
		pod("bakery", `, annotations: {lab/age: 5m, superapp.yanetes.io/paid-links: "true"}`, "100m", ""),
		pod("florist", ", annotations: {lab/age: 6m}, labels: "+manyLabels(), "100m", ""),
		pod("museum", ", annotations: {lab/age: 720h}", "100m", ""),
		pod("tailor", ", annotations: {lab/age: 2m}, labels: {app: tailor}", "100m", ""),
	)},
	"interview": {policy: func(p *superapp.Policy) { p.Hiring = true }, objects: node("oak", "8", "")},
	"ticket":    {policy: func(p *superapp.Policy) { p.Search, p.Tracker, p.Owner = true, true, "anna" }, objects: node("oak", "8", "")},
}
