package superapp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
)

const PlusLedgerName = "yanetes-plus-ledger"

// Credit and redemption identities share one versioned object, so a retry or
// process restart cannot award the same pod twice or spend points twice.
type PlusLedger struct {
	Credited    map[string]bool  `json:"credited"`
	Redemptions map[string]int64 `json:"redemptions"`
}

func (p PlusLedger) Spent() int64 {
	var total int64
	for _, points := range p.Redemptions {
		total += points
	}
	return total
}

func (s *Server) loadPlus(ctx context.Context, ns string) (*corev1.ConfigMap, PlusLedger, error) {
	ledger := PlusLedger{Credited: map[string]bool{}, Redemptions: map[string]int64{}}
	cm, err := s.Client.CoreV1().ConfigMaps(ns).Get(ctx, PlusLedgerName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		cm = &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: PlusLedgerName, Namespace: ns}}
		return cm, ledger, nil
	}
	if err != nil {
		return nil, ledger, err
	}
	if err := json.Unmarshal([]byte(cm.Data["ledger.json"]), &ledger); err != nil {
		return nil, ledger, err
	}
	if ledger.Credited == nil || ledger.Redemptions == nil {
		return nil, ledger, fmt.Errorf("Plus ledger is incomplete")
	}
	return cm, ledger, nil
}

func (s *Server) changePlus(ctx context.Context, ns string, change func(*PlusLedger) (bool, error)) (PlusLedger, error) {
	var result PlusLedger
	err := retry.OnError(retry.DefaultBackoff, func(err error) bool { return apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err) }, func() error {
		cm, ledger, err := s.loadPlus(ctx, ns)
		if err != nil {
			return err
		}
		changed, err := change(&ledger)
		result = ledger
		if err != nil || !changed {
			return err
		}
		data, err := json.Marshal(ledger)
		if err != nil {
			return err
		}
		fresh := cm.Data == nil
		cm.Data = map[string]string{"ledger.json": string(data)}
		if fresh {
			_, err = s.Client.CoreV1().ConfigMaps(ns).Create(ctx, cm, metav1.CreateOptions{})
		} else {
			_, err = s.Client.CoreV1().ConfigMaps(ns).Update(ctx, cm, metav1.UpdateOptions{})
		}
		return err
	})
	return result, err
}

func (s *Server) creditPlus(ctx context.Context, ns string, pods []corev1.Pod) error {
	_, err := s.changePlus(ctx, ns, func(ledger *PlusLedger) (bool, error) {
		changed := false
		for _, pod := range pods {
			if pod.UID == "" || pod.DeletionTimestamp != nil || ledger.Credited[string(pod.UID)] {
				continue
			}
			for _, condition := range pod.Status.Conditions {
				if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
					// Bound the persistent ledger below the ConfigMap size limit.
					if len(ledger.Credited) >= 4096 {
						return false, fmt.Errorf("Plus ledger reached its 4096-pod capacity")
					}
					ledger.Credited[string(pod.UID)], changed = true, true
					break
				}
			}
		}
		return changed, nil
	})
	return err
}

func (s *Server) plusCPU(ctx context.Context, ns string, policy Policy) (string, error) {
	if !policy.Plus {
		return policy.BaseCPU, nil
	}
	_, ledger, err := s.loadPlus(ctx, ns)
	if err != nil {
		return "", err
	}
	base := resource.MustParse(policy.BaseCPU)
	base.Add(*resource.NewMilliQuantity(ledger.Spent()*100, resource.DecimalSI))
	return base.String(), nil
}

var redemptionID = regexp.MustCompile(`^[a-zA-Z0-9-]{1,64}$`)

func (s *Server) redeemPlus(ctx context.Context, ns, id string, points int64) (PlusLedger, error) {
	if !redemptionID.MatchString(id) || points < 1 || points > 10000 {
		return PlusLedger{}, fmt.Errorf("a request ID and 1..10000 points are required")
	}
	return s.changePlus(ctx, ns, func(ledger *PlusLedger) (bool, error) {
		if previous, exists := ledger.Redemptions[id]; exists {
			if previous != points {
				return false, fmt.Errorf("request ID already used with a different amount")
			}
			return false, nil
		}
		if int64(len(ledger.Credited))-ledger.Spent() < points {
			return false, fmt.Errorf("insufficient Plus points")
		}
		ledger.Redemptions[id] = points
		return true, nil
	})
}

func (s *Server) plusHTTP(w http.ResponseWriter, r *http.Request) {
	ns := r.URL.Query().Get("namespace")
	p, enabled, err := LoadPolicy(r.Context(), s.Client, ns)
	if err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	if !enabled {
		http.Error(w, "namespace services are disabled", 409)
		return
	}
	var ledger PlusLedger
	switch r.Method {
	case http.MethodGet:
		_, ledger, err = s.loadPlus(r.Context(), ns)
	case http.MethodPost:
		if r.Context().Value(userKey{}).(string) != p.Owner || !p.Plus || p.Museum {
			http.Error(w, "Plus redemption requires the active subscription owner and a writable namespace", 403)
			return
		}
		var request struct {
			ID     string `json:"id"`
			Points int64  `json:"points"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&request) != nil {
			http.Error(w, "invalid redemption", 400)
			return
		}
		ledger, err = s.redeemPlus(r.Context(), ns, request.ID, request.Points)
	default:
		http.Error(w, "GET or POST required", 405)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), 409)
		return
	}
	bonus := int64(0)
	if p.Plus {
		bonus = ledger.Spent() * 100
	}
	writeJSON(w, 200, map[string]any{"active": p.Plus, "earned": len(ledger.Credited), "spent": ledger.Spent(),
		"balance": int64(len(ledger.Credited)) - ledger.Spent(), "cpuBonusMilli": bonus})
}
