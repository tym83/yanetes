package main

import (
	"context"
	"encoding/json"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	authnv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/tym83/yanetes/pkg/superapp"
)

func main() {
	configPath := flag.String("kubeconfig", "", "controller kubeconfig; in-cluster when empty")
	address := flag.String("listen", ":7443", "HTTPS listen address")
	cert := flag.String("tls-cert", "", "serving certificate")
	key := flag.String("tls-key", "", "serving private key")
	tank := flag.String("tank-runner", "", "executable accepting POD_IP PORT UID and returning a JSON Tank result")
	tokenFile := flag.String("refresh-token-file", "", "renew this external service-account token file; omit for in-cluster tokens")
	flag.Parse()
	if *cert == "" || *key == "" || *tank == "" {
		slog.Error("tls-cert, tls-key and tank-runner are required")
		os.Exit(2)
	}
	cfg, err := clientcmd.BuildConfigFromFlags("", *configPath)
	if err != nil {
		panic(err)
	}
	cfg.QPS, cfg.Burst, cfg.Timeout, cfg.UserAgent = 40, 80, 20*time.Second, "yanetes-superapp"
	client := kubernetes.NewForConfigOrDie(cfg)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if *tokenFile != "" {
		go func() {
			ticker := time.NewTicker(time.Hour)
			defer ticker.Stop()
			for {
				duration := int64(86400)
				token, err := client.CoreV1().ServiceAccounts(superapp.SystemNamespace).CreateToken(ctx, "superapp", &authnv1.TokenRequest{Spec: authnv1.TokenRequestSpec{ExpirationSeconds: &duration}}, metav1.CreateOptions{})
				if err == nil {
					err = os.WriteFile(*tokenFile+".next", []byte(token.Status.Token+"\n"), 0600)
					if err == nil {
						err = os.Rename(*tokenFile+".next", *tokenFile)
					}
				}
				if err != nil {
					slog.Error("renew controller token", "err", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	}
	service := superapp.New(client, func(ctx context.Context, pod *corev1.Pod) superapp.TankResult {
		port := int32(0)
		for _, c := range pod.Spec.Containers {
			if len(c.Ports) > 0 {
				port = c.Ports[0].ContainerPort
				break
			}
		}
		if port == 0 {
			return superapp.TankResult{Error: "The algorithmic exercise needs an HTTP containerPort"}
		}
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, *tank, pod.Status.PodIP, strconv.Itoa(int(port)), string(pod.UID))
		command.Stderr = os.Stderr
		output, err := command.Output()
		var result superapp.TankResult
		if json.Unmarshal(output, &result) != nil {
			result.Error = "Tank runner returned no valid report"
		}
		if err != nil {
			result.Passed = false
			result.Error = err.Error() + ": " + result.Error
		}
		return result
	})
	go service.Run(ctx)
	server := &http.Server{Addr: *address, Handler: service.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	slog.Info("superapp is serving", "listen", *address)
	if err := server.ListenAndServeTLS(*cert, *key); err != nil && err != http.ErrServerClosed {
		slog.Error("serve", "err", err)
		os.Exit(1)
	}
}
