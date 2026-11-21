// Command rso is the sign-in helper for RSO Cloud Kubernetes clusters.
//
// A cluster's kubeconfig holds no secret: it tells kubectl to run
//
//	rso kubernetes token --cluster=<name> --tenant=<tenant>
//
// which signs in to the platform (a service account, or an access token of
// your own account) and asks it for a token for that cluster. The token
// lasts minutes and carries the rights your account has in the tenant at
// that moment, the way `aws eks get-token` works.
//
// Credentials come from the environment, the same variables the Terraform
// provider reads: RSO_SERVICE_ACCOUNT_NAME and RSO_SERVICE_ACCOUNT_SECRET, or
// RSO_ACCESS_TOKEN.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/theorigamicorporation/terraform-provider-rso/internal/client"
)

const usage = `rso: sign-in helper for RSO Cloud Kubernetes clusters

  rso kubernetes token      --cluster=<name> --tenant=<tenant> [--ttl=900] [--api=<url>]
      Prints a short-lived credential for kubectl (an ExecCredential).
      This is what a cluster's kubeconfig runs; you rarely type it yourself.

  rso kubernetes kubeconfig --cluster=<name> --tenant=<tenant> [--api=<url>]
      Prints a kubeconfig for the cluster. It contains no secret.

Sign-in, from the environment:
  RSO_SERVICE_ACCOUNT_NAME + RSO_SERVICE_ACCOUNT_SECRET   a service account
  RSO_ACCESS_TOKEN                                        an access token of your account
`

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout, os.Getenv); err != nil {
		fmt.Fprintln(os.Stderr, "rso:", err)
		os.Exit(1)
	}
}

type options struct {
	cluster string
	tenant  string
	api     string
	ttl     int
}

func run(ctx context.Context, args []string, out io.Writer, env func(string) string) error {
	if len(args) < 2 || args[0] != "kubernetes" {
		fmt.Fprint(out, usage)
		if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
			return nil
		}
		return errors.New("unknown command")
	}
	flags := flag.NewFlagSet("rso kubernetes "+args[1], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var o options
	flags.StringVar(&o.cluster, "cluster", "", "cluster name")
	flags.StringVar(&o.tenant, "tenant", env("RSO_TENANT"), "tenant id")
	flags.StringVar(&o.api, "api", env("RSO_API_URL"), "GraphQL API endpoint")
	flags.IntVar(&o.ttl, "ttl", 900, "token lifetime in seconds (600-3600)")
	if err := flags.Parse(args[2:]); err != nil {
		return err
	}
	if o.cluster == "" || o.tenant == "" {
		return errors.New("--cluster and --tenant are required")
	}
	if o.api == "" {
		o.api = client.DefaultEndpoint
	}
	api := client.New(client.Config{
		Endpoint:             o.api,
		TokenURL:             pick(env("RSO_TOKEN_URL"), client.DefaultTokenURL),
		ClientID:             pick(env("RSO_CLIENT_ID"), client.DefaultClientID),
		Tenant:               o.tenant,
		Region:               pick(env("RSO_REGION"), client.DefaultRegion),
		Cluster:              client.DefaultCluster,
		AccessToken:          env("RSO_ACCESS_TOKEN"),
		ServiceAccountName:   env("RSO_SERVICE_ACCOUNT_NAME"),
		ServiceAccountSecret: env("RSO_SERVICE_ACCOUNT_SECRET"),
		UserAgent:            "rso-cli",
	})

	switch args[1] {
	case "token":
		credential, err := token(ctx, api, o, cacheDir(env))
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, credential)
		return err
	case "kubeconfig":
		var data struct {
			Kubeconfig string `json:"tenantClusterKubeconfig"`
		}
		err := api.Do(ctx,
			`mutation($name: String!) { tenantClusterKubeconfig(name: $name, kind: EXEC) }`,
			map[string]any{"name": o.cluster}, &data)
		if err != nil {
			return err
		}
		_, err = fmt.Fprint(out, data.Kubeconfig)
		return err
	default:
		fmt.Fprint(out, usage)
		return fmt.Errorf("unknown command: kubernetes %s", args[1])
	}
}

func pick(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}

type execCredential struct {
	Status struct {
		Token               string    `json:"token"`
		ExpirationTimestamp time.Time `json:"expirationTimestamp"`
	} `json:"status"`
}

// token returns an ExecCredential for the cluster. kubectl runs the helper
// once per command, so a credential that is still good for a minute is
// reused from a private cache instead of asking the platform every time.
func token(ctx context.Context, api *client.Client, o options, dir string) (string, error) {
	path := ""
	if dir != "" {
		sum := sha256.Sum256([]byte(o.api + "\x00" + o.tenant + "\x00" + o.cluster))
		path = filepath.Join(dir, hex.EncodeToString(sum[:8])+".json")
		if cached, err := os.ReadFile(path); err == nil {
			var parsed execCredential
			if json.Unmarshal(cached, &parsed) == nil && parsed.Status.Token != "" &&
				time.Until(parsed.Status.ExpirationTimestamp) > time.Minute {
				return string(cached), nil
			}
		}
	}

	var data struct {
		Token struct {
			ExecCredential string `json:"execCredential"`
		} `json:"tenantClusterToken"`
	}
	err := api.Do(ctx,
		`mutation($name: String!, $ttl: Int!) { tenantClusterToken(name: $name, ttlSeconds: $ttl) { execCredential } }`,
		map[string]any{"name": o.cluster, "ttl": o.ttl}, &data)
	if err != nil {
		return "", err
	}
	credential := data.Token.ExecCredential
	var parsed execCredential
	if json.Unmarshal([]byte(credential), &parsed) != nil || parsed.Status.Token == "" {
		return "", errors.New("the platform returned no credential")
	}
	if path != "" {
		// Best effort: a helper that cannot write its cache still signs in.
		if os.MkdirAll(dir, 0o700) == nil {
			_ = os.WriteFile(path, []byte(credential), 0o600)
		}
	}
	return credential, nil
}

// cacheDir is where credentials are kept between kubectl commands; empty
// (no cache) when RSO_NO_CACHE is set or no cache directory can be found.
func cacheDir(env func(string) string) string {
	if env("RSO_NO_CACHE") != "" {
		return ""
	}
	if dir := env("RSO_CACHE_DIR"); dir != "" {
		return dir
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "rso", "kubernetes")
}
