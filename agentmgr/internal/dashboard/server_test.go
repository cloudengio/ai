// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package dashboard

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloudeng.io/cmdutil/keys"
	"cloudeng.io/cmdutil/keys/keyscmd"
	"cloudeng.io/file/localfs"
	"cloudeng.io/webapp/cookies"
	"cloudeng.io/webapp/webauth/jwtutil"
	"cloudeng.io/webapp/webauth/jwtutil/jwtcmd"
	"cloudeng.io/webapp/websec"
)

func TestValidateLoopbackListen(t *testing.T) {
	for _, okAddr := range []string{"127.0.0.1:8088", "localhost:8088", "[::1]:8088"} {
		if err := websec.ValidateLoopbackListen(okAddr); err != nil {
			t.Errorf("ValidateLoopbackListen(%q) unexpected error: %v", okAddr, err)
		}
	}
	for _, badAddr := range []string{"0.0.0.0:8088", "192.168.1.1:8088", ":8088", "not-an-addr"} {
		if err := websec.ValidateLoopbackListen(badAddr); err == nil {
			t.Errorf("ValidateLoopbackListen(%q) expected error, got nil", badAddr)
		}
	}
}

func TestJWTCreateAndSecuredWebServer(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	for _, alg := range []jwtcmd.Algorithm{jwtcmd.Ed25519, jwtcmd.MLDSA44} {
		t.Run(string(alg), func(t *testing.T) {
			privPath := filepath.Join(tmp, string(alg)+"-priv.json")
			pubPath := filepath.Join(tmp, string(alg)+"-pub.json")
			err := jwtcmd.Create(ctx, jwtcmd.CreateFlags{
				KeyUser:   "alice",
				KeyID:     "key-" + string(alg),
				PublicKey: pubPath,
				Algorithm: alg,
			}, privPath)
			if err != nil {
				t.Fatalf("jwtcmd.Create(%s): %v", alg, err)
			}

			// Also create a second key for negative verification test.
			otherPriv := filepath.Join(tmp, string(alg)+"-other.json")
			if err := jwtcmd.Create(ctx, jwtcmd.CreateFlags{
				KeyUser:   "mallory",
				KeyID:     "other-" + string(alg),
				Algorithm: alg,
			}, otherPriv); err != nil {
				t.Fatalf("jwtcmd.Create(other): %v", err)
			}

			issuerCfg := Config{
				Keys: []string{privPath, otherPriv},
				JWTIssuer: &jwtcmd.IssuerConfig{
					SigningKey: keys.KeySpec{User: "alice", ID: "key-" + string(alg)},
					JWTCookieSignerConfig: jwtutil.JWTCookieSignerConfig{
						JWTCookieConfig: jwtutil.JWTCookieConfig{
							Name:     "agentmgr_jwt",
							Insecure: true,
							ScopeAndDuration: cookies.ScopeAndDuration{
								Path:     "/",
								Duration: time.Hour,
							},
						},
						JWTSignerConfig: jwtutil.JWTSignerConfig{
							Issuer:   "agentmgr-test",
							Audience: []string{"agentmgr-web"},
							Duration: time.Hour,
						},
					},
				},
			}
			verifierCfg := Config{
				Keys: []string{pubPath},
				WebUI: WebUIConfig{
					JWTVerification: &jwtcmd.VerifierConfig{
						VerificationKeys: []keys.KeySpec{{User: "alice", ID: "key-" + string(alg)}},
						JWTCookieValidatorConfig: jwtutil.JWTCookieValidatorConfig{
							JWTCookieConfig: jwtutil.JWTCookieConfig{
								Name:     "agentmgr_jwt",
								Insecure: true,
							},
							JWTValidatorConfig: jwtutil.JWTValidatorConfig{
								Issuer:   "agentmgr-test",
								Audience: []string{"agentmgr-web"},
							},
						},
					},
				},
			}

			issuerCtx, err := WithKeysContext(ctx, issuerCfg)
			if err != nil {
				t.Fatalf("WithKeysContext(issuer): %v", err)
			}
			verifierCtx, err := WithKeysContext(ctx, verifierCfg)
			if err != nil {
				t.Fatalf("WithKeysContext(verifier): %v", err)
			}

			// Issue a valid cookie using jwtutil.NewJWTIssuer.
			validCookie := issueTestCookie(issuerCtx, t, issuerCfg.JWTIssuer.SigningKey, issuerCfg.JWTIssuer)
			wrongCookie := issueTestCookie(issuerCtx, t, keys.KeySpec{User: "mallory", ID: "other-" + string(alg)}, issuerCfg.JWTIssuer)

			scanner, err := NewScanner(filepath.Join(tmp, "claude"), nil, Filter{})
			if err != nil {
				t.Fatalf("NewScanner: %v", err)
			}
			ws := NewWebServer(scanner)
			ws.Publish(Snapshot{
				GeneratedAt: time.Now().UTC(),
				Sessions: []Session{{
					Agent:          AgentClaude,
					Surface:        SurfaceCLI,
					SessionID:      "s1",
					WorkingDir:     "/tmp/proj",
					LastPrompt:     "hello world",
					LastPromptTime: time.Now().UTC(),
					State:          StateActive,
				}},
			})

			secured, err := NewSecuredHandler(verifierCtx, ws, verifierCfg)
			if err != nil {
				t.Fatalf("NewSecuredHandler: %v", err)
			}
			srv := httptest.NewServer(secured)
			defer srv.Close()

			verifySecuredEndpoints(t, srv.URL, validCookie, wrongCookie)

			// 6. SSE /api/events receives initial snapshot and published update.
			if alg == "ed25519" {
				testSSEStream(t, srv.URL, validCookie, ws)
			}
		})
	}
}

