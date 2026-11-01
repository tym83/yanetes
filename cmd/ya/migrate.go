package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"hash/fnv"
	"os"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/tym83/yanetes/pkg/superapp"
)

type transfer struct {
	Resource  schema.GroupVersionResource
	Source    *unstructured.Unstructured
	Namespace string
	Copy      *unstructured.Unstructured
}

// Transfers declarations, not running processes or volume contents. Generated
// pods, service-account tokens, ownership UIDs and allocated addresses stay behind.
func (a *app) migrate(action string, args []string) error {
	flags := flag.NewFlagSet(action, flag.ContinueOnError)
	config := flags.String("to-kubeconfig", "", "destination cluster kubeconfig")
	contextName := flags.String("to-context", "", "destination context")
	prefix := flags.String("to-prefix", a.namespace, "destination namespace or split namespace prefix")
	move := flags.Bool("move", false, "remove source declarations after every destination object is verified")
	discount := flags.Float64("discount", .5, "discount recorded in the transfer receipt")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *config == "" || *contextName == "" || *discount < 0 || *discount > 1 {
		return fmt.Errorf("destination kubeconfig and context are required; discount must be 0..1")
	}
	cfg, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(&clientcmd.ClientConfigLoadingRules{ExplicitPath: *config}, &clientcmd.ConfigOverrides{CurrentContext: *contextName}).ClientConfig()
	if err != nil {
		return err
	}
	target, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return err
	}
	if cfg.Host == a.config.Host && (action != "split" && *prefix == a.namespace) {
		return fmt.Errorf("source and destination are the same namespace")
	}
	resources := []schema.GroupVersionResource{{Version: "v1", Resource: "configmaps"}, {Version: "v1", Resource: "secrets"}, {Version: "v1", Resource: "serviceaccounts"}, {Group: "apps", Version: "v1", Resource: "deployments"}, {Version: "v1", Resource: "services"}}
	var transfers []transfer
	for _, resource := range resources {
		list, err := a.dynamic.Resource(resource).Namespace(a.namespace).List(a.ctx, metav1.ListOptions{})
		if err != nil {
			return err
		}
		for i := range list.Items {
			obj := &list.Items[i]
			if obj.GetDeletionTimestamp() != nil || len(obj.GetOwnerReferences()) > 0 || obj.GetName() == "default" || obj.GetName() == "kube-root-ca.crt" || strings.HasPrefix(obj.GetName(), "yanetes-") {
				continue
			}
			if resource.Resource == "secrets" {
				typ, _, _ := unstructured.NestedString(obj.Object, "type")
				if typ == "kubernetes.io/service-account-token" {
					continue
				}
			}
			namespaces := []string{*prefix}
			if action == "split" {
				if resource.Resource == "configmaps" || resource.Resource == "secrets" || resource.Resource == "serviceaccounts" {
					namespaces = []string{*prefix + "-ru", *prefix + "-intl"}
				} else {
					group := obj.GetLabels()["app.kubernetes.io/part-of"]
					if group == "" {
						group = obj.GetLabels()["app"]
					}
					if group == "" {
						group = obj.GetName()
					}
					hash := fnv.New32a()
					_, _ = hash.Write([]byte(group))
					jurisdiction := "ru"
					if hash.Sum32()%2 == 1 {
						jurisdiction = "intl"
					}
					namespaces = []string{*prefix + "-" + jurisdiction}
				}
			}
			for _, ns := range namespaces {
				copy := obj.DeepCopy()
				copy.SetNamespace(ns)
				copy.SetResourceVersion("")
				copy.SetUID("")
				copy.SetCreationTimestamp(metav1.Time{})
				copy.SetGeneration(0)
				copy.SetManagedFields(nil)
				copy.SetOwnerReferences(nil)
				copy.SetFinalizers(nil)
				delete(copy.Object, "status")
				annotations := copy.GetAnnotations()
				if annotations == nil {
					annotations = map[string]string{}
				}
				delete(annotations, "kubectl.kubernetes.io/last-applied-configuration")
				annotations[superapp.Domain+"/origin"] = a.namespace + "/" + resource.Resource + "/" + obj.GetName()
				annotations[superapp.Domain+"/discount"] = fmt.Sprint(*discount)
				copy.SetAnnotations(annotations)
				if resource.Resource == "services" {
					clusterIP, _, _ := unstructured.NestedString(copy.Object, "spec", "clusterIP")
					for _, field := range []string{"clusterIP", "clusterIPs", "healthCheckNodePort", "ipFamilies", "ipFamilyPolicy"} {
						unstructured.RemoveNestedField(copy.Object, "spec", field)
					}
					if clusterIP == "None" {
						_ = unstructured.SetNestedField(copy.Object, "None", "spec", "clusterIP")
					}
					ports, _, _ := unstructured.NestedSlice(copy.Object, "spec", "ports")
					for _, raw := range ports {
						if port, ok := raw.(map[string]any); ok {
							delete(port, "nodePort")
						}
					}
					_ = unstructured.SetNestedSlice(copy.Object, ports, "spec", "ports")
				}
				if resource.Resource == "serviceaccounts" {
					delete(copy.Object, "secrets")
				}
				transfers = append(transfers, transfer{resource, obj.DeepCopy(), ns, copy})
			}
		}
	}
	// Check every destination before changing anything. Existing user objects are
	// never overwritten by a reorganization.
	for _, transfer := range transfers {
		_, err := target.Resource(transfer.Resource).Namespace(transfer.Namespace).Get(a.ctx, transfer.Copy.GetName(), metav1.GetOptions{})
		if !apierrors.IsNotFound(err) {
			if err == nil {
				return fmt.Errorf("destination already contains %s/%s/%s", transfer.Namespace, transfer.Resource.Resource, transfer.Copy.GetName())
			}
			return err
		}
	}
	nsResource := schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}
	created := map[string]bool{}
	for _, transfer := range transfers {
		if !created[transfer.Namespace] {
			_, err := target.Resource(nsResource).Create(a.ctx, &unstructured.Unstructured{Object: object("v1", "Namespace", transfer.Namespace, "", nil)}, metav1.CreateOptions{})
			if err != nil && !apierrors.IsAlreadyExists(err) {
				return err
			}
			created[transfer.Namespace] = true
		}
		result, err := target.Resource(transfer.Resource).Namespace(transfer.Namespace).Create(a.ctx, transfer.Copy, metav1.CreateOptions{})
		if err != nil {
			return err
		}
		verified, err := target.Resource(transfer.Resource).Namespace(transfer.Namespace).Get(a.ctx, result.GetName(), metav1.GetOptions{})
		if err != nil || verified.GetUID() != result.GetUID() {
			return fmt.Errorf("destination verification failed for %s", result.GetName())
		}
		fmt.Printf("%s/%s → %s/%s\n", transfer.Resource.Resource, transfer.Source.GetName(), transfer.Namespace, result.GetName())
	}
	if *move {
		deleted := map[string]bool{}
		for _, transfer := range transfers {
			uid := transfer.Source.GetUID()
			revision := transfer.Source.GetResourceVersion()
			key := string(uid)
			if deleted[key] {
				continue
			}
			if err := a.dynamic.Resource(transfer.Resource).Namespace(a.namespace).Delete(a.ctx, transfer.Source.GetName(), metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &revision}}); err != nil {
				return err
			}
			deleted[key] = true
		}
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"declarationsTransferred": len(transfers), "sourceRemoved": *move, "discount": *discount, "volumeDataTransferred": false})
}
