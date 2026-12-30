// ya is the distribution's cluster client and service console.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/tym83/yanetes/pkg/superapp"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

type app struct {
	ctx                                                  context.Context
	client                                               kubernetes.Interface
	dynamic                                              dynamic.Interface
	config                                               *rest.Config
	kubeconfig, contextName, namespace, endpoint, source string
}

func main() {
	a := &app{ctx: context.Background()}
	flag.StringVar(&a.kubeconfig, "kubeconfig", os.Getenv("KUBECONFIG"), "cluster kubeconfig")
	flag.StringVar(&a.contextName, "context", "", "cluster context")
	flag.StringVar(&a.namespace, "n", "default", "namespace")
	flag.StringVar(&a.endpoint, "superapp", "https://superapp.yanetes-system.svc", "superapp HTTPS endpoint")
	flag.StringVar(&a.source, "source", "/work/src", "source tree containing benchmark helpers")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "ya [--kubeconfig FILE --context NAME -n NS] COMMAND\nCommands: install, enable, disable, policy, get, status, webmaster, proxy, captcha, approve, apply, team, node, alice, museum, product, rebrand, split, sell, lavka, helm, nih, release, bench, kubectl")
	}
	flag.Parse()
	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	if flag.Arg(0) == "render-ticket" {
		if flag.NArg() != 2 || !superapp.ValidTicket(flag.Arg(1)) {
			fail(fmt.Errorf("render-ticket requires QUEUE-123"))
		}
		if err := renderTicket(os.Stdin, os.Stdout, flag.Arg(1)); err != nil {
			fail(err)
		}
		return
	}
	loading := clientcmd.NewDefaultClientConfigLoadingRules()
	if a.kubeconfig != "" {
		loading.ExplicitPath = a.kubeconfig
	}
	loader := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loading, &clientcmd.ConfigOverrides{CurrentContext: a.contextName})
	var err error
	a.config, err = loader.ClientConfig()
	if err != nil {
		fail(err)
	}
	raw, err := loader.RawConfig()
	if err != nil {
		fail(err)
	}
	if a.contextName == "" {
		a.contextName = raw.CurrentContext
	}
	if a.kubeconfig == "" {
		a.kubeconfig = loading.GetDefaultFilename()
	}
	a.config.Timeout, a.config.UserAgent = 30*time.Second, "ya"
	a.client = kubernetes.NewForConfigOrDie(a.config)
	a.dynamic = dynamic.NewForConfigOrDie(a.config)
	if err := a.run(flag.Args()); err != nil {
		fail(err)
	}
}

func fail(err error) { fmt.Fprintln(os.Stderr, "ya:", err); os.Exit(1) }
func require(args []string, n int, usage string) error {
	if len(args) < n {
		return fmt.Errorf("usage: ya %s", usage)
	}
	return nil
}

func (a *app) run(args []string) error {
	switch args[0] {
	case "install":
		return a.install(args[1:])
	case "enable", "policy":
		return a.policy(args[0], args[1:])
	case "disable":
		return a.disable()
	case "get":
		if len(args) > 1 && (args[1] == "pods" || args[1] == "po") {
			return a.search(strings.Join(args[2:], " "), false)
		}
		return a.kubectl(nil, args...)
	case "status":
		return a.status()
	case "webmaster":
		return a.search(strings.Join(args[1:], " "), true)
	case "proxy":
		if err := require(args, 2, "proxy SERVICE[/PATH]"); err != nil {
			return err
		}
		body, err := a.request(http.MethodGet, "/api/proxy/"+args[1], nil, nil)
		if err != nil {
			return err
		}
		fmt.Print(string(body))
		return nil
	case "captcha":
		return a.captcha(args[1:])
	case "plus":
		return a.plus(args[1:])
	case "logs":
		return a.logs(args[1:])
	case "approve":
		return a.approve(args[1:])
	case "apply":
		return a.apply(args[1:])
	case "team":
		return a.team(args[1:])
	case "node":
		return a.node(args[1:])
	case "alice":
		return a.alice(args[1:])
	case "museum":
		return a.museum(args[1:])
	case "product", "rebrand":
		return a.product(args[0], args[1:])
	case "split", "sell":
		return a.migrate(args[0], args[1:])
	case "lavka":
		return a.lavka(args[1:])
	case "helm":
		return a.helm(args[1:])
	case "nih":
		return a.nih()
	case "release":
		return a.release(args[1:])
	case "bench":
		if err := require(args, 2, "bench UNIQUE_TAG"); err != nil {
			return err
		}
		return execute(nil, "sh", a.source+"/hack/bench/run.sh", a.kubeconfig, a.contextName, args[1])
	case "kubectl":
		return a.kubectl(nil, args[1:]...)
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func execute(input io.Reader, command string, args ...string) error {
	cmd := exec.Command(command, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = input, os.Stdout, os.Stderr
	return cmd.Run()
}

func (a *app) kubectl(input io.Reader, args ...string) error {
	base := []string{"--kubeconfig", a.kubeconfig, "--context", a.contextName, "--namespace", a.namespace}
	return execute(input, "kubectl", append(base, args...)...)
}

func (a *app) request(method, path string, query url.Values, value any) ([]byte, error) {
	if query == nil {
		query = url.Values{}
	}
	query.Set("namespace", a.namespace)
	base, err := url.Parse(a.endpoint)
	if err != nil {
		return nil, err
	}
	if base.Scheme != "https" {
		return nil, fmt.Errorf("superapp endpoint must use HTTPS")
	}
	base.Path, base.RawQuery = path, query.Encode()
	var body io.Reader
	if value != nil {
		data, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(a.ctx, method, base.String(), body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	// A kubeconfig may name the certificate to expect from the API server. The
	// services are at another address and have one of their own.
	config := rest.CopyConfig(a.config)
	config.TLSClientConfig.ServerName = ""
	client, err := rest.HTTPClientFor(config)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("%s: %s", response.Status, strings.TrimSpace(string(data)))
	}
	return data, nil
}
