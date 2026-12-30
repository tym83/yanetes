package main

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"testing"

	"k8s.io/client-go/rest"
)

// With tls-server-name in the kubeconfig, the services still show their own certificate.
func TestRequestIgnoresNameOfAPIServer(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.URL.Query().Get("namespace")))
	}))
	defer server.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	a := &app{ctx: context.Background(), endpoint: server.URL, namespace: "shop",
		config: &rest.Config{Host: "https://api", TLSClientConfig: rest.TLSClientConfig{CAData: ca, ServerName: "demo.yanetes.svc"}}}
	got, err := a.request(http.MethodGet, "/api/status", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "shop" {
		t.Errorf("answered %q", got)
	}
}
