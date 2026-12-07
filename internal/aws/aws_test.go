package aws

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestAWSClientManager(t *testing.T) {
	mgr := NewAWSClientManager()

	if mgr.Region() == "" {
		t.Errorf("expected default region, got empty")
	}

	state := mgr.GetState()
	if state.Region != mgr.Region() {
		t.Errorf("expected state region %s, got %s", mgr.Region(), state.Region)
	}

	mgr.SetConnected(true, "")
	if !mgr.GetState().Connected {
		t.Errorf("expected state connected = true")
	}

	resources := []AWSResource{
		{ID: "test-id", Name: "test-resource", Type: "Lambda"},
	}
	mgr.SetResources(resources)

	if len(mgr.GetState().Resources) != 1 {
		t.Fatalf("expected 1 resource in state, got %d", len(mgr.GetState().Resources))
	}
}

func TestAWSCollectors(t *testing.T) {
	ctx := context.Background()
	mgr := NewAWSClientManager()
	// Without a live setup the collectors answer with sample data. With one
	// they would call AWS, which a test must never do.
	if mgr.HasLiveConfig() {
		t.Fatal("the host's AWS credentials or endpoint reached the test")
	}

	cw := NewCloudWatchCollector(mgr)
	res := cw.CollectResource(ctx, "gowatch-logs")
	if res.Type != "CloudWatchGroup" || res.Name != "gowatch-logs" {
		t.Errorf("unexpected cloudwatch resource: %+v", res)
	}

	lambda := NewLambdaCollector(mgr)
	funcs, err := lambda.ListFunctions(ctx)
	if err != nil || len(funcs) == 0 {
		t.Errorf("failed to list lambda functions: %v", err)
	}

	xray := NewXRayCollector(mgr)
	services, err := xray.FetchServiceGraph(ctx)
	if err != nil || len(services) == 0 {
		t.Errorf("failed to fetch xray service graph: %v", err)
	}

	cf := NewCloudFormationCollector(mgr)
	stacks, err := cf.ListStacks(ctx)
	if err != nil || len(stacks) == 0 {
		t.Errorf("failed to list cloudformation stacks: %v", err)
	}
}

// awsEnvKeys are every variable the manager reads. Tests blank them all first
// so the host environment cannot leak in.
var awsEnvKeys = []string{
	"AWS_REGION", "AWS_DEFAULT_REGION", "AWS_ENDPOINT_URL", "AWS_PROFILE",
	"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
}

// TestMain keeps the host's AWS setup out of every test in the package. The
// manager also reads ~/.aws/credentials, so on a machine that has one the
// collectors would sign requests with it and send them to AWS.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "gowatch-aws-home")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, key := range awsEnvKeys {
		_ = os.Unsetenv(key)
	}
	// os.UserHomeDir reads HOME, or USERPROFILE on Windows.
	_ = os.Setenv("HOME", home)
	_ = os.Setenv("USERPROFILE", home)

	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}

func boolPtr(v bool) *bool { return &v }

