// Package superapp implements the optional distribution services of Яnetes.
package superapp

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

var InterviewGates = []corev1.PodConditionType{Domain + "/Algorithms", Domain + "/AdvancedCode", Domain + "/Architecture", Domain + "/TeamMatching", HiringGate}

const (
	Domain                                  = "superapp.yanetes.io"
	PolicyName                              = "yanetes-policy"
	SystemNamespace                         = "yanetes-system"
	ControllerUser                          = "system:serviceaccount:" + SystemNamespace + ":superapp"
	HiringGate      corev1.PodConditionType = Domain + "/Hired"
)

// Policy is stored in an ordinary ConfigMap so the overlays also work on upstream.
type Policy struct {
	Hiring               bool    `json:"hiring"`
	Search               bool    `json:"search"`
	Taxi                 bool    `json:"taxi"`
	Lavka                bool    `json:"lavka"`
	Tracker              bool    `json:"tracker"`
	Captcha              bool    `json:"captcha"`
	Museum               bool    `json:"museum"`
	Plus                 bool    `json:"plus"`
	Owner                string  `json:"owner"`
	StageSeconds         float64 `json:"stageSeconds"`
	MonthSeconds         float64 `json:"monthSeconds"`
	BaseCPU              string  `json:"baseCPU"`
	BasePods             int64   `json:"basePods"`
	RateLimit            float64 `json:"rateLimit"`
	Burst                int     `json:"burst"`
	StartDeadlineSeconds float64 `json:"startDeadlineSeconds"`
}

func DefaultPolicy() Policy {
	return Policy{StageSeconds: 10, MonthSeconds: 30 * 24 * 60 * 60, BaseCPU: "4", BasePods: 100,
		RateLimit: 21_800_000, Burst: 1000, StartDeadlineSeconds: 15 * 60}
}

func (p Policy) Validate() error {
	if p.StageSeconds <= 0 || p.MonthSeconds <= 0 || p.StartDeadlineSeconds <= 0 || p.RateLimit <= 0 || p.Burst < 1 || p.BasePods < 1 {
		return fmt.Errorf("clock intervals, rate limit, burst and pod budget must be positive")
	}
	q, err := resource.ParseQuantity(p.BaseCPU)
	if err != nil || q.Sign() <= 0 {
		return fmt.Errorf("baseCPU must be a positive CPU quantity")
	}
	if p.Tracker && p.Owner == "" {
		return fmt.Errorf("tracker requires an owner")
	}
	return nil
}

func LoadPolicy(ctx context.Context, client kubernetes.Interface, ns string) (Policy, bool, error) {
	p := DefaultPolicy()
	obj, err := client.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return p, false, nil
	}
	if err != nil {
		return p, false, err
	}
	if obj.Labels[Domain+"/enabled"] != "true" {
		return p, false, nil
	}
	if obj.DeletionTimestamp != nil {
		return p, false, nil
	}
	cm, err := client.CoreV1().ConfigMaps(ns).Get(ctx, PolicyName, metav1.GetOptions{})
	if err != nil {
		return p, true, err
	}
	if err := json.Unmarshal([]byte(cm.Data["policy.json"]), &p); err != nil {
		return p, true, err
	}
	return p, true, p.Validate()
}

func PolicyMap(ns string, p Policy) *corev1.ConfigMap {
	b, _ := json.MarshalIndent(p, "", "  ")
	return &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: PolicyName, Namespace: ns}, Data: map[string]string{"policy.json": string(b)}}
}

var ticketPattern = regexp.MustCompile(`^[A-Z][A-Z0-9]*-[1-9][0-9]*$`)

func ValidTicket(ticket string) bool { return ticketPattern.MatchString(ticket) }

// Demand keeps the namespace's monetary budget fixed: more expensive CPU buys
// less quota. The base value remains in the policy, so repeated passes do not drift.
func Demand(pending, total int) (float64, int) {
	ratio := float64(pending) / float64(max(1, total))
	return 1 + math.Min(1, ratio)*1.7, int(math.Round(math.Min(1, ratio) * 10))
}

func EffectiveCPU(base string, multiplier float64) resource.Quantity {
	q := resource.MustParse(base)
	return *resource.NewMilliQuantity(max(1, int64(float64(q.MilliValue())/multiplier)), resource.DecimalSI)
}

type Interview struct {
	Stage      string    `json:"stage"`
	Next       time.Time `json:"next"`
	Team       string    `json:"team,omitempty"`
	Attempt    int       `json:"attempt"`
	TankPassed bool      `json:"tankPassed"`
	TankReport string    `json:"tankReport,omitempty"`
	Reason     string    `json:"reason,omitempty"`
}

func NextInterview(in Interview, p Policy, now time.Time, tankDone, tankPassed bool, team string) Interview {
	if in.Stage == "Hired" {
		return in
	}
	if in.Stage == "Rejected" {
		if now.Before(in.Next) {
			return in
		}
		return Interview{Stage: "Algorithms", Next: now, Attempt: in.Attempt + 1}
	}
	if in.Stage == "" {
		return Interview{Stage: "Algorithms", Next: now, Attempt: 1}
	}
	if now.Before(in.Next) {
		return in
	}
	switch in.Stage {
	case "Algorithms":
		if !tankDone {
			return in
		}
		in.TankPassed = tankPassed
		if !tankPassed {
			in.Stage, in.Reason = "Rejected", "The load exercise did not meet the acceptance criteria"
			in.Next = now.Add(time.Duration(p.MonthSeconds * 6 * float64(time.Second)))
			return in
		}
		in.Stage = "AdvancedCode"
	case "AdvancedCode":
		in.Stage = "Architecture"
	case "Architecture":
		in.Stage = "TeamMatching"
	case "TeamMatching":
		if team == "" {
			return in
		}
		in.Stage, in.Team = "Hired", team
	}
	in.Next = now.Add(time.Duration(p.StageSeconds * float64(time.Second)))
	return in
}

type SearchFinding struct {
	Filter  string  `json:"filter"`
	Reason  string  `json:"reason"`
	Penalty float64 `json:"penalty"`
}

func SearchFindings(pod *corev1.Pod, requests int64, age time.Duration) []SearchFinding {
	var findings []SearchFinding
	if pod.Annotations[Domain+"/paid-links"] == "true" {
		findings = append(findings, SearchFinding{"Minusinsk", "Paid ownership links", 10})
	}
	if len(pod.Labels) > 64 {
		findings = append(findings, SearchFinding{"Baden-Baden", "More than 64 labels", 5})
	}
	if requests == 0 && age > 15*time.Minute {
		findings = append(findings, SearchFinding{"AGS", "No traffic in the observation window", 20})
	}
	return findings
}
