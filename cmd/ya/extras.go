package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/tym83/yanetes/pkg/superapp"
)

func (a *app) lavka(args []string) error {
	if err := require(args, 1, "lavka IMAGE [IMAGE ...]"); err != nil {
		return err
	}
	a.namespace = superapp.SystemNamespace
	volumes, mounts := []any{}, []any{}
	for i, image := range args {
		name := fmt.Sprintf("image-%d", i)
		volumes = append(volumes, map[string]any{"name": name, "image": map[string]any{"reference": image, "pullPolicy": "IfNotPresent"}})
		mounts = append(mounts, map[string]any{"name": name, "mountPath": "/images/" + name, "readOnly": true})
	}
	labels := map[string]string{"app": "yanetes-lavka", superapp.Domain + "/owned": "true"}
	return a.applyObjects(object("apps/v1", "DaemonSet", "yanetes-lavka", a.namespace, map[string]any{"spec": map[string]any{
		"selector": map[string]any{"matchLabels": labels}, "template": map[string]any{"metadata": map[string]any{"labels": labels}, "spec": map[string]any{
			"containers": []any{map[string]any{"name": "dark-store", "image": "registry.k8s.io/pause:3.10", "volumeMounts": mounts}}, "volumes": volumes,
		}}}}))
}

func (a *app) helm(args []string) error {
	flags := flag.NewFlagSet("helm", flag.ContinueOnError)
	elements := flags.Bool("elements", true, "install Elements alongside the chart")
	ticket := flags.String("ticket", "", "approved Tracker ticket for the chart and Elements")
	if err := flags.Parse(args); err != nil {
		return err
	}
	args = flags.Args()
	if len(args) == 0 {
		return fmt.Errorf("usage: ya helm [--elements=false] install RELEASE CHART [helm flags]")
	}
	if *elements && (args[0] == "install" || args[0] == "upgrade") {
		fmt.Println("[x] Install Elements in this namespace (--elements=false to deselect)")
	}
	if *ticket != "" && (args[0] == "install" || args[0] == "upgrade") {
		if !superapp.ValidTicket(*ticket) {
			return fmt.Errorf("ticket must have QUEUE-123 format")
		}
		binary, err := os.Executable()
		if err != nil {
			return err
		}
		args = append(args, "--post-renderer", binary, "--post-renderer-args=render-ticket", "--post-renderer-args="+*ticket)
	}
	base := []string{"--kubeconfig", a.kubeconfig, "--kube-context", a.contextName, "--namespace", a.namespace}
	if err := execute(nil, "helm", append(base, args...)...); err != nil {
		return err
	}
	if !*elements || (args[0] != "install" && args[0] != "upgrade") {
		return nil
	}
	labels := map[string]string{"app": "yanetes-elements", superapp.Domain + "/owned": "true"}
	deployment := object("apps/v1", "Deployment", "yanetes-elements", a.namespace, map[string]any{"spec": map[string]any{"replicas": 1,
		"selector": map[string]any{"matchLabels": labels}, "template": map[string]any{"metadata": map[string]any{"labels": labels, "annotations": map[string]string{superapp.Domain + "/sponsored": "true", superapp.Domain + "/team": "Elements"}},
			"spec": map[string]any{"containers": []any{map[string]any{"name": "elements", "image": "registry.k8s.io/e2e-test-images/agnhost:2.57", "args": []string{"netexec", "--http-port=8080"}, "ports": []any{map[string]any{"containerPort": 8080}}, "resources": map[string]any{"requests": map[string]string{"cpu": "10m", "memory": "16Mi"}}}}}}}})
	if *ticket != "" {
		stampTicket(deployment, *ticket)
	}
	return a.applyObjects(deployment)
}

func (a *app) nih() error {
	components := []struct{ Path, Name, Why string }{
		{"yapi/src", "yapi", "C++ coroutines and direct YDB transactions; etcd compatibility is unnecessary for our own API server"},
		{"pkg/nanny", "nanny", "Controllers sharing client-go informers and the distribution's reconciliation rules"},
		{"pkg/yplanner", "yplanner", "Placement from an event-fed cache, node sampling and asynchronous binding"},
		{"pkg/superapp", "superapp", "Namespace services expressed through ordinary admission and Kubernetes objects"},
		{"pkg/ranking", "ranking", "An exported CatBoost model; 1922 inputs and independent inference checks"},
	}
	for _, component := range components {
		lines, files := 0, 0
		err := filepath.WalkDir(filepath.Join(a.source, component.Path), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			ext := filepath.Ext(path)
			if ext != ".go" && ext != ".cpp" && ext != ".hpp" {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			lines += strings.Count(string(b), "\n")
			files++
			return nil
		})
		if err != nil {
			return err
		}
		fmt.Printf("%s: %d source lines, %d files\n  %s\n", component.Name, lines, files, component.Why)
	}
	fmt.Println("Counts include tests and reused upstream ideas; generated schemas and model data are excluded.")
	return nil
}

func cityEdge(name string, first bool) rune {
	letters := []rune{}
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) {
			letters = append(letters, r)
		}
	}
	if len(letters) == 0 {
		return 0
	}
	if first {
		return letters[0]
	}
	return letters[len(letters)-1]
}

func (a *app) release(args []string) error {
	name := "yanetes-releases"
	client := a.client.CoreV1().ConfigMaps(superapp.SystemNamespace)
	cm, err := client.Get(a.ctx, name, metav1.GetOptions{})
	fresh := apierrors.IsNotFound(err)
	if fresh {
		cm = &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: superapp.SystemNamespace}, Data: map[string]string{"cities": "Магадан\nНаходка\nАрзамас\nСнежинск"}}
	} else if err != nil {
		return err
	}
	cities := strings.Split(cm.Data["cities"], "\n")
	if len(args) == 0 {
		fmt.Println(strings.Join(cities, " → "))
		return nil
	}
	next := strings.Join(args, " ")
	if cityEdge(cities[len(cities)-1], false) != cityEdge(next, true) {
		return fmt.Errorf("%s must start with %c", next, cityEdge(cities[len(cities)-1], false))
	}
	for _, city := range cities {
		if strings.EqualFold(city, next) {
			return fmt.Errorf("release city %s has already been used", next)
		}
	}
	cities = append(cities, next)
	cm.Data["cities"] = strings.Join(cities, "\n")
	if fresh {
		_, err = client.Create(a.ctx, cm, metav1.CreateOptions{})
	} else {
		_, err = client.Update(a.ctx, cm, metav1.UpdateOptions{})
	}
	if err == nil {
		data, _ := json.Marshal(cities)
		fmt.Println(string(data))
	}
	return err
}