func TestNewAWSClientManagerWithOptions(t *testing.T) {
	tests := []struct {
		name         string
		env          map[string]string
		opts         Options
		wantRegion   string
		wantEndpoint string
		wantEnabled  bool
	}{
		// Zero Options must behave exactly like the environment-only constructor.
		{name: "no env, no options", wantRegion: "us-east-1"},
		{name: "AWS_REGION enables", env: map[string]string{"AWS_REGION": "eu-west-1"}, wantRegion: "eu-west-1", wantEnabled: true},
		{name: "AWS_DEFAULT_REGION sets the region but does not enable", env: map[string]string{"AWS_DEFAULT_REGION": "sa-east-1"}, wantRegion: "sa-east-1"},
		{name: "AWS_ACCESS_KEY_ID enables", env: map[string]string{"AWS_ACCESS_KEY_ID": "key"}, wantRegion: "us-east-1", wantEnabled: true},
		{name: "AWS_PROFILE enables", env: map[string]string{"AWS_PROFILE": "dev"}, wantRegion: "us-east-1", wantEnabled: true},
		{name: "AWS_ENDPOINT_URL enables", env: map[string]string{"AWS_ENDPOINT_URL": "http://localhost:4566"}, wantRegion: "us-east-1", wantEndpoint: "http://localhost:4566", wantEnabled: true},

		// Options fill in what the environment leaves out.
		{name: "config region alone enables in auto mode", opts: Options{Region: "ap-south-1"}, wantRegion: "ap-south-1", wantEnabled: true},
		{name: "config endpoint alone enables in auto mode", opts: Options{EndpointURL: "http://localstack:4566"}, wantRegion: "us-east-1", wantEndpoint: "http://localstack:4566", wantEnabled: true},
		{name: "config region and endpoint", opts: Options{Region: "ap-south-1", EndpointURL: "http://localstack:4566"}, wantRegion: "ap-south-1", wantEndpoint: "http://localstack:4566", wantEnabled: true},

		// The environment wins over the config file.
		{name: "AWS_REGION beats config region", env: map[string]string{"AWS_REGION": "eu-west-1"}, opts: Options{Region: "ap-south-1"}, wantRegion: "eu-west-1", wantEnabled: true},
		{name: "AWS_DEFAULT_REGION beats config region", env: map[string]string{"AWS_DEFAULT_REGION": "sa-east-1"}, opts: Options{Region: "ap-south-1"}, wantRegion: "sa-east-1", wantEnabled: true},
		{name: "AWS_REGION beats AWS_DEFAULT_REGION", env: map[string]string{"AWS_REGION": "eu-west-1", "AWS_DEFAULT_REGION": "sa-east-1"}, wantRegion: "eu-west-1", wantEnabled: true},
		{name: "AWS_ENDPOINT_URL beats config endpoint", env: map[string]string{"AWS_ENDPOINT_URL": "http://env:4566"}, opts: Options{EndpointURL: "http://cfg:4566"}, wantRegion: "us-east-1", wantEndpoint: "http://env:4566", wantEnabled: true},

		// An explicit enabled always wins over detection.
		{name: "enabled true without any AWS setting", opts: Options{Enabled: boolPtr(true)}, wantRegion: "us-east-1", wantEnabled: true},
		{name: "enabled false overrides credentials in the env", env: map[string]string{"AWS_ACCESS_KEY_ID": "key", "AWS_REGION": "eu-west-1"}, opts: Options{Enabled: boolPtr(false)}, wantRegion: "eu-west-1"},
		{name: "enabled false overrides config region", opts: Options{Enabled: boolPtr(false), Region: "ap-south-1"}, wantRegion: "ap-south-1"},
		{name: "enabled nil keeps auto detection", env: map[string]string{"AWS_PROFILE": "dev"}, opts: Options{Enabled: nil}, wantRegion: "us-east-1", wantEnabled: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, key := range awsEnvKeys {
				t.Setenv(key, "")
			}
			for key, value := range tt.env {
				t.Setenv(key, value)
			}

			mgr := NewAWSClientManagerWithOptions(tt.opts)

			if got := mgr.Region(); got != tt.wantRegion {
				t.Errorf("Region() = %q, want %q", got, tt.wantRegion)
			}
			if got := mgr.EndpointURL(); got != tt.wantEndpoint {
				t.Errorf("EndpointURL() = %q, want %q", got, tt.wantEndpoint)
			}
			state := mgr.GetState()
			if state.Enabled != tt.wantEnabled {
				t.Errorf("state.Enabled = %v, want %v", state.Enabled, tt.wantEnabled)
			}
			if state.Region != tt.wantRegion || state.EndpointURL != tt.wantEndpoint {
				t.Errorf("state = %+v, want region %q and endpoint %q", state, tt.wantRegion, tt.wantEndpoint)
			}
		})
	}
}

func TestNewAWSClientManagerMatchesZeroOptions(t *testing.T) {
	for _, key := range awsEnvKeys {
		t.Setenv(key, "")
	}
	t.Setenv("AWS_REGION", "eu-west-1")
	t.Setenv("AWS_ENDPOINT_URL", "http://localhost:4566")

	legacy, withOptions := NewAWSClientManager().GetState(), NewAWSClientManagerWithOptions(Options{}).GetState()
	if legacy.Region != withOptions.Region || legacy.EndpointURL != withOptions.EndpointURL || legacy.Enabled != withOptions.Enabled {
		t.Errorf("NewAWSClientManager() state %+v differs from NewAWSClientManagerWithOptions(Options{}) state %+v", legacy, withOptions)
	}
}

