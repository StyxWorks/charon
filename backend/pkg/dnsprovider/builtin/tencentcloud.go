package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/libdns/tencentcloud"

	"github.com/styxworks/charon/backend/pkg/dnsprovider"
	"github.com/styxworks/charon/backend/pkg/safehttp"
)

const (
	tencentIDField  = "secret_id"
	tencentKeyField = "secret_key"

	tencentTestURL     = "https://dnspod.tencentcloudapi.com/"
	tencentTestAction  = "DescribeDomainList"
	tencentTestBody    = `{"Limit":1}`
	tencentAPIVersion  = "2021-03-23"
	tencentTestTimeout = 10 * time.Second
	tencentMaxAnswer   = 1 << 20
	tencentMaxCode     = 80
)

var (
	// tencentKeyPattern also keeps out Caddy placeholders, which the module would expand.
	tencentKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

	tencentCodePattern = regexp.MustCompile(`^[A-Za-z]+(\.[A-Za-z0-9]+)?$`)
)

// Results of the connection test. They are shown to the user verbatim, so they are fixed and keep their capitals and
// punctuation (ST1005 does not apply).
var (
	errTencentUnreachable = errors.New("Could not reach Tencent Cloud.")                                                                                  //nolint:staticcheck // ST1005: user-facing text shown verbatim
	errTencentAnswer      = errors.New("Tencent Cloud sent an unexpected answer.")                                                                        //nolint:staticcheck // ST1005: user-facing text shown verbatim
	errTencentID          = errors.New("Tencent Cloud does not accept this SecretId. Use an API key from the Tencent Cloud console, not a DNSPod Token.") //nolint:staticcheck // ST1005: user-facing text shown verbatim
	errTencentSignature   = errors.New("The SecretKey does not match the SecretId.")                                                                      //nolint:staticcheck // ST1005: user-facing text shown verbatim
	errTencentClock       = errors.New("Tencent Cloud refused the request time. Check the clock of the Charon server.")                                   //nolint:staticcheck // ST1005: user-facing text shown verbatim
	errTencentPolicy      = errors.New("The key is valid but is not allowed to list domains. Add dnspod:DescribeDomainList to its policy.")               //nolint:staticcheck // ST1005: user-facing text shown verbatim
	errTencentUnverified  = errors.New("Tencent Cloud could not verify this key. Check both values.")                                                     //nolint:staticcheck // ST1005: user-facing text shown verbatim
	errTencentRateLimit   = errors.New("Tencent Cloud is limiting requests. Wait a minute and test again.")                                               //nolint:staticcheck // ST1005: user-facing text shown verbatim
	errTencentRefused     = errors.New("Tencent Cloud refused the request.")                                                                              //nolint:staticcheck // ST1005: user-facing text shown verbatim
)

// TencentCloudProvider implements the ProviderPlugin interface for Tencent Cloud DNSPod.
type TencentCloudProvider struct{}

func (p *TencentCloudProvider) Type() string {
	return "tencentcloud"
}

func (p *TencentCloudProvider) Metadata() dnsprovider.ProviderMetadata {
	return dnsprovider.ProviderMetadata{
		Type:             "tencentcloud",
		Name:             "Tencent Cloud DNSPod",
		Description:      "Tencent Cloud DNSPod with API key authentication",
		DocumentationURL: "https://www.tencentcloud.com/document/product/1157",
		IsBuiltIn:        true,
		Version:          "1.0.0",
	}
}

func (p *TencentCloudProvider) Init() error {
	return nil
}

func (p *TencentCloudProvider) Cleanup() error {
	return nil
}

func (p *TencentCloudProvider) RequiredCredentialFields() []dnsprovider.CredentialFieldSpec {
	return []dnsprovider.CredentialFieldSpec{
		{
			Name:        tencentIDField,
			Label:       "SecretId",
			Type:        "text",
			Placeholder: "Enter your Tencent Cloud SecretId",
			Hint:        "From a Tencent Cloud API key, not a DNSPod Token",
		},
		{
			Name:        tencentKeyField,
			Label:       "SecretKey",
			Type:        "password",
			Placeholder: "Enter your Tencent Cloud SecretKey",
			Hint:        "From the same Tencent Cloud API key, not a DNSPod Token",
		},
	}
}

func (p *TencentCloudProvider) OptionalCredentialFields() []dnsprovider.CredentialFieldSpec {
	return []dnsprovider.CredentialFieldSpec{}
}

