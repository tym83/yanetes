package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strconv"

	"k8s.io/apimachinery/pkg/util/uuid"

	"github.com/tym83/yanetes/pkg/superapp"
)

func (a *app) plus(args []string) error {
	method := http.MethodGet
	var body any
	if len(args) > 0 {
		switch args[0] {
		case "on", "off":
			p, enabled, err := superapp.LoadPolicy(a.ctx, a.client, a.namespace)
			if err != nil {
				return err
			}
			if !enabled {
				return fmt.Errorf("enable namespace services first")
			}
			p.Plus = args[0] == "on"
			if err := a.savePolicy(p); err != nil {
				return err
			}
		case "redeem":
			flags := flag.NewFlagSet("plus redeem", flag.ContinueOnError)
			id := flags.String("request-id", string(uuid.NewUUID()), "reuse this ID to retry the same redemption")
			if err := flags.Parse(args[1:]); err != nil {
				return err
			}
			if flags.NArg() != 1 {
				return fmt.Errorf("usage: ya plus redeem [--request-id ID] POINTS")
			}
			points, err := strconv.ParseInt(flags.Arg(0), 10, 64)
			if err != nil {
				return err
			}
			fmt.Fprintln(os.Stderr, "Plus request:", *id)
			method, body = http.MethodPost, map[string]any{"id": *id, "points": points}
		case "balance":
		default:
			return fmt.Errorf("usage: ya plus [on|off|balance|redeem]")
		}
	}
	data, err := a.request(method, "/api/plus", nil, body)
	if err != nil {
		return err
	}
	var account struct {
		Active        bool  `json:"active"`
		Earned        int64 `json:"earned"`
		Spent         int64 `json:"spent"`
		Balance       int64 `json:"balance"`
		CPUBonusMilli int64 `json:"cpuBonusMilli"`
	}
	if err := json.Unmarshal(data, &account); err != nil {
		return err
	}
	fmt.Printf("Plus active: %t\nEarned: %d points\nSpent: %d points\nBalance: %d points\nCPU budget bonus: %dm\n", account.Active, account.Earned, account.Spent, account.Balance, account.CPUBonusMilli)
	return nil
}

func (a *app) logs(args []string) error {
	if err := require(args, 1, "logs POD [kubectl log options]"); err != nil {
		return err
	}
	p, enabled, err := superapp.LoadPolicy(a.ctx, a.client, a.namespace)
	if err != nil {
		return err
	}
	if enabled && !p.Plus {
		fmt.Fprintln(os.Stderr, "Advertisement: Plus includes priority placement, cashback points and logs without this message. ya plus on")
	}
	return a.kubectl(nil, append([]string{"logs"}, args...)...)
}
