package builtin

import (
	"context"
	"io"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/styxworks/charon/backend/pkg/dnsprovider"
	"github.com/styxworks/charon/backend/pkg/safehttp"
)

const (
	fakeTencentID  = "fake-tencent-id"
	fakeTencentKey = "fake-tencent-key"
)

func tencentCreds() map[string]string {
	return map[string]string{"secret_id": fakeTencentID, "secret_key": fakeTencentKey}
}

// tencentStub answers in place of Tencent Cloud, so that no test uses the network.
type tencentStub struct {
	status   int
	header   http.Header
	body     string
	err      error
	requests []*http.Request
	sent     string // body of the last request
}

func (s *tencentStub) RoundTrip(req *http.Request) (*http.Response, error) {
	s.requests = append(s.requests, req)
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	s.sent = string(raw)
	if s.err != nil {
		return nil, s.err
	}
	return &http.Response{
		StatusCode: s.status, Header: s.header, Body: io.NopCloser(strings.NewReader(s.body)), Request: req,
	}, nil
}

// probeTencentStub runs the connection test with the real client, except for its transport.
func probeTencentStub(ctx context.Context, stub *tencentStub, creds map[string]string) error {
	client := safehttp.NewClient(safehttp.PublicHTTPSOnly(), 10*time.Second)
	client.Transport = stub
	return (&TencentCloudProvider{}).probe(ctx, client, creds)
}

func tencentErrorBody(code string) string {
	return `{"Response":{"Error":{"Code":"` + code + `","Message":"upstream text"},"RequestId":"1"}}`
}

func TestTencentCloudProvider_Description(t *testing.T) {
	p := &TencentCloudProvider{}

	if got := p.Type(); got != "tencentcloud" {
		t.Errorf("Type() = %q", got)
	}
	meta := p.Metadata()
	if meta.Type != "tencentcloud" || meta.Name != "Tencent Cloud DNSPod" || !meta.IsBuiltIn {
		t.Errorf("Metadata() = %+v", meta)
	}
	if meta.DocumentationURL != "https://www.tencentcloud.com/document/product/1157" {
		t.Errorf("DocumentationURL = %q", meta.DocumentationURL)
	}

	fields := p.RequiredCredentialFields()
	want := []struct{ name, label, inputType string }{
		{"secret_id", "SecretId", "text"},
		{"secret_key", "SecretKey", "password"},
	}
	if len(fields) != len(want) {
		t.Fatalf("got %d required fields, want %d", len(fields), len(want))
	}
	for i, field := range fields {
		if field.Name != want[i].name || field.Label != want[i].label || field.Type != want[i].inputType {
			t.Errorf("required field %d = %+v, want %+v", i, field, want[i])
		}
		if !strings.Contains(field.Hint, "not a DNSPod Token") {
			t.Errorf("the hint of %s does not rule out a DNSPod Token: %q", field.Name, field.Hint)
		}
	}
	if got := p.OptionalCredentialFields(); len(got) != 0 {
		t.Errorf("OptionalCredentialFields() = %v, want none", got)
	}

	if p.SupportsMultiCredential() {
		t.Error("SupportsMultiCredential() = true")
	}
	if got := p.PropagationTimeout(); got != 180*time.Second {
		t.Errorf("PropagationTimeout() = %v", got)
	}
	if got := p.PollingInterval(); got != 5*time.Second {
		t.Errorf("PollingInterval() = %v", got)
	}
	if err := p.Init(); err != nil {
		t.Errorf("Init() = %v", err)
	}
	if err := p.Cleanup(); err != nil {
		t.Errorf("Cleanup() = %v", err)
	}
	if _, ok := any(p).(dnsprovider.AutomationReporter); ok {
		t.Error("the provider must not report automation support, because the default is right")
	}
}

func TestTencentCloudProvider_ValidateCredentials(t *testing.T) {
	p := &TencentCloudProvider{}

	accepted := map[string]string{
		"typical":     "AbC-123_x",
		"longest":     strings.Repeat("a", 128),
		"with spaces": " \tabc123\r\n",
	}
	for name, value := range accepted {
		t.Run(name, func(t *testing.T) {
			if err := p.ValidateCredentials(map[string]string{"secret_id": value, "secret_key": value}); err != nil {
				t.Errorf("value refused: %v", err)
			}
		})
	}

	const format = " may contain only letters, digits, hyphens and underscores (up to 128 characters)"
	refused := map[string]struct{ value, message string }{
		"missing":       {"", " is required"},
		"blank":         {" \t\n", " is required"},
		"inner space":   {"abc 123", format},
		"inner newline": {"abc\n123", format},
		"placeholder":   {"{env.HOME}", format},
		"too long":      {strings.Repeat("a", 129), format},
	}
	for name, tt := range refused {
		for _, field := range []string{"secret_id", "secret_key"} {
			t.Run(name+"/"+field, func(t *testing.T) {
				creds := tencentCreds()
				creds[field] = tt.value

				// TestCredentials must refuse before it sends anything.
				for _, check := range []func(map[string]string) error{p.ValidateCredentials, p.TestCredentials} {
					err := check(creds)
					if err == nil {
						t.Fatal("value accepted")
					}
					if want := field + tt.message; err.Error() != want {
						t.Errorf("error = %q, want %q", err, want)
					}
				}
			})
		}
	}
}

