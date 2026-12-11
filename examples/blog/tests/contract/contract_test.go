//go:build contract

package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"sync"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func contractBaseURL() string {
	if v := os.Getenv("CONTRACT_BASE_URL"); v != "" {
		return v
	}
	return "http://localhost:8080"
}

func contractWSURL() string {
	if v := os.Getenv("CONTRACT_WS_URL"); v != "" {
		return v
	}
	return "ws://localhost:8080"
}

func contractToken() string {
	return os.Getenv("CONTRACT_TOKEN")
}

// contractCookie is a Cookie header (sid=…) of a signed-in session: with
// opaque sessions the session cookie is the only credential.
func contractCookie() string {
	return os.Getenv("CONTRACT_COOKIE")
}

func contractRefreshToken() string {
	return os.Getenv("CONTRACT_REFRESH_TOKEN")
}

func contractEmail() string {
	return os.Getenv("CONTRACT_EMAIL")
}

func contractPassword() string {
	return os.Getenv("CONTRACT_PASSWORD")
}

func fillPathParams(path string) string {
	re := regexp.MustCompile(`\{[a-zA-Z0-9]+\}`)
	return re.ReplaceAllString(path, "test")
}

func fillPathParamsRequired(t *testing.T, path string) string {
	re := regexp.MustCompile(`\{([a-zA-Z0-9_]+)\}`)
	missing := false
	out := re.ReplaceAllStringFunc(path, func(match string) string {
		name := strings.Trim(match, "{}")
		envKey := "CONTRACT_PARAM_" + strings.ToUpper(name)
		if v := os.Getenv(envKey); v != "" {
			return v
		}
		envKey = "CONTRACT_" + strings.ToUpper(name)
		if v := os.Getenv(envKey); v != "" {
			return v
		}
		missing = true
		return "test"
	})
	if missing {
		t.Skip("path params not provided via CONTRACT_PARAM_*")
	}
	return out
}

type authState struct {
	accessToken  string
	refreshToken string
	cookie       string
	email        string
	password     string
	ready        bool
}

// apply signs a request in with what the server gave: the session cookies
// and, where the answer carried one, the bearer token.
func (a authState) apply(h http.Header) {
	if a.cookie != "" {
		h.Set("Cookie", a.cookie)
	}
	if a.accessToken != "" {
		h.Set("Authorization", "Bearer "+a.accessToken)
	}
}

// cookieHeader turns a sign-in's Set-Cookie into a Cookie header.
func cookieHeader(cookies []*http.Cookie) string {
	parts := make([]string, 0, len(cookies))
	for _, c := range cookies {
		if c.Value != "" && c.MaxAge >= 0 {
			parts = append(parts, c.Name+"="+c.Value)
		}
	}
	return strings.Join(parts, "; ")
}

// contractCredentials is the signed-in caller, or skips the test.
func contractCredentials(t *testing.T) authState {
	t.Helper()
	auth := ensureAuth(t)
	if auth.accessToken == "" && auth.cookie == "" {
		t.Skip("no credential: set CONTRACT_COOKIE or CONTRACT_TOKEN")
	}
	return auth
}

var authOnce sync.Once
var authCtx authState

func ensureAuth(t *testing.T) authState {
	authOnce.Do(func() {
		if token, cookie := contractToken(), contractCookie(); token != "" || cookie != "" {
			authCtx.accessToken = token
			authCtx.cookie = cookie
			authCtx.refreshToken = contractRefreshToken()
			authCtx.email = contractEmail()
			authCtx.password = contractPassword()
			authCtx.ready = true
			return
		}
	})
	if !authCtx.ready {
		t.Skip("auth bootstrap not available")
	}
	return authCtx
}

