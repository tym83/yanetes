package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"

	"github.com/tym83/yanetes/pkg/superapp"
)

func object(api, kind, name, namespace string, fields map[string]any) map[string]any {
	if fields == nil {
		fields = map[string]any{}
	}
	meta := map[string]any{"name": name, "labels": map[string]string{superapp.Domain + "/owned": "true"}}
	if namespace != "" {
		meta["namespace"] = namespace
	}
	fields["apiVersion"], fields["kind"], fields["metadata"] = api, kind, meta
	return fields
}

func (a *app) applyObjects(items ...map[string]any) error {
	// Apply concrete kinds separately: kubectl validates generic v1/List through
	// the legacy OpenAPI v2 protobuf endpoint, while concrete kinds use v3.
	for _, item := range items {
		data, err := json.Marshal(item)
		if err != nil {
			return err
		}
		if err := a.kubectl(bytes.NewReader(data), "apply", "-f", "-"); err != nil {
			return err
		}
	}
	return nil
}

// serviceObjects is how the cluster reaches the superapp service: at a fixed
// address outside of it, or in its own pods when ip is empty.
func serviceObjects(ip string, port int) []map[string]any {
	spec := map[string]any{"ports": []any{map[string]any{"name": "https", "port": 443, "targetPort": port}}}
	service := object("v1", "Service", "superapp", superapp.SystemNamespace, map[string]any{"spec": spec})
	if ip == "" {
		spec["selector"] = map[string]string{"app": "superapp"}
		return []map[string]any{service}
	}
	return []map[string]any{service, object("v1", "Endpoints", "superapp", superapp.SystemNamespace, map[string]any{"subsets": []any{
		map[string]any{"addresses": []any{map[string]string{"ip": ip}}, "ports": []any{map[string]any{"name": "https", "port": port}}}}})}
}

