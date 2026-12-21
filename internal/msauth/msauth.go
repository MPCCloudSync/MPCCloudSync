// Package msauth signs a Microsoft account in with the OAuth 2.0 device authorization grant (the "go to
// microsoft.com/devicelogin and enter this code" flow) and keeps its tokens fresh. It works for personal accounts and
// work or school accounts through the "common" tenant, as a public client (no secret on the device).
package msauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"mpccloudsync.com/cloudsync/internal/netclient"
)

// DefaultScopes: read and write the user's own OneDrive, stay signed in, and read their name.
const DefaultScopes = "Files.ReadWrite User.Read offline_access openid profile"

// Config is the app registration the device signs in through.
type Config struct {
	ClientID  string
	Tenant    string // "common" (personal + work), "consumers", "organizations" or a tenant id
	Scopes    string
	Authority string // default https://login.microsoftonline.com; tests point it at a fake
	HTTP      *http.Client

	// For other device-flow providers (Google): their endpoints, and the client secret Google issues to
	// "TVs and Limited Input devices" clients (which Google doesn't treat as confidential on a device).
	DeviceURL, TokenURL string
	RevokeURL           string // where a sign-in can be ended (Google); "" when the provider has none (Microsoft)
	ClientSecret        string
}

// Google is the device-flow sign-in for Google accounts.
func Google(clientID, secret, scopes string) *Config {
	return &Config{ClientID: clientID, ClientSecret: secret, Scopes: scopes,
		DeviceURL: "https://oauth2.googleapis.com/device/code", TokenURL: "https://oauth2.googleapis.com/token",
		RevokeURL: "https://oauth2.googleapis.com/revoke"}
}

// GoogleScopes: only the files MPC Cloud Sync creates. Who the account is comes from Drive's own account info, so
// nothing else is asked for: with one permission Google's approval page has no checkbox to leave unticked.
const GoogleScopes = "https://www.googleapis.com/auth/drive.file"

// GoogleDriveScope is the permission a Google sign-in must grant.
const GoogleDriveScope = "https://www.googleapis.com/auth/drive.file"

func (c *Config) authority() string {
	if c.Authority != "" {
		return strings.TrimRight(c.Authority, "/")
	}
	return "https://login.microsoftonline.com"
}

func (c *Config) tenant() string {
	if c.Tenant != "" {
		return c.Tenant
	}
	return "common"
}

func (c *Config) scopes() string {
	if c.Scopes != "" {
		return c.Scopes
	}
	return DefaultScopes
}

func (c *Config) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return netclient.API(30 * time.Second)
}

// DeviceCode is what the device shows while the user signs in elsewhere.
type DeviceCode struct {
	UserCode        string
	DeviceCode      string
	VerificationURI string
	ExpiresAt       time.Time
	Interval        time.Duration
	Message         string
}

// Token is a set of OAuth tokens.
type Token struct {
	Access  string    `json:"access_token"`
	Refresh string    `json:"refresh_token"`
	Expiry  time.Time `json:"expiry"`
	Scope   string    `json:"scope,omitempty"` // what was granted, when the sign-in said (Google lets people untick)
}

// Valid reports whether the access token can still be used for a minute or more.
func (t Token) Valid() bool { return t.Access != "" && time.Until(t.Expiry) > time.Minute }

var (
	ErrDeclined = errors.New("access was declined")
	ErrExpired  = errors.New("the code expired before signing in finished")
	ErrNoClient = errors.New("no app (client) ID is set up")
)

// OAuthError is an error response from the token endpoint.
type OAuthError struct {
	Code string
	Desc string
}

func (e *OAuthError) Error() string {
	d := e.Desc
	if i := strings.Index(d, "\r\n"); i > 0 {
		d = d[:i]
	}
	return e.Code + ": " + d
}

func (c *Config) post(ctx context.Context, path string, form url.Values, out any) error {
	if c.ClientID == "" {
		return ErrNoClient
	}
	form.Set("client_id", c.ClientID)
	if c.ClientSecret != "" {
		form.Set("client_secret", c.ClientSecret)
	}
	u := fmt.Sprintf("%s/%s/oauth2/v2.0/%s", c.authority(), url.PathEscape(c.tenant()), path)
	if path == "devicecode" && c.DeviceURL != "" {
		u = c.DeviceURL
	} else if path == "token" && c.TokenURL != "" {
		u = c.TokenURL
	}
	req, err := http.NewRequestWithContext(ctx, "POST", u, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var raw map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return fmt.Errorf("sign-in server: HTTP %d, unreadable reply: %w", resp.StatusCode, err)
	}
	if code, _ := raw["error"].(string); code != "" {
		desc, _ := raw["error_description"].(string)
		return &OAuthError{Code: code, Desc: desc}
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("sign-in server: HTTP %d", resp.StatusCode)
	}
	b, _ := json.Marshal(raw)
	return json.Unmarshal(b, out)
}