func TestContractHTTPUnauthorized(t *testing.T) {
	baseURL := contractBaseURL()
	client := &http.Client{Timeout: 10 * time.Second}
	t.Run("GetProfile_unauthorized", func(t *testing.T) {
		url := baseURL + fillPathParams("/auth/profile")
		req, err := http.NewRequest("GET", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})
	t.Run("UpdateProfile_unauthorized", func(t *testing.T) {
		url := baseURL + fillPathParams("/auth/profile")
		req, err := http.NewRequest("PUT", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})
	t.Run("DeleteComment_unauthorized", func(t *testing.T) {
		url := baseURL + fillPathParams("/comments/{id}")
		req, err := http.NewRequest("DELETE", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})
	t.Run("UpdateComment_unauthorized", func(t *testing.T) {
		url := baseURL + fillPathParams("/comments/{id}")
		req, err := http.NewRequest("PUT", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})
	t.Run("ListMyPosts_unauthorized", func(t *testing.T) {
		url := baseURL + fillPathParams("/my/posts")
		req, err := http.NewRequest("GET", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})
	t.Run("CreatePost_unauthorized", func(t *testing.T) {
		url := baseURL + fillPathParams("/posts")
		req, err := http.NewRequest("POST", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})
	t.Run("DeletePost_unauthorized", func(t *testing.T) {
		url := baseURL + fillPathParams("/posts/{id}")
		req, err := http.NewRequest("DELETE", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})
	t.Run("UpdatePost_unauthorized", func(t *testing.T) {
		url := baseURL + fillPathParams("/posts/{id}")
		req, err := http.NewRequest("PUT", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})
	t.Run("ArchivePost_unauthorized", func(t *testing.T) {
		url := baseURL + fillPathParams("/posts/{id}/archive")
		req, err := http.NewRequest("POST", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})
	t.Run("PublishPost_unauthorized", func(t *testing.T) {
		url := baseURL + fillPathParams("/posts/{id}/publish")
		req, err := http.NewRequest("POST", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})
	t.Run("SubmitPost_unauthorized", func(t *testing.T) {
		url := baseURL + fillPathParams("/posts/{id}/submit")
		req, err := http.NewRequest("POST", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})
	t.Run("CreateComment_unauthorized", func(t *testing.T) {
		url := baseURL + fillPathParams("/posts/{postID}/comments")
		req, err := http.NewRequest("POST", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})
	t.Run("CreateTag_unauthorized", func(t *testing.T) {
		url := baseURL + fillPathParams("/tags")
		req, err := http.NewRequest("POST", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})
	t.Run("DeleteTag_unauthorized", func(t *testing.T) {
		url := baseURL + fillPathParams("/tags/{id}")
		req, err := http.NewRequest("DELETE", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})
	t.Run("UpdateTag_unauthorized", func(t *testing.T) {
		url := baseURL + fillPathParams("/tags/{id}")
		req, err := http.NewRequest("PUT", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})
}

func TestContractHTTPValidation(t *testing.T) {
	baseURL := contractBaseURL()
	client := &http.Client{Timeout: 10 * time.Second}
	t.Run("ChatWithAssistant_validation", func(t *testing.T) {
		url := baseURL + fillPathParams("/assistant/chat") + "?userid=test&message=test"
		req, err := http.NewRequest("POST", url, bytes.NewBufferString("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 400, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("Login_validation", func(t *testing.T) {
		url := baseURL + fillPathParams("/auth/login") + "?email=user@example.com&password=test"
		req, err := http.NewRequest("POST", url, bytes.NewBufferString("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 400, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("Register_validation", func(t *testing.T) {
		url := baseURL + fillPathParams("/auth/register") + "?email=user@example.com&password=test&name=test"
		req, err := http.NewRequest("POST", url, bytes.NewBufferString("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 400, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("UpdateComment_validation", func(t *testing.T) {
		url := baseURL + fillPathParams("/comments/{id}") + "?content=test"
		req, err := http.NewRequest("PUT", url, bytes.NewBufferString("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		contractCredentials(t).apply(req.Header)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 400, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("CreatePost_validation", func(t *testing.T) {
		url := baseURL + fillPathParams("/posts") + "?title=test&content=test"
		req, err := http.NewRequest("POST", url, bytes.NewBufferString("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		contractCredentials(t).apply(req.Header)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 400, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("CreateComment_validation", func(t *testing.T) {
		url := baseURL + fillPathParams("/posts/{postID}/comments") + "?content=test"
		req, err := http.NewRequest("POST", url, bytes.NewBufferString("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		contractCredentials(t).apply(req.Header)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 400, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("CreateTag_validation", func(t *testing.T) {
		url := baseURL + fillPathParams("/tags") + "?name=test"
		req, err := http.NewRequest("POST", url, bytes.NewBufferString("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		contractCredentials(t).apply(req.Header)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 400, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("SendInvitationEmail_validation", func(t *testing.T) {
		url := baseURL + fillPathParams("/notifications/invitation") + "?email=user@example.com&invitername=test&inviteurl=test"
		req, err := http.NewRequest("POST", url, bytes.NewBufferString("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 400, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("SendPasswordResetEmail_validation", func(t *testing.T) {
		url := baseURL + fillPathParams("/notifications/password-reset") + "?email=user@example.com&reseturl=test"
		req, err := http.NewRequest("POST", url, bytes.NewBufferString("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 400, got %d: %s", resp.StatusCode, string(body))
		}
	})
}

func TestContractHTTPPositive(t *testing.T) {
	baseURL := contractBaseURL()
	client := &http.Client{Timeout: 10 * time.Second}
	t.Run("ChatWithAssistant_positive", func(t *testing.T) {
		url := baseURL + fillPathParamsRequired(t, "/assistant/chat") + "?userid=test&message=test"
		payload := "{\"message\":\"test\",\"userid\":\"test\"}"
		req, err := http.NewRequest("POST", url, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 2xx, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("Login_positive", func(t *testing.T) {
		url := baseURL + fillPathParamsRequired(t, "/auth/login") + "?email=user@example.com&password=test"
		payload := "{\"email\":\"user@example.com\",\"password\":\"test1234\"}"
		req, err := http.NewRequest("POST", url, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 2xx, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("UpdateProfile_positive", func(t *testing.T) {
		url := baseURL + fillPathParamsRequired(t, "/auth/profile")
		payload := "{}"
		req, err := http.NewRequest("PUT", url, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		contractCredentials(t).apply(req.Header)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 2xx, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("Register_positive", func(t *testing.T) {
		url := baseURL + fillPathParamsRequired(t, "/auth/register") + "?email=user@example.com&password=test&name=test"
		payload := "{\"email\":\"user@example.com\",\"name\":\"test\",\"password\":\"test1234\"}"
		req, err := http.NewRequest("POST", url, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 2xx, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("DeleteComment_positive", func(t *testing.T) {
		url := baseURL + fillPathParamsRequired(t, "/comments/{id}")
		payload := "{}"
		req, err := http.NewRequest("DELETE", url, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		contractCredentials(t).apply(req.Header)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 2xx, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("UpdateComment_positive", func(t *testing.T) {
		url := baseURL + fillPathParamsRequired(t, "/comments/{id}") + "?content=test"
		payload := "\"test\""
		req, err := http.NewRequest("PUT", url, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		contractCredentials(t).apply(req.Header)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 2xx, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("CreatePost_positive", func(t *testing.T) {
		url := baseURL + fillPathParamsRequired(t, "/posts") + "?title=test&content=test"
		payload := "{\"content\":\"test\",\"title\":\"test\"}"
		req, err := http.NewRequest("POST", url, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		contractCredentials(t).apply(req.Header)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 2xx, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("DeletePost_positive", func(t *testing.T) {
		url := baseURL + fillPathParamsRequired(t, "/posts/{id}")
		payload := "{}"
		req, err := http.NewRequest("DELETE", url, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		contractCredentials(t).apply(req.Header)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 2xx, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("UpdatePost_positive", func(t *testing.T) {
		url := baseURL + fillPathParamsRequired(t, "/posts/{id}")
		payload := "{}"
		req, err := http.NewRequest("PUT", url, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		contractCredentials(t).apply(req.Header)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 2xx, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("ArchivePost_positive", func(t *testing.T) {
		url := baseURL + fillPathParamsRequired(t, "/posts/{id}/archive")
		payload := "{}"
		req, err := http.NewRequest("POST", url, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		contractCredentials(t).apply(req.Header)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 2xx, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("PublishPost_positive", func(t *testing.T) {
		url := baseURL + fillPathParamsRequired(t, "/posts/{id}/publish")
		payload := "{}"
		req, err := http.NewRequest("POST", url, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		contractCredentials(t).apply(req.Header)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 2xx, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("SubmitPost_positive", func(t *testing.T) {
		url := baseURL + fillPathParamsRequired(t, "/posts/{id}/submit")
		payload := "{}"
		req, err := http.NewRequest("POST", url, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		contractCredentials(t).apply(req.Header)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 2xx, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("CreateComment_positive", func(t *testing.T) {
		url := baseURL + fillPathParamsRequired(t, "/posts/{postID}/comments") + "?content=test"
		payload := "\"test\""
		req, err := http.NewRequest("POST", url, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		contractCredentials(t).apply(req.Header)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 2xx, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("CreateTag_positive", func(t *testing.T) {
		url := baseURL + fillPathParamsRequired(t, "/tags") + "?name=test"
		payload := "\"test\""
		req, err := http.NewRequest("POST", url, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		contractCredentials(t).apply(req.Header)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 2xx, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("DeleteTag_positive", func(t *testing.T) {
		url := baseURL + fillPathParamsRequired(t, "/tags/{id}")
		payload := "{}"
		req, err := http.NewRequest("DELETE", url, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		contractCredentials(t).apply(req.Header)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 2xx, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("UpdateTag_positive", func(t *testing.T) {
		url := baseURL + fillPathParamsRequired(t, "/tags/{id}")
		payload := "{}"
		req, err := http.NewRequest("PUT", url, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		contractCredentials(t).apply(req.Header)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 2xx, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("SendInvitationEmail_positive", func(t *testing.T) {
		url := baseURL + fillPathParamsRequired(t, "/notifications/invitation") + "?email=user@example.com&invitername=test&inviteurl=test"
		payload := "{\"email\":\"user@example.com\",\"invitername\":\"test\",\"inviteurl\":\"test\"}"
		req, err := http.NewRequest("POST", url, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 2xx, got %d: %s", resp.StatusCode, string(body))
		}
	})
	t.Run("SendPasswordResetEmail_positive", func(t *testing.T) {
		url := baseURL + fillPathParamsRequired(t, "/notifications/password-reset") + "?email=user@example.com&reseturl=test"
		payload := "{\"email\":\"user@example.com\",\"reseturl\":\"test\"}"
		req, err := http.NewRequest("POST", url, bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("expected 2xx, got %d: %s", resp.StatusCode, string(body))
		}
	})
}

func TestContractWebSocket(t *testing.T) {
	baseURL := contractWSURL()
}