func TestAWSCollectAllWithLiveEndpointAndSigV4(t *testing.T) {
	var authHeaders []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		switch {
		case r.Header.Get("X-Amz-Target") == "Logs_20140328.DescribeLogGroups":
			_, _ = w.Write([]byte(`{"logGroups":[{"logGroupName":"/aws/lambda/api","storedBytes":2048,"retentionInDays":14}]}`))
		case r.URL.Path == "/2015-03-31/functions":
			_, _ = w.Write([]byte(`{"Functions":[{"FunctionName":"api-fn","FunctionArn":"arn:aws:lambda:us-east-1:1:function:api-fn","State":"Active","MemorySize":256,"Timeout":10}]}`))
		case r.URL.Path == "/ServiceGraph":
			_, _ = w.Write([]byte(`{"Services":[{"Name":"edge","Type":"AWS::ApiGateway","SummaryStatistics":{"OkCount":10,"TotalCount":10,"TotalResponseTime":0.2}}]}`))
		default:
			_, _ = w.Write([]byte(`<DescribeStacksResponse><DescribeStacksResult><Stacks><member><StackId>arn:cf:1</StackId><StackName>prod-stack</StackName><StackStatus>CREATE_COMPLETE</StackStatus></member></Stacks></DescribeStacksResult></DescribeStacksResponse>`))
		}
	}))
	defer srv.Close()

	for _, key := range awsEnvKeys {
		t.Setenv(key, "")
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIAIOSFODNN7EXAMPLE")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY")

	mgr := NewAWSClientManagerWithOptions(Options{
		Region:      "us-east-1",
		EndpointURL: srv.URL,
		Enabled:     boolPtr(true),
	})

	if err := mgr.CollectAll(context.Background()); err != nil {
		t.Fatalf("CollectAll() error: %v", err)
	}

	state := mgr.GetState()
	if !state.Connected || state.LastError != "" {
		t.Errorf("expected Connected=true and empty LastError, got %+v", state)
	}
	if len(state.Resources) != 4 {
		t.Fatalf("expected 4 AWS resources, got %d", len(state.Resources))
	}
	for i, h := range authHeaders {
		if !strings.HasPrefix(h, "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/") {
			t.Errorf("request %d missing SigV4 Authorization header: %q", i, h)
		}
	}
}

func TestAWSCollectAllErrorSetsDisconnectedState(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	for _, key := range awsEnvKeys {
		t.Setenv(key, "")
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIAIOSFODNN7EXAMPLE")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")

	mgr := NewAWSClientManagerWithOptions(Options{
		Region:      "us-east-1",
		EndpointURL: srv.URL,
		Enabled:     boolPtr(true),
	})

	err := mgr.CollectAll(context.Background())
	if err == nil {
		t.Fatal("expected CollectAll to return error on HTTP 403")
	}
	state := mgr.GetState()
	if state.Connected || state.LastError == "" {
		t.Errorf("expected Connected=false and non-empty LastError, got %+v", state)
	}
}

func TestDoSignedRequestRejectsInvalidRegionAndRedirects(t *testing.T) {
	for _, key := range awsEnvKeys {
		t.Setenv(key, "")
	}
	mgr := NewAWSClientManagerWithOptions(Options{
		Region:  "us-east-1@attacker.example",
		Enabled: boolPtr(true),
	})
	if _, _, err := mgr.DoSignedRequest(context.Background(), "logs", http.MethodGet, "/", nil, nil); err == nil {
		t.Fatal("expected invalid region to be rejected")
	}

	redirTargetHit := false
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirTargetHit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer targetSrv.Close()

	origSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, targetSrv.URL, http.StatusTemporaryRedirect)
	}))
	defer origSrv.Close()

	mgr2 := NewAWSClientManagerWithOptions(Options{
		Region:      "us-east-1",
		EndpointURL: origSrv.URL,
		Enabled:     boolPtr(true),
	})
	_, code, err := mgr2.DoSignedRequest(context.Background(), "logs", http.MethodGet, "/", nil, nil)
	if err != nil || code != http.StatusTemporaryRedirect {
		t.Fatalf("expected 307 without following redirect, got code=%d err=%v", code, err)
	}
	if redirTargetHit {
		t.Fatal("redirect target should not have been contacted")
	}
}
