package superapp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var Brands = map[string]string{"Taxi": "Go", "Beru": "Market", "Dengi": "YuMoney", "Zen": "VK", "YandexNV": "Nebius"}

// Kubernetes keeps one kind across a CRD's versions. Branding and its spec field
// change through conversion; ya rebrand can also copy ordinary named resources.
func ConvertProduct(object map[string]any, version string) (map[string]any, error) {
	if version != "products.yanetes.io/v1alpha1" && version != "products.yanetes.io/v1" {
		return nil, fmt.Errorf("unknown product version %s", version)
	}
	copyBytes, _ := json.Marshal(object)
	var out map[string]any
	_ = json.Unmarshal(copyBytes, &out)
	spec, _ := out["spec"].(map[string]any)
	if spec == nil {
		spec = map[string]any{}
		out["spec"] = spec
	}
	brand, _ := spec["brand"].(string)
	if strings.HasSuffix(version, "/v1") {
		if name, ok := Brands[brand]; ok {
			spec["brand"] = name
		}
		if value, ok := spec["rides"]; ok {
			spec["trips"] = value
			delete(spec, "rides")
		}
	} else {
		for old, current := range Brands {
			if brand == current {
				spec["brand"] = old
				break
			}
		}
		if value, ok := spec["trips"]; ok {
			spec["rides"] = value
			delete(spec, "trips")
		}
	}
	out["apiVersion"] = version
	return out, nil
}

func conversionHTTP(w http.ResponseWriter, r *http.Request) {
	var review struct {
		APIVersion string `json:"apiVersion"`
		Kind       string `json:"kind"`
		Request    *struct {
			UID     string           `json:"uid"`
			Desired string           `json:"desiredAPIVersion"`
			Objects []map[string]any `json:"objects"`
		} `json:"request"`
	}
	if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&review) != nil || review.Request == nil {
		http.Error(w, "expected ConversionReview", 400)
		return
	}
	objects := make([]map[string]any, 0, len(review.Request.Objects))
	result := metav1.Status{Status: "Success"}
	for _, obj := range review.Request.Objects {
		converted, err := ConvertProduct(obj, review.Request.Desired)
		if err != nil {
			result.Status, result.Message = "Failure", err.Error()
			break
		}
		objects = append(objects, converted)
	}
	writeJSON(w, 200, map[string]any{"apiVersion": "apiextensions.k8s.io/v1", "kind": "ConversionReview", "response": map[string]any{"uid": review.Request.UID, "convertedObjects": objects, "result": result}})
}