func verifySecuredEndpoints(t *testing.T, baseURL string, validCookie, wrongCookie *http.Cookie) {
	t.Helper()
	// 1. Missing cookie -> rejected.
	resp, err := http.Get(baseURL + "/api/sessions")
	if err != nil {
		t.Fatalf("GET without cookie: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Errorf("expected non-200 without cookie, got 200")
	}

	// 2. Wrong signing key -> rejected.
	req, _ := http.NewRequest(http.MethodGet, baseURL+"/api/sessions", nil)
	req.AddCookie(wrongCookie)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET with wrong cookie: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Errorf("expected non-200 with wrong cookie, got 200")
	}

	// 3. Foreign Host header -> rejected.
	req, _ = http.NewRequest(http.MethodGet, baseURL+"/api/sessions", nil)
	req.Host = "evil.example.com"
	req.AddCookie(validCookie)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET with foreign host: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Errorf("expected non-200 with foreign Host, got 200")
	}

	// 4. Cross-site Sec-Fetch-Site -> rejected.
	req, _ = http.NewRequest(http.MethodGet, baseURL+"/api/sessions", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.AddCookie(validCookie)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET with cross-site header: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Errorf("expected non-200 with cross-site Sec-Fetch-Site, got 200")
	}

	// 5. Valid cookie -> 200 OK on / and /api/sessions.
	req, _ = http.NewRequest(http.MethodGet, baseURL+"/api/sessions", nil)
	req.AddCookie(validCookie)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /api/sessions: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var got Snapshot
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("decode /api/sessions: %v", err)
	}
	if len(got.Sessions) != 1 || got.Sessions[0].LastPrompt != "hello world" {
		t.Errorf("unexpected snapshot: %+v", got)
	}
}

func issueTestCookie(ctx context.Context, t *testing.T, spec keys.KeySpec, jc *jwtcmd.IssuerConfig) *http.Cookie {
	t.Helper()
	cs, err := jc.NewCookieSigner(ctx, spec)
	if err != nil {
		t.Fatalf("NewCookieSigner(%v): %v", spec, err)
	}
	tok, err := cs.NewToken("alice", nil)
	if err != nil {
		t.Fatalf("NewToken: %v", err)
	}
	c, err := cs.Cookie(ctx, tok)
	if err != nil {
		t.Fatalf("Cookie: %v", err)
	}
	return c
}

func testSSEStream(t *testing.T, baseURL string, cookie *http.Cookie, ws *WebServer) {
	t.Helper()
	sseCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	req, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, baseURL+"/api/events", nil)
	req.AddCookie(cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /api/events: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/events status %d", resp.StatusCode)
	}

	scanner := bufio.NewScanner(resp.Body)
	gotEvent := make(chan string, 4)
	go func() {
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "data: ") {
				gotEvent <- strings.TrimPrefix(line, "data: ")
			}
		}
	}()

	select {
	case data := <-gotEvent:
		if !strings.Contains(data, "hello world") {
			t.Errorf("initial SSE data = %q, want hello world", data)
		}
	case <-sseCtx.Done():
		t.Fatalf("timed out waiting for initial SSE event")
	}

	ws.Publish(Snapshot{
		GeneratedAt: time.Now().UTC(),
		Sessions: []Session{{
			Agent:          AgentAgy,
			Surface:        SurfaceCLI,
			SessionID:      "s2",
			WorkingDir:     "/tmp/agy",
			LastPrompt:     "updated prompt",
			LastPromptTime: time.Now().UTC(),
			State:          StateActive,
		}},
	})

	select {
	case data := <-gotEvent:
		if !strings.Contains(data, "updated prompt") {
			t.Errorf("published SSE data = %q, want updated prompt", data)
		}
	case <-sseCtx.Done():
		t.Fatalf("timed out waiting for published SSE event")
	}
}

func TestConfigSpec(t *testing.T) {
	spec := ConfigSpec()
	if spec.Path == "" {
		t.Errorf("expected non-empty ConfigSpec.Path")
	}
}

// TestJWTCreatedKeyInKeychainItem checks that a key written by jwt create,
// and stored unchanged in a keychain item (as by
// "agentmgr jwt create ... - | cloudeng-keychain write <item> -"), can be
// loaded and used for signing.
func TestJWTCreatedKeyInKeychainItem(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	keyFile := filepath.Join(tmp, "alice.json")
	var out strings.Builder
	if err := jwtcmd.Create(ctx, jwtcmd.CreateFlags{KeyUser: "alice", KeyID: "kc-1"}, keyFile,
		jwtcmd.WithCreateOutput(&out)); err != nil {
		t.Fatalf("Create: %v", err)
	}
	// A local filesystem stands in for the keychain: items are file names,
	// so the key file is used as the keychain item as is.
	itemPath := keyFile
	fs := localfs.New()
	kctx := keyscmd.ContextWithReadOnlyKeychainFS(ctx, fs)
	ims := keys.NewInMemoryKeyStore()
	if err := jwtcmd.LoadKeys(kctx, ims, nil, []string{itemPath}); err != nil {
		t.Fatalf("LoadKeys from keychain item: %v", err)
	}
	sctx := keys.ContextWithKeyStore(ctx, ims)
	if _, err := jwtutil.SignerForKey(sctx, keys.KeySpec{User: "alice", ID: "kc-1"}); err != nil {
		t.Fatalf("SignerForKey from keychain item: %v", err)
	}
}
