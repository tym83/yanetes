package ranking

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

func TestMatchesCatBoostPredictions(t *testing.T) {
	b, err := os.ReadFile("predictions.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden struct {
		Features    [][FeatureCount]float64 `json:"features"`
		Predictions []float64               `json:"predictions"`
	}
	if err := json.Unmarshal(b, &golden); err != nil {
		t.Fatal(err)
	}
	for i, f := range golden.Features {
		if got := Score(f); math.Abs(got-golden.Predictions[i]) > 1e-9 {
			t.Fatalf("sample %d: got %.12f, CatBoost %.12f", i, got, golden.Predictions[i])
		}
	}
}