func TestTencentCloudProvider_BuildCaddyConfig(t *testing.T) {
	p := &TencentCloudProvider{}
	want := map[string]any{"name": "tencentcloud", "SecretId": fakeTencentID, "SecretKey": fakeTencentKey}

	padded := map[string]string{"secret_id": " " + fakeTencentID + "\n", "secret_key": "\t" + fakeTencentKey + " "}
	withRegion := tencentCreds()
	withRegion["region"] = "x.evil.example/?"

	for name, creds := range map[string]map[string]string{
		"plain": tencentCreds(), "padded": padded, "stored region": withRegion,
	} {
		t.Run(name, func(t *testing.T) {
			if got := p.BuildCaddyConfig(creds); !reflect.DeepEqual(got, want) {
				t.Errorf("BuildCaddyConfig() = %v, want %v", got, want)
			}
			if got := p.BuildCaddyConfigForZone("example.com", creds); !reflect.DeepEqual(got, want) {
				t.Errorf("BuildCaddyConfigForZone() = %v, want %v", got, want)
			}
		})
	}
}

func TestTencentCloudProvider_ProbeRequest(t *testing.T) {
	withRegion := tencentCreds()
	withRegion["region"] = "x.evil.example/?"
	padded := map[string]string{"secret_id": " " + fakeTencentID + "\n", "secret_key": "\t" + fakeTencentKey + " "}

	for name, creds := range map[string]map[string]string{
		"plain": tencentCreds(), "padded": padded, "stored region": withRegion,
	} {
		t.Run(name, func(t *testing.T) {
			stub := &tencentStub{status: http.StatusOK, body: `{"Response":{"DomainList":[]}}`}
			if err := probeTencentStub(context.Background(), stub, creds); err != nil {
				t.Fatalf("probe() = %v", err)
			}
			if len(stub.requests) != 1 {
				t.Fatalf("got %d requests, want 1", len(stub.requests))
			}

			req := stub.requests[0]
			if got := req.Method + " " + req.URL.String(); got != "POST https://dnspod.tencentcloudapi.com/" {
				t.Errorf("request = %q", got)
			}
			if req.Host != "dnspod.tencentcloudapi.com" {
				t.Errorf("Host = %q", req.Host)
			}
			if stub.sent != `{"Limit":1}` {
				t.Errorf("body = %q", stub.sent)
			}
			for header, want := range map[string][]string{
				"Content-Type": {"application/json"},
				"X-Tc-Version": {"2021-03-23"},
				"X-Tc-Action":  {"DescribeDomainList"},
				"X-Tc-Token":   nil,
			} {
				if got := req.Header.Values(header); !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %q, want %q", header, got, want)
				}
			}
			if req.Header.Get("X-TC-Timestamp") == "" {
				t.Error("no X-TC-Timestamp")
			}
			if got := req.Header.Get("Authorization"); !strings.HasPrefix(got, "TC3-HMAC-SHA256 Credential="+fakeTencentID+"/") {
				t.Errorf("Authorization = %q", got)
			}
			for header, values := range req.Header {
				if strings.Contains(strings.Join(values, " "), fakeTencentKey) {
					t.Errorf("%s holds the SecretKey", header)
				}
			}
		})
	}
}

