package azurerm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/layerai/orc/internal/statestore/httpretry"
)

// storageResource is what a Microsoft Entra ID token for Azure Storage is
// issued for.
const storageResource = "https://storage.azure.com/"

// refreshBefore is how long before it expires a token is replaced.
const refreshBefore = 5 * time.Minute

// imdsEndpoint is the Azure Instance Metadata Service's token endpoint.
var imdsEndpoint = "http://169.254.169.254/metadata/identity/oauth2/token"

// entraTokens gets Microsoft Entra ID tokens for Azure Storage, trying the
// sources Azure's own tools do, in this order:
//
//  1. a service principal's secret: AZURE_TENANT_ID, AZURE_CLIENT_ID and
//     AZURE_CLIENT_SECRET;
//  2. workload identity: AZURE_TENANT_ID, AZURE_CLIENT_ID and
//     AZURE_FEDERATED_TOKEN_FILE, as AKS and GitHub Actions set them;
//  3. the Azure CLI's login, when az is installed;
//  4. a managed identity, on an Azure VM, App Service, Functions or
//     Container Apps (AZURE_CLIENT_ID picks a user-assigned one).
//
// It keeps a token until shortly before it expires.
type entraTokens struct {
	client *http.Client

	mu      sync.Mutex
	current string
	expires time.Time
}

func newEntraTokens(client *http.Client) *entraTokens {
	return &entraTokens{client: client}
}

func (e *entraTokens) token(ctx context.Context) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.current != "" && time.Until(e.expires) > refreshBefore {
		return e.current, nil
	}

	token, expires, err := e.fetch(ctx)
	if err != nil {
		return "", fmt.Errorf("getting a Microsoft Entra ID token for Azure Storage: %w", err)
	}
	e.current, e.expires = token, expires

	return token, nil
}

func (e *entraTokens) fetch(ctx context.Context) (string, time.Time, error) {
	tenant, clientID := os.Getenv("AZURE_TENANT_ID"), os.Getenv("AZURE_CLIENT_ID")

	if secret := os.Getenv("AZURE_CLIENT_SECRET"); secret != "" {
		if tenant == "" || clientID == "" {
			return "", time.Time{}, errors.New("AZURE_CLIENT_SECRET needs AZURE_TENANT_ID and AZURE_CLIENT_ID")
		}
		return e.clientCredentials(ctx, tenant, url.Values{"client_id": {clientID}, "client_secret": {secret}})
	}

	if file := os.Getenv("AZURE_FEDERATED_TOKEN_FILE"); file != "" {
		if tenant == "" || clientID == "" {
			return "", time.Time{}, errors.New("AZURE_FEDERATED_TOKEN_FILE needs AZURE_TENANT_ID and AZURE_CLIENT_ID")
		}
		// The file is rotated, so it is read for every token.
		assertion, err := os.ReadFile(file)
		if err != nil {
			return "", time.Time{}, err
		}
		return e.clientCredentials(ctx, tenant, url.Values{
			"client_id":             {clientID},
			"client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"},
			"client_assertion":      {strings.TrimSpace(string(assertion))},
		})
	}

	var errs []error
	if _, err := exec.LookPath("az"); err == nil {
		token, expires, err := azureCLI(ctx)
		if err == nil {
			return token, expires, nil
		}
		errs = append(errs, fmt.Errorf("the Azure CLI: %w", err))
	}

	token, expires, err := e.managedIdentity(ctx, clientID)
	if err == nil {
		return token, expires, nil
	}
	errs = append(errs, fmt.Errorf("managed identity: %w", err))

	return "", time.Time{}, fmt.Errorf("no credentials worked; set AZURE_STORAGE_KEY or AZURE_STORAGE_SAS_TOKEN, a service principal (AZURE_TENANT_ID, AZURE_CLIENT_ID, AZURE_CLIENT_SECRET), or run az login: %w", errors.Join(errs...))
}

