// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider_test

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/theorigamicorporation/terraform-provider-rso/internal/fakerso"
	"github.com/theorigamicorporation/terraform-provider-rso/internal/provider"
)

// hidden is a value set in the console. It must not come out of the provider.
const hidden = "hunter2-from-the-console"

// appServer is the provider over its protocol, for what the test framework
// does not show: the warnings of a plan.
type appServer struct {
	t       *testing.T
	server  tfprotov6.ProviderServer
	app     tftypes.Object
	answers []string // everything the provider said
}

func newAppServer(t *testing.T, url string) *appServer {
	t.Helper()
	server := providerserver.NewProtocol6(provider.New("test")())()
	schemas, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	config := schemas.Provider.ValueType().(tftypes.Object)
	value, err := tfprotov6.NewDynamicValue(config, object(config, map[string]tftypes.Value{
		"endpoint": text(url), "access_token": text("test-token"), "tenant": text("acme")}))
	if err != nil {
		t.Fatal(err)
	}
	configured, err := server.ConfigureProvider(context.Background(), &tfprotov6.ConfigureProviderRequest{Config: &value})
	if err != nil || len(configured.Diagnostics) > 0 {
		t.Fatalf("%v %v", err, configured.Diagnostics)
	}
	return &appServer{t: t, server: server, app: schemas.ResourceSchemas["rso_app"].ValueType().(tftypes.Object)}
}

func text(s string) tftypes.Value { return tftypes.NewValue(tftypes.String, s) }

// object is a value of the type, null where nothing is given.
func object(of tftypes.Object, given map[string]tftypes.Value) tftypes.Value {
	values := map[string]tftypes.Value{}
	for name, attribute := range of.AttributeTypes {
		values[name] = tftypes.NewValue(attribute, nil)
	}
	for name, value := range given {
		values[name] = value
	}
	return tftypes.NewValue(of, values)
}

// resource is an app of the name "web" with the given arguments.
func (s *appServer) resource(given map[string]tftypes.Value) *tfprotov6.DynamicValue {
	s.t.Helper()
	all := map[string]tftypes.Value{"name": text("web"), "image": text("i"), "id": text("web"), "url": text("https://web.acme.example.test"),
		"port": tftypes.NewValue(tftypes.Number, 8080), "min_scale": tftypes.NewValue(tftypes.Number, 0)}
	for name, value := range given {
		all[name] = value
	}
	value, err := tfprotov6.NewDynamicValue(s.app, object(s.app, all))
	if err != nil {
		s.t.Fatal(err)
	}
	return &value
}

func (s *appServer) said(diagnostics []*tfprotov6.Diagnostic, values ...*tfprotov6.DynamicValue) string {
	told := ""
	for _, d := range diagnostics {
		told += d.Severity.String() + ": " + d.Summary + ": " + d.Detail + "\n"
	}
	s.answers = append(s.answers, told)
	for _, value := range values {
		if value != nil {
			s.answers = append(s.answers, string(value.MsgPack)+string(value.JSON))
		}
	}
	return told
}

// plan returns what the plan from one state to another told.
func (s *appServer) plan(before, after *tfprotov6.DynamicValue) string {
	s.t.Helper()
	planned, err := s.server.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{
		TypeName: "rso_app", PriorState: before, ProposedNewState: after, Config: after})
	if err != nil {
		s.t.Fatal(err)
	}
	return s.said(planned.Diagnostics, planned.PlannedState)
}

func (s *appServer) hides() {
	s.t.Helper()
	for _, answer := range s.answers {
		if strings.Contains(answer, hidden) {
			s.t.Errorf("the value came out: %q", answer)
		}
	}
}

func consoleApp(env ...any) map[string]any {
	return map[string]any{"name": "web", "template": map[string]any{"spec": map[string]any{
		"imagePullSecrets": []any{}, "containers": []any{map[string]any{"image": "i", "env": env}}}}}
}

func TestAppPlanNamesWhatIsLost(t *testing.T) {
	api := fakerso.New()
	defer api.Close()
	s := newAppServer(t, api.URL)
	values := func(pairs ...string) map[string]tftypes.Value {
		env := map[string]tftypes.Value{}
		for i := 0; i < len(pairs); i += 2 {
			env[pairs[i]] = text(pairs[i+1])
		}
		return map[string]tftypes.Value{"env": tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, env)}
	}
	and := func(given map[string]tftypes.Value, name string, value tftypes.Value) map[string]tftypes.Value {
		given[name] = value
		return given
	}
	literal := func(name string) any { return map[string]any{"name": name, "value": hidden} }
	unknown := map[string]tftypes.Value{"env": tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, tftypes.UnknownValue)}
	secretType := s.app.AttributeTypes["secret_env"].(tftypes.List)
	fromSecret := tftypes.NewValue(secretType, []tftypes.Value{tftypes.NewValue(secretType.ElementType, map[string]tftypes.Value{
		"name": text("PLAIN"), "secret_name": text("s"), "secret_key": text("k")})})

	for name, test := range map[string]struct {
		before, after map[string]tftypes.Value
		want          string // the names in the warning; none when empty
	}{
		"another variable":           {values("A", "1"), values("A", "2"), "configuration: OTHER, PLAIN."},
		"another image":              {values("A", "1"), and(values("A", "1"), "image", text("j")), "configuration: OTHER, PLAIN."},
		"one of them taken over":     {values("A", "1"), values("A", "1", "PLAIN", "x"), "configuration: OTHER."},
		"one taken over by a secret": {values("A", "1"), and(values("A", "1"), "secret_env", fromSecret), "configuration: OTHER."},
		"the last one removed":       {values("A", "1"), nil, "configuration: OTHER, PLAIN."},
		"removed ones show already":  {values("A", "1", "PLAIN", "x"), values("A", "1"), "configuration: OTHER."},
		"another name":               {nil, map[string]tftypes.Value{"name": text("web2")}, "configuration: A, OTHER, PLAIN."},
		"no change":                  {values("A", "1"), values("A", "1"), ""},
		"no variables are sent":      {nil, map[string]tftypes.Value{"image": text("j")}, ""},
		"names not known yet":        {values("A", "1"), unknown, ""},
	} {
		api.Change(func() { api.Apps["web"] = consoleApp(literal("PLAIN"), literal("A"), literal("OTHER")) })
		told := s.plan(s.resource(test.before), s.resource(test.after))
		if (test.want == "") != (told == "") || !strings.Contains(told, test.want) {
			t.Errorf("%s: told %q, want %q", name, told, test.want)
		}
	}

	// Reading and applying with it there say nothing of the value either.
	state := s.resource(values("A", "1"))
	read, err := s.server.ReadResource(context.Background(), &tfprotov6.ReadResourceRequest{TypeName: "rso_app", CurrentState: state})
	if err != nil {
		t.Fatal(err)
	}
	s.said(read.Diagnostics, read.NewState)
	after := s.resource(values("A", "2"))
	applied, err := s.server.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: "rso_app", PriorState: state, PlannedState: after, Config: after})
	if err != nil {
		t.Fatal(err)
	}
	if told := s.said(applied.Diagnostics, applied.NewState); told != "" {
		t.Error(told)
	}
	s.hides()
}

