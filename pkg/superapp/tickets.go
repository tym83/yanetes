package superapp

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/yaml"
)

// Events and controller-maintained routing/history are consequences of admitted
// declarations. They still require Kubernetes RBAC, but not a separate ticket.
func requiresTicket(resource metav1.GroupVersionResource) bool {
	return !((resource.Group == "" && (resource.Resource == "events" || resource.Resource == "endpoints")) ||
		(resource.Group == "events.k8s.io" && resource.Resource == "events") ||
		(resource.Group == "discovery.k8s.io" && resource.Resource == "endpointslices") ||
		(resource.Group == "apps" && resource.Resource == "controllerrevisions"))
}

// Helm stores its rendered manifest in a compressed release Secret. The CLI
// post-renderer stamps every declaration; require one common ticket and then
// check its owner approval in the normal admission path.
func helmTicket(raw []byte) string {
	var secret corev1.Secret
	if json.Unmarshal(raw, &secret) != nil || secret.Type != "helm.sh/release.v1" {
		return ""
	}
	packed, err := base64.StdEncoding.DecodeString(string(secret.Data["release"]))
	if err != nil {
		return ""
	}
	z, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return ""
	}
	defer z.Close()
	data, err := io.ReadAll(io.LimitReader(z, 4<<20))
	if err != nil {
		return ""
	}
	var release struct {
		Manifest string `json:"manifest"`
	}
	if json.Unmarshal(data, &release) != nil {
		return ""
	}
	decoder := yaml.NewYAMLOrJSONDecoder(strings.NewReader(release.Manifest), 4096)
	ticket := ""
	for {
		var obj struct {
			Metadata metav1.ObjectMeta `json:"metadata"`
		}
		if err := decoder.Decode(&obj); err == io.EOF {
			return ticket
		} else if err != nil {
			return ""
		}
		if obj.Metadata.Name == "" {
			continue
		}
		current := obj.Metadata.Annotations[Domain+"/ticket"]
		if !ValidTicket(current) || (ticket != "" && ticket != current) {
			return ""
		}
		ticket = current
	}
}
