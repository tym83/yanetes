package superapp

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func releaseSecret(tickets ...string) []byte {
	manifest := ""
	for i, ticket := range tickets {
		manifest += fmt.Sprintf("---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: item-%d\n  annotations:\n    %s/ticket: %s\n", i, Domain, ticket)
	}
	var packed bytes.Buffer
	z := gzip.NewWriter(&packed)
	_ = json.NewEncoder(z).Encode(map[string]string{"manifest": manifest})
	_ = z.Close()
	b, _ := json.Marshal(corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "sh.helm.release.v1.web.v1"}, Type: "helm.sh/release.v1", Data: map[string][]byte{"release": []byte(base64.StdEncoding.EncodeToString(packed.Bytes()))}})
	return b
}

func TestHelmBookkeepingStillRequiresOneApprovedTicket(t *testing.T) {
	if helmTicket(releaseSecret("DEV-42", "OPS-7")) != "" || helmTicket(releaseSecret("")) != "" {
		t.Fatal("mixed or missing tickets accepted")
	}
	p := DefaultPolicy()
	p.Tracker, p.Owner = true, "owner"
	s, req := fixture(p)
	req.Resource.Resource, req.Object.Raw = "secrets", releaseSecret("DEV-42", "DEV-42")
	if s.Admission(context.Background(), req, false).Allowed {
		t.Fatal("unapproved Helm release admitted")
	}
	_, _ = s.Client.CoreV1().ConfigMaps("demo").Create(context.Background(), &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "yanetes-tickets"}, Data: map[string]string{"DEV-42": "owner"}}, metav1.CreateOptions{})
	if result := s.Admission(context.Background(), req, false); !result.Allowed {
		t.Fatal(result)
	}
}