func (a *app) install(args []string) error {
	flags := flag.NewFlagSet("install", flag.ContinueOnError)
	ip := flags.String("endpoint-ip", "", "IP of the running superapp service")
	inCluster := flags.Bool("in-cluster", false, "the service runs in this cluster, in pods labelled app=superapp of "+superapp.SystemNamespace)
	port := flags.Int("port", 7443, "HTTPS service port")
	caFile := flags.String("ca-file", "", "CA that signed the superapp serving certificate")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if (net.ParseIP(*ip) == nil) != *inCluster || *caFile == "" || *port < 1 || *port > 65535 {
		return fmt.Errorf("install requires --endpoint-ip IP or --in-cluster, --ca-file FILE and a valid port")
	}
	ca, err := os.ReadFile(*caFile)
	if err != nil {
		return err
	}
	bundle := base64.StdEncoding.EncodeToString(ca)
	ns := superapp.SystemNamespace
	a.namespace = ns
	if err := a.applyObjects(object("v1", "Namespace", ns, "", nil)); err != nil {
		return err
	}
	if err := a.applyObjects(serviceObjects(*ip, *port)...); err != nil {
		return err
	}
	if err := a.applyObjects(
		object("v1", "ServiceAccount", "superapp", ns, nil),
		object("rbac.authorization.k8s.io/v1", "Role", "superapp-token", ns, map[string]any{"rules": []any{map[string]any{"apiGroups": []string{""}, "resources": []string{"serviceaccounts/token"}, "resourceNames": []string{"superapp"}, "verbs": []string{"create"}}}}),
		object("rbac.authorization.k8s.io/v1", "RoleBinding", "superapp-token", ns, map[string]any{"roleRef": map[string]string{"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": "superapp-token"}, "subjects": []any{map[string]string{"kind": "ServiceAccount", "name": "superapp", "namespace": ns}}}),
		object("rbac.authorization.k8s.io/v1", "ClusterRole", "yanetes-superapp", "", map[string]any{"rules": []any{
			map[string]any{"apiGroups": []string{""}, "resources": []string{"namespaces", "nodes", "pods", "pods/status", "services", "configmaps", "resourcequotas"}, "verbs": []string{"get", "list", "watch", "create", "update", "patch"}},
			map[string]any{"apiGroups": []string{""}, "resources": []string{"pods/binding", "events"}, "verbs": []string{"create", "patch", "update"}},
			map[string]any{"apiGroups": []string{""}, "resources": []string{"pods", "resourcequotas"}, "verbs": []string{"delete"}},
			map[string]any{"apiGroups": []string{"authentication.k8s.io"}, "resources": []string{"tokenreviews"}, "verbs": []string{"create"}},
			map[string]any{"apiGroups": []string{"authorization.k8s.io"}, "resources": []string{"subjectaccessreviews"}, "verbs": []string{"create"}},
		}}),
		object("rbac.authorization.k8s.io/v1", "ClusterRoleBinding", "yanetes-superapp", "", map[string]any{
			"roleRef":  map[string]string{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "yanetes-superapp"},
			"subjects": []any{map[string]string{"kind": "ServiceAccount", "name": "superapp", "namespace": ns}},
		}),
		object("scheduling.k8s.io/v1", "PriorityClass", "ya-economy", "", map[string]any{"value": 1000, "globalDefault": false, "description": "Economy placement"}),
		object("scheduling.k8s.io/v1", "PriorityClass", "ya-comfort-plus", "", map[string]any{"value": 2000, "globalDefault": false, "description": "Comfort+ placement"}),
		object("scheduling.k8s.io/v1", "PriorityClass", "ya-plus", "", map[string]any{"value": 3000, "globalDefault": false, "description": "Plus subscriber placement"}),
	); err != nil {
		return err
	}
	for _, mutating := range []bool{true, false} {
		kind, suffix, path := "ValidatingWebhookConfiguration", "validate", "/validate"
		resources, groups := []string{"*"}, []string{"*"}
		if mutating {
			kind, suffix, path = "MutatingWebhookConfiguration", "mutate", "/mutate"
			resources, groups = []string{"pods"}, []string{""}
		}
		hook := map[string]any{"name": suffix + "." + superapp.Domain, "admissionReviewVersions": []string{"v1"}, "sideEffects": "None", "failurePolicy": "Fail", "timeoutSeconds": 10,
			"clientConfig":      map[string]any{"service": map[string]any{"name": "superapp", "namespace": ns, "path": path, "port": 443}, "caBundle": bundle},
			"namespaceSelector": map[string]any{"matchLabels": map[string]string{superapp.Domain + "/enabled": "true"}},
			"rules":             []any{map[string]any{"operations": []string{"CREATE", "UPDATE", "DELETE"}, "apiGroups": groups, "apiVersions": []string{"*"}, "resources": resources, "scope": "Namespaced"}}}
		if err := a.applyObjects(object("admissionregistration.k8s.io/v1", kind, "yanetes-"+suffix, "", map[string]any{"webhooks": []any{hook}})); err != nil {
			return err
		}
	}
	versions := []any{}
	for _, version := range []string{"v1alpha1", "v1"} {
		field := "rides"
		if version == "v1" {
			field = "trips"
		}
		versions = append(versions, map[string]any{"name": version, "served": true, "storage": version == "v1", "schema": map[string]any{"openAPIV3Schema": map[string]any{"type": "object", "properties": map[string]any{
			"spec": map[string]any{"type": "object", "properties": map[string]any{"brand": map[string]string{"type": "string"}, field: map[string]any{"type": "array", "items": map[string]any{"type": "object", "x-kubernetes-preserve-unknown-fields": true}}}},
		}}}})
	}
	return a.applyObjects(object("apiextensions.k8s.io/v1", "CustomResourceDefinition", "products.products.yanetes.io", "", map[string]any{"spec": map[string]any{
		"group": "products.yanetes.io", "scope": "Namespaced", "names": map[string]any{"plural": "products", "singular": "product", "kind": "Product", "shortNames": []string{"yaproduct"}}, "versions": versions,
		"conversion": map[string]any{"strategy": "Webhook", "webhook": map[string]any{"conversionReviewVersions": []string{"v1"}, "clientConfig": map[string]any{"service": map[string]any{"name": "superapp", "namespace": ns, "path": "/convert", "port": 443}, "caBundle": bundle}}},
	}}))
}
