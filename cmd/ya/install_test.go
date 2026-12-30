package main

import "testing"

func TestServiceObjects(t *testing.T) {
	outside := serviceObjects("10.0.0.5", 7443)
	if len(outside) != 2 || outside[1]["kind"] != "Endpoints" {
		t.Fatalf("an address outside of the cluster needs Endpoints: %v", outside)
	}
	if _, selects := outside[0]["spec"].(map[string]any)["selector"]; selects {
		t.Fatal("a selector would overwrite the Endpoints")
	}
	inside := serviceObjects("", 7443)
	if len(inside) != 1 || inside[0]["spec"].(map[string]any)["selector"] == nil {
		t.Fatalf("pods of the cluster are found by a selector: %v", inside)
	}
}