func (p *TencentCloudProvider) ValidateCredentials(creds map[string]string) error {
	fields := []string{tencentIDField, tencentKeyField}
	if err := requireCredentials(creds, fields...); err != nil {
		return err
	}
	for _, field := range fields {
		if !tencentKeyPattern.MatchString(credential(creds, field)) {
			return fmt.Errorf("%s may contain only letters, digits, hyphens and underscores (up to 128 characters)", field)
		}
	}
	return nil
}

// TestCredentials asks Tencent Cloud for one domain. The Caddy module hides API errors, so a wrong key would otherwise
// show up only as a failed certificate.
func (p *TencentCloudProvider) TestCredentials(creds map[string]string) error {
	if err := p.ValidateCredentials(creds); err != nil {
		return err
	}
	return p.probe(context.Background(), safehttp.NewClient(safehttp.PublicHTTPSOnly(), tencentTestTimeout), creds)
}

// probe sends one signed, read-only request. Its errors never contain a submitted value or Tencent's message.
func (p *TencentCloudProvider) probe(ctx context.Context, client *http.Client, creds map[string]string) error {
	secretID, secretKey := credential(creds, tencentIDField), credential(creds, tencentKeyField)

	// The method and the address are constants, so building the request cannot fail.
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, tencentTestURL, strings.NewReader(tencentTestBody))
	req.Header.Set("Content-Type", "application/json") // part of the signature, so without a charset
	req.Header.Set("X-TC-Version", tencentAPIVersion)
	tencentcloud.SignRequest(secretID, secretKey, "", req, tencentTestAction, tencentTestBody)

	resp, err := client.Do(req)
	if err != nil {
		return errTencentUnreachable
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return errTencentAnswer
	}

	// A body that is cut off, by the limit or by the network, is not valid JSON.
	body, _ := io.ReadAll(io.LimitReader(resp.Body, tencentMaxAnswer))
	var answer struct {
		Response *struct {
			Error *struct {
				Code string `json:"Code"`
			} `json:"Error"`
		} `json:"Response"`
	}
	if json.Unmarshal(body, &answer) != nil || answer.Response == nil {
		return errTencentAnswer
	}
	if answer.Response.Error == nil {
		return nil
	}
	return tencentCodeError(answer.Response.Error.Code, secretID, secretKey)
}

// tencentCodeError explains an error code of the API. An unknown code is shown only if it looks like a code and does
// not repeat a submitted value.
func tencentCodeError(code, secretID, secretKey string) error {
	switch code {
	case "ResourceNotFound.NoDataOfDomain": // The key works, but the account has no domain yet.
		return nil
	case "AuthFailure.SecretIdNotFound", "AuthFailure.InvalidSecretId":
		return errTencentID
	case "AuthFailure.SignatureFailure":
		return errTencentSignature
	case "AuthFailure.SignatureExpire":
		return errTencentClock
	case "AuthFailure.UnauthorizedOperation", "OperationDenied.AccessDenied":
		return errTencentPolicy
	}

	category, _, _ := strings.Cut(code, ".")
	switch category {
	case "UnauthorizedOperation":
		return errTencentPolicy
	case "AuthFailure":
		return errTencentUnverified
	case "RequestLimitExceeded":
		return errTencentRateLimit
	}

	if len(code) > tencentMaxCode || !tencentCodePattern.MatchString(code) ||
		strings.Contains(code, secretID) || strings.Contains(code, secretKey) {
		return errTencentRefused
	}
	return fmt.Errorf("Tencent Cloud refused the request (%s).", code) //nolint:staticcheck // ST1005: user-facing text shown verbatim
}

func (p *TencentCloudProvider) SupportsMultiCredential() bool {
	return false
}

// BuildCaddyConfig uses the module's JSON names. The snake_case names in its README work only in a Caddyfile, and Caddy
// refuses them here. A region is never sent: the module puts it into the host name without a check.
func (p *TencentCloudProvider) BuildCaddyConfig(creds map[string]string) map[string]any {
	return map[string]any{
		"name":      "tencentcloud",
		"SecretId":  credential(creds, tencentIDField),
		"SecretKey": credential(creds, tencentKeyField),
	}
}

func (p *TencentCloudProvider) BuildCaddyConfigForZone(baseDomain string, creds map[string]string) map[string]any {
	return p.BuildCaddyConfig(creds)
}

func (p *TencentCloudProvider) PropagationTimeout() time.Duration {
	return 180 * time.Second
}

func (p *TencentCloudProvider) PollingInterval() time.Duration {
	return 5 * time.Second
}