func TestTencentCloudProvider_ProbeErrorCodes(t *testing.T) {
	const (
		badID       = "Tencent Cloud does not accept this SecretId. Use an API key from the Tencent Cloud console, not a DNSPod Token."
		badKey      = "The SecretKey does not match the SecretId."
		badClock    = "Tencent Cloud refused the request time. Check the clock of the Charon server."
		notAllowed  = "The key is valid but is not allowed to list domains. Add dnspod:DescribeDomainList to its policy."
		unverified  = "Tencent Cloud could not verify this key. Check both values."
		rateLimited = "Tencent Cloud is limiting requests. Wait a minute and test again."
		refused     = "Tencent Cloud refused the request."
	)
	tests := map[string]string{
		"ResourceNotFound.NoDataOfDomain":           "",
		"AuthFailure.SecretIdNotFound":              badID,
		"AuthFailure.InvalidSecretId":               badID,
		"AuthFailure.SignatureFailure":              badKey,
		"AuthFailure.SignatureExpire":               badClock,
		"UnauthorizedOperation":                     notAllowed,
		"UnauthorizedOperation.CamNoAuth":           notAllowed,
		"AuthFailure.UnauthorizedOperation":         notAllowed,
		"OperationDenied.AccessDenied":              notAllowed,
		"AuthFailure":                               unverified,
		"AuthFailure.TokenFailure":                  unverified,
		"RequestLimitExceeded":                      rateLimited,
		"RequestLimitExceeded.RequestLimitExceeded": rateLimited,

		// Other codes are shown only when they look like a code.
		"InternalError":                 "Tencent Cloud refused the request (InternalError).",
		"FailedOperation.Code2":         "Tencent Cloud refused the request (FailedOperation.Code2).",
		"AuthFailureLike":               "Tencent Cloud refused the request (AuthFailureLike).",
		strings.Repeat("a", 80):         "Tencent Cloud refused the request (" + strings.Repeat("a", 80) + ").",
		strings.Repeat("a", 81):         refused,
		"Two.Dots.Here":                 refused,
		"Internal Error":                refused,
		"<b>x</b>":                      refused,
		"InternalError\\n":              refused,
		"":                              refused,
		"AuthFailure." + fakeTencentKey: unverified,
	}
	for code, want := range tests {
		t.Run(code, func(t *testing.T) {
			err := probeTencentStub(context.Background(), &tencentStub{status: http.StatusOK, body: tencentErrorBody(code)}, tencentCreds())
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != want {
				t.Errorf("error = %q, want %q", got, want)
			}
		})
	}
}

func TestTencentCloudProvider_ProbeUnexpectedAnswer(t *testing.T) {
	const success = `{"Response":{"DomainList":[]}}`
	tests := map[string]*tencentStub{
		"redirect": {
			status: http.StatusFound, header: http.Header{"Location": {"https://example.com/"}}, body: success,
		},
		"server error":       {status: http.StatusInternalServerError, body: success},
		"cut-off JSON":       {status: http.StatusOK, body: `{"Response":{"Doma`},
		"not JSON":           {status: http.StatusOK, body: "<html></html>"},
		"empty body":         {status: http.StatusOK},
		"no Response object": {status: http.StatusOK, body: `{}`},
		"null Response":      {status: http.StatusOK, body: `{"Response":null}`},
		"oversized body": {
			status: http.StatusOK, body: `{"Response":{"Padding":"` + strings.Repeat("a", 1<<20) + `"}}`,
		},
	}
	for name, stub := range tests {
		t.Run(name, func(t *testing.T) {
			err := probeTencentStub(context.Background(), stub, tencentCreds())
			if err == nil || err.Error() != "Tencent Cloud sent an unexpected answer." {
				t.Errorf("error = %v", err)
			}
			if len(stub.requests) != 1 {
				t.Errorf("got %d requests, want 1", len(stub.requests))
			}
		})
	}
}

func TestTencentCloudProvider_ProbeUnreachable(t *testing.T) {
	expired, cancel := context.WithCancel(context.Background())
	cancel()

	tests := map[string]struct {
		ctx  context.Context
		stub *tencentStub
	}{
		"transport error": {context.Background(), &tencentStub{err: io.ErrUnexpectedEOF}},
		"expired context": {expired, &tencentStub{status: http.StatusOK, body: `{"Response":{}}`}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			err := probeTencentStub(tt.ctx, tt.stub, tencentCreds())
			if err == nil || err.Error() != "Could not reach Tencent Cloud." {
				t.Errorf("error = %v", err)
			}
		})
	}
}

// An answer that repeats the keys must not put them in the error, which is stored and logged.
func TestTencentCloudProvider_ProbeDoesNotEcho(t *testing.T) {
	// Letters only, so that the values on their own look like an error code.
	const id, key = "FakeIdentifier", "FakePrivateValue"
	creds := map[string]string{"secret_id": id, "secret_key": key}
	for _, code := range []string{
		id, key, id + "." + key, "Prefix." + key, "AuthFailure." + id,
	} {
		t.Run(code, func(t *testing.T) {
			stub := &tencentStub{
				status: http.StatusOK,
				body:   `{"Response":{"Error":{"Code":"` + code + `","Message":"` + id + " " + key + `"}}}`,
			}
			padded := maps.Clone(creds)
			for field, value := range padded {
				padded[field] = " " + value + "\n"
			}
			err := probeTencentStub(context.Background(), stub, padded)
			if err == nil {
				t.Fatal("probe() accepted a refusal")
			}
			for _, value := range creds {
				if strings.Contains(err.Error(), value) {
					t.Errorf("error repeats a submitted value: %q", err)
				}
			}
		})
	}
}
