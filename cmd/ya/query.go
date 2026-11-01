package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/tym83/yanetes/pkg/superapp"
)

func (a *app) search(query string, webmaster bool) error {
	data, err := a.request(http.MethodGet, "/api/search", url.Values{"q": {query}}, nil)
	if err != nil {
		return err
	}
	var result struct {
		Rows    []superapp.SearchRow `json:"rows"`
		Factors int                  `json:"factors"`
		Model   string               `json:"model"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "RESULT\tPOD\tSTATE\tNODE\tSCORE\tREQUESTS")
	for _, row := range result.Rows {
		if row.Sponsored {
			fmt.Fprintf(w, "Advertisement\t%s\t%s\t%s\t%.3f\t%d\n", row.Name, row.Phase, row.Node, row.Score, row.Traffic.Requests)
		}
	}
	fmt.Fprintf(w, "Cluster answer\t%d pods found\t%s\t%d factors\t\t\n", len(result.Rows), result.Model, result.Factors)
	for _, row := range result.Rows {
		if !row.Sponsored {
			fmt.Fprintf(w, "Organic\t%s\t%s\t%s\t%.3f\t%d\n", row.Name, row.Phase, row.Node, row.Score, row.Traffic.Requests)
		}
	}
	_ = w.Flush()
	if webmaster {
		for _, row := range result.Rows {
			fmt.Printf("\n%s: ", row.Name)
			if len(row.Findings) == 0 {
				fmt.Println("included in the index; no restrictions")
			}
			for _, f := range row.Findings {
				fmt.Printf("%s: %s (%.1f ranking penalty)\n", f.Filter, f.Reason, f.Penalty)
			}
			if row.Interview.Stage != "" {
				fmt.Printf("Interview: %s; team: %s; Tank: %s\n", row.Interview.Stage, row.Interview.Team, row.Interview.TankReport)
			}
			if row.Delivery != "" {
				fmt.Println("Lavka:", row.Delivery)
			}
		}
		fmt.Println("\nDevelop pods for people.\nPlaton Shchukin")
	}
	return nil
}

func (a *app) status() error {
	data, err := a.request(http.MethodGet, "/api/status", nil, nil)
	if err != nil {
		return err
	}
	var result struct {
		Namespace string               `json:"namespace"`
		Enabled   bool                 `json:"enabled"`
		Policy    superapp.Policy      `json:"policy"`
		Pods      []superapp.SearchRow `json:"pods"`
		Demand    float64              `json:"demand"`
		Traffic   int                  `json:"traffic"`
		CPU       string               `json:"effectiveCPU"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return err
	}
	fmt.Printf("Namespace: %s\nServices enabled: %t\nTraffic: %d/10\nDemand: x%.2f\nCPU within budget: %s\nOwner: %s\n", result.Namespace, result.Enabled, result.Traffic, result.Demand, result.CPU, result.Policy.Owner)
	fmt.Printf("Plus: %t\n", result.Policy.Plus)
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "POD\tPHASE\tINTERVIEW\tTEAM\tDELIVERY")
	for _, pod := range result.Pods {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", pod.Name, pod.Phase, pod.Interview.Stage, pod.Interview.Team, pod.Delivery)
	}
	return w.Flush()
}

func (a *app) captcha(args []string) error {
	method := http.MethodGet
	var body any
	if len(args) > 0 {
		answer, err := strconv.Atoi(args[0])
		if err != nil {
			return err
		}
		method, body = http.MethodPost, map[string]int{"answer": answer}
	}
	data, err := a.request(method, "/api/captcha", nil, body)
	if err != nil {
		return err
	}
	fmt.Print(string(data))
	return nil
}

func (a *app) alice(args []string) error {
	flags := flag.NewFlagSet("alice", flag.ContinueOnError)
	rudeness := flags.Int("rudeness-level", 7, "response tone from 0 to 10")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *rudeness < 0 || *rudeness > 10 {
		return fmt.Errorf("rudeness-level must be between 0 and 10")
	}
	text := strings.ToLower(strings.Join(flags.Args(), " "))
	if *rudeness >= 7 {
		fmt.Println("Алиса: Сейчас посмотрим, что вы там опять разместили.")
	} else {
		fmt.Println("Алиса: Смотрю состояние кластера.")
	}
	switch {
	case strings.Contains(text, "пробк"), strings.Contains(text, "состояни"), strings.Contains(text, "status"):
		return a.status()
	case strings.Contains(text, "покажи"), strings.Contains(text, "список"), strings.Contains(text, "show"):
		return a.search("", false)
	case strings.HasPrefix(text, "почему "):
		return a.search(strings.TrimPrefix(text, "почему "), true)
	default:
		return fmt.Errorf("Алиса: Я умею «покажи поды», «что с пробками» и «почему ИМЯ». Остальное пока поручите Трекеру")
	}
}