// Start asks for a device code.
func (c *Config) Start(ctx context.Context) (*DeviceCode, error) {
	var r struct {
		UserCode        string `json:"user_code"`
		DeviceCode      string `json:"device_code"`
		VerificationURI string `json:"verification_uri"`
		VerificationURL string `json:"verification_url"` // Google's name for it
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
		Message         string `json:"message"`
	}
	if err := c.post(ctx, "devicecode", url.Values{"scope": {c.scopes()}}, &r); err != nil {
		return nil, err
	}
	if r.Interval <= 0 {
		r.Interval = 5
	}
	if r.ExpiresIn <= 0 {
		r.ExpiresIn = 900
	}
	if r.VerificationURI == "" {
		r.VerificationURI = r.VerificationURL
	}
	if r.VerificationURI == "" {
		r.VerificationURI = "https://microsoft.com/devicelogin"
		if c.DeviceURL != "" {
			r.VerificationURI = "https://www.google.com/device"
		}
	}
	return &DeviceCode{
		UserCode: r.UserCode, DeviceCode: r.DeviceCode, VerificationURI: r.VerificationURI,
		ExpiresAt: time.Now().Add(time.Duration(r.ExpiresIn) * time.Second),
		Interval:  time.Duration(r.Interval) * time.Second, Message: r.Message,
	}, nil
}

type tokenReply struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
}

func (r tokenReply) token(prevRefresh string) Token {
	t := Token{Access: r.AccessToken, Refresh: r.RefreshToken, Expiry: time.Now().Add(time.Duration(r.ExpiresIn) * time.Second), Scope: r.Scope}
	if t.Refresh == "" {
		t.Refresh = prevRefresh
	}
	return t
}

// Wait polls until the user finishes signing in, declines, the code expires or ctx ends.
func (c *Config) Wait(ctx context.Context, dc *DeviceCode) (Token, error) {
	interval := dc.Interval
	for {
		select {
		case <-ctx.Done():
			return Token{}, ctx.Err()
		case <-time.After(interval):
		}
		if time.Now().After(dc.ExpiresAt) {
			return Token{}, ErrExpired
		}
		var r tokenReply
		err := c.post(ctx, "token", url.Values{
			"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
			"device_code": {dc.DeviceCode},
		}, &r)
		var oe *OAuthError
		switch {
		case err == nil:
			return r.token(""), nil
		case errors.As(err, &oe) && oe.Code == "authorization_pending":
		case errors.As(err, &oe) && oe.Code == "slow_down":
			interval += 5 * time.Second
		case errors.As(err, &oe) && (oe.Code == "authorization_declined" || oe.Code == "access_denied"):
			return Token{}, ErrDeclined
		case errors.As(err, &oe) && oe.Code == "expired_token":
			return Token{}, ErrExpired
		case errors.As(err, &oe):
			return Token{}, err
		default:
			// network trouble: keep trying until the code expires
		}
	}
}

// Refresh trades a refresh token for new tokens. Refresh tokens rotate: keep the one returned.
func (c *Config) Refresh(ctx context.Context, refresh string) (Token, error) {
	var r tokenReply
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}
	if c.TokenURL == "" {
		form.Set("scope", c.scopes()) // Microsoft wants the scopes again; Google keeps the granted ones
	}
	err := c.post(ctx, "token", form, &r)
	if err != nil {
		return Token{}, err
	}
	return r.token(refresh), nil
}

// Source hands out a valid access token, refreshing it when needed, and reports every new token to Save.
type Source struct {
	Config *Config
	Save   func(Token)

	mu  sync.Mutex
	tok Token
	bad error // set once the refresh token is rejected: the user has to sign in again
}

func NewSource(cfg *Config, tok Token, save func(Token)) *Source {
	return &Source{Config: cfg, tok: tok, Save: save}
}

// ErrSignIn wraps a rejected refresh token.
type ErrSignIn struct{ Err error }

func (e *ErrSignIn) Error() string { return "sign in again: " + e.Err.Error() }
func (e *ErrSignIn) Unwrap() error { return e.Err }

// Token returns a valid access token.
func (s *Source) Token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bad != nil {
		return "", s.bad
	}
	if s.tok.Valid() {
		return s.tok.Access, nil
	}
	if s.tok.Refresh == "" {
		s.bad = &ErrSignIn{errors.New("no refresh token")}
		return "", s.bad
	}
	t, err := s.Config.Refresh(ctx, s.tok.Refresh)
	if err != nil {
		var oe *OAuthError
		if errors.As(err, &oe) && (oe.Code == "invalid_grant" || oe.Code == "interaction_required" || oe.Code == "invalid_client" || oe.Code == "unauthorized_client") {
			s.bad = &ErrSignIn{err}
		}
		return "", err
	}
	s.tok = t
	if s.Save != nil {
		s.Save(t)
	}
	return t.Access, nil
}

// Invalidate forgets the access token (after a 401), so the next Token call refreshes.
func (s *Source) Invalidate() {
	s.mu.Lock()
	s.tok.Access = ""
	s.mu.Unlock()
}

// NeedsSignIn returns the reason the account must sign in again, or nil.
func (s *Source) NeedsSignIn() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bad
}

// Revoke ends a sign-in at the provider, so neither its refresh token nor its access tokens work any more. Providers
// without a way to revoke one app's tokens (Microsoft) do nothing. A token that's already invalid counts as revoked.
func (c *Config) Revoke(ctx context.Context, token string) error {
	if c.RevokeURL == "" || token == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.RevokeURL, strings.NewReader(url.Values{"token": {token}}.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var e struct {
		Error string `json:"error"`
	}
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&e)
	if e.Error == "invalid_token" {
		return nil
	}
	return fmt.Errorf("revoking the sign-in: %s %s", resp.Status, e.Error)
}