// clientCredentials asks Microsoft Entra ID for a token as an application.
func (e *entraTokens) clientCredentials(ctx context.Context, tenant string, form url.Values) (string, time.Time, error) {
	authority := os.Getenv("AZURE_AUTHORITY_HOST")
	if authority == "" {
		authority = "https://login.microsoftonline.com"
	}
	endpoint := strings.TrimSuffix(authority, "/") + "/" + url.PathEscape(tenant) + "/oauth2/v2.0/token"

	form.Set("grant_type", "client_credentials")
	form.Set("scope", storageResource+".default")

	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	err := httpretry.Do(ctx, e.client, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return req, nil
	}, func(resp *http.Response) error {
		if resp.StatusCode != http.StatusOK {
			return httpretry.Failed(resp)
		}
		return json.NewDecoder(resp.Body).Decode(&tok)
	})
	if err != nil {
		return "", time.Time{}, err
	}
	if tok.AccessToken == "" {
		return "", time.Time{}, errors.New("the token response held no access_token")
	}

	return tok.AccessToken, time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second), nil
}

// azureCLI asks the Azure CLI for a token from its login.
func azureCLI(ctx context.Context) (string, time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, "az", "account", "get-access-token", "--resource", storageResource, "--output", "json").Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return "", time.Time{}, errors.New(strings.TrimSpace(string(exit.Stderr)))
		}
		return "", time.Time{}, err
	}

	var tok struct {
		AccessToken string `json:"accessToken"`
		ExpiresOn   int64  `json:"expires_on"`
	}
	if err := json.Unmarshal(out, &tok); err != nil {
		return "", time.Time{}, err
	}
	if tok.AccessToken == "" {
		return "", time.Time{}, errors.New("az returned no accessToken")
	}

	expires := time.Unix(tok.ExpiresOn, 0)
	if tok.ExpiresOn == 0 {
		// An az too old to report expires_on: assume the shortest token
		// lifetime, an hour.
		expires = time.Now().Add(time.Hour)
	}

	return tok.AccessToken, expires, nil
}

// managedIdentity asks the host's managed identity endpoint for a token: App
// Service's when it sets IDENTITY_ENDPOINT, else the VM's metadata service.
func (e *entraTokens) managedIdentity(ctx context.Context, clientID string) (string, time.Time, error) {
	var req *http.Request
	var err error

	if endpoint := os.Getenv("IDENTITY_ENDPOINT"); endpoint != "" {
		q := url.Values{"api-version": {"2019-08-01"}, "resource": {storageResource}}
		if clientID != "" {
			q.Set("client_id", clientID)
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+q.Encode(), nil)
		if err != nil {
			return "", time.Time{}, err
		}
		req.Header.Set("X-IDENTITY-HEADER", os.Getenv("IDENTITY_HEADER"))
	} else {
		// Off Azure nothing answers, so wait only briefly.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*time.Second)
		defer cancel()

		q := url.Values{"api-version": {"2018-02-01"}, "resource": {storageResource}}
		if clientID != "" {
			q.Set("client_id", clientID)
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, imdsEndpoint+"?"+q.Encode(), nil)
		if err != nil {
			return "", time.Time{}, err
		}
		req.Header.Set("Metadata", "true")
	}

	resp, err := e.client.Do(req)
	if err != nil {
		return "", time.Time{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", time.Time{}, httpretry.Failed(resp)
	}

	var tok struct {
		AccessToken string      `json:"access_token"`
		ExpiresOn   json.Number `json:"expires_on"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tok); err != nil {
		return "", time.Time{}, err
	}
	if tok.AccessToken == "" {
		return "", time.Time{}, errors.New("the token response held no access_token")
	}

	expires := time.Now().Add(time.Hour)
	if secs, err := strconv.ParseInt(tok.ExpiresOn.String(), 10, 64); err == nil {
		expires = time.Unix(secs, 0)
	}

	return tok.AccessToken, expires, nil
}