// Answers the provider cannot use have the value in them, and must not be quoted.
func TestAppErrorsHideValues(t *testing.T) {
	const whole = `{"data":{"app":{"name":"web","template":{"spec":{"containers":[{"image":"i","env":[{"name":"PLAIN","value":"` + hidden + `"}]}]}}}}}`
	for name, answer := range map[string]struct {
		status int
		body   string
	}{
		"broken off":        {200, whole[:len(whole)-9]},
		"failed with data":  {500, whole},
		"another structure": {200, strings.Replace(whole, `"value":"`+hidden+`"`, `"value":{"x":"`+hidden+`"}`, 1)},
	} {
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(answer.status)
			_, _ = io.WriteString(w, answer.body)
		}))
		s := newAppServer(t, api.URL)
		state := s.resource(nil)
		read, err := s.server.ReadResource(context.Background(), &tfprotov6.ReadResourceRequest{TypeName: "rso_app", CurrentState: state})
		if err != nil {
			t.Fatal(err)
		}
		if told := s.said(read.Diagnostics, read.NewState); !strings.Contains(told, "read the app") {
			t.Errorf("%s: read told %q", name, told)
		}
		after := s.resource(map[string]tftypes.Value{"env": tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, map[string]tftypes.Value{"A": text("1")})})
		if told := s.plan(state, after); !strings.Contains(told, "Variables not checked") {
			t.Errorf("%s: the plan told %q", name, told)
		}
		applied, err := s.server.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
			TypeName: "rso_app", PriorState: state, PlannedState: after, Config: after})
		if err != nil {
			t.Fatal(err)
		}
		if told := s.said(applied.Diagnostics, applied.NewState); !strings.Contains(told, "ERROR") {
			t.Errorf("%s: apply told %q", name, told)
		}
		s.hides()
		api.Close()
	}
}

// Nothing a run leaves on the disk has the value: state, plans and logs of
// the most talkative kind.
func TestAccAppValueStaysHidden(t *testing.T) {
	api := newAccAPI(t)
	if api == nil {
		t.Skip("needs the fake API")
	}
	const configured = "a-value-of-the-configuration"
	dir, logs := t.TempDir(), t.TempDir()
	t.Setenv("TF_ACC_TEMP_DIR", dir)
	t.Setenv("TF_ACC_PERSIST_WORKING_DIR", "1")
	t.Setenv("TF_LOG", "TRACE")
	t.Setenv("TF_ACC_LOG_PATH", filepath.Join(logs, "provider.log"))
	t.Setenv("TF_LOG_PATH_MASK", filepath.Join(logs, "%s.log"))
	console := func() {
		api.Change(func() {
			container := fakerso.AppContainer(api.Apps["tf-example"])
			env, _ := container["env"].([]any)
			container["env"] = append(env, map[string]any{"name": "PLAIN", "value": hidden})
		})
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: appConfig(`env = { A = "` + configured + `" }`)},
			{PreConfig: console, Config: appConfig("max_scale = 2\nenv = { A = \"" + configured + "\" }")},
			{PreConfig: console, RefreshState: true},
		},
	})
	found := map[string]bool{}
	look := func(name string, body []byte) {
		if bytes.Contains(body, []byte(hidden)) {
			t.Errorf("%s has the value", name)
		}
		if bytes.Contains(body, []byte(configured)) {
			found[filepath.Base(name)] = true
		}
		if strings.HasPrefix(name, logs) && bytes.Contains(body, []byte("rso_app")) {
			found["a log"] = true
		}
	}
	for _, root := range []string{dir, logs} {
		if err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.Type().IsRegular() {
				return err
			}
			body, err := os.ReadFile(name)
			if err != nil {
				return err
			}
			look(name, body)
			plan, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
			if err != nil {
				return nil //nolint:nilerr // not a plan file
			}
			for _, part := range plan.File {
				reader, err := part.Open()
				if err != nil {
					return err
				}
				content, err := io.ReadAll(reader)
				_ = reader.Close()
				if err != nil {
					return err
				}
				look(filepath.Join(name, part.Name), content)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	// The search works: it sees what is allowed to be there.
	if !found["terraform.tfstate"] || !found["tfplan"] || !found["a log"] {
		t.Errorf("looked in the wrong place: %s", fmt.Sprint(found))
	}
}
