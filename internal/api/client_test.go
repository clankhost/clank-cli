package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientSendsCookieHeader(t *testing.T) {
	var receivedCookie string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedCookie = r.Header.Get("Cookie")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	}))
	defer server.Close()

	client := New(server.URL, "test-jwt-token")
	var result map[string]string
	err := client.get("/api/health", &result)
	if err != nil {
		t.Fatalf("GET failed: %v", err)
	}

	expected := "clank_session=test-jwt-token"
	if receivedCookie != expected {
		t.Errorf("expected Cookie header %q, got %q", expected, receivedCookie)
	}
}

func TestClientPostJSON(t *testing.T) {
	var receivedBody map[string]string
	var receivedContentType string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedContentType = r.Header.Get("Content-Type")
		json.NewDecoder(r.Body).Decode(&receivedBody)
		w.WriteHeader(201)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"id": "123"})
	}))
	defer server.Close()

	client := New(server.URL, "token")
	body := map[string]string{"name": "test"}
	var result map[string]string
	err := client.post("/api/projects", body, &result)
	if err != nil {
		t.Fatalf("POST failed: %v", err)
	}

	if receivedContentType != "application/json" {
		t.Errorf("expected Content-Type application/json, got %q", receivedContentType)
	}
	if receivedBody["name"] != "test" {
		t.Errorf("expected body name 'test', got %q", receivedBody["name"])
	}
	if result["id"] != "123" {
		t.Errorf("expected result id '123', got %q", result["id"])
	}
}

func TestClientHandles401(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		json.NewEncoder(w).Encode(map[string]string{"detail": "Not authenticated"})
	}))
	defer server.Close()

	client := New(server.URL, "expired-token")
	err := client.get("/api/auth/me", nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	if !IsUnauthorized(err) {
		t.Errorf("expected unauthorized error, got: %v", err)
	}
}

func TestClientHandles404(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		json.NewEncoder(w).Encode(map[string]string{"detail": "Not found"})
	}))
	defer server.Close()

	client := New(server.URL, "token")
	err := client.get("/api/projects/nonexistent", nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	if !IsNotFound(err) {
		t.Errorf("expected not found error, got: %v", err)
	}
}

func TestClientHandles409(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(409)
		json.NewEncoder(w).Encode(map[string]string{"detail": "Deployment in progress"})
	}))
	defer server.Close()

	client := New(server.URL, "token")
	err := client.post("/api/services/123/deploy", nil, nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	if !IsConflict(err) {
		t.Errorf("expected conflict error, got: %v", err)
	}
}

func TestClientSetsContentTypeOnBodilessPost(t *testing.T) {
	var receivedContentType string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedContentType = r.Header.Get("Content-Type")
		w.WriteHeader(204)
	}))
	defer server.Close()

	client := New(server.URL, "token")
	// POST with nil body — should still send Content-Type.
	err := client.post("/api/services/123/deploy", nil, nil)
	if err != nil {
		t.Fatalf("POST failed: %v", err)
	}

	if receivedContentType != "application/json" {
		t.Errorf("expected Content-Type application/json on bodiless POST, got %q", receivedContentType)
	}
}

func TestClientSetsContentTypeOnDelete(t *testing.T) {
	var receivedContentType string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedContentType = r.Header.Get("Content-Type")
		w.WriteHeader(204)
	}))
	defer server.Close()

	client := New(server.URL, "token")
	err := client.delete("/api/services/env-vars/123")
	if err != nil {
		t.Fatalf("DELETE failed: %v", err)
	}

	if receivedContentType != "application/json" {
		t.Errorf("expected Content-Type application/json on DELETE, got %q", receivedContentType)
	}
}

func TestLoginExtractsCookie(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/auth/login" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}

		var body LoginRequest
		json.NewDecoder(r.Body).Decode(&body)
		if body.Email != "admin@test.com" || body.Password != "secret" {
			t.Error("unexpected credentials")
		}

		http.SetCookie(w, &http.Cookie{
			Name:     "clank_session",
			Value:    "fake-jwt-token-12345",
			HttpOnly: true,
			Path:     "/",
		})
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(LoginResponse{
			Message: "Login successful",
			User: struct {
				ID    string `json:"id"`
				Email string `json:"email"`
			}{ID: "user-1", Email: "admin@test.com"},
		})
	}))
	defer server.Close()

	client := New(server.URL, "")
	resp, token, err := Login(client, "admin@test.com", "secret")
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}

	if token != "fake-jwt-token-12345" {
		t.Errorf("expected token 'fake-jwt-token-12345', got %q", token)
	}
	if resp.User.Email != "admin@test.com" {
		t.Errorf("expected email 'admin@test.com', got %q", resp.User.Email)
	}
}

func TestParseAPIErrorValidationArrayAndHTMLGatewayAndSSE(t *testing.T) {
	t.Run("FastAPI 422 validation array", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"detail":[{"loc":["body","port"],"msg":"Input should be a valid integer","type":"int_parsing"},{"loc":["body","name"],"msg":"Field required"}]}`))
		}))
		defer srv.Close()

		err := New(srv.URL, "tok").post("/api/services", map[string]any{}, nil)
		if err == nil {
			t.Fatal("expected error")
		}
		apiErr, ok := err.(*APIError)
		if !ok {
			t.Fatalf("expected *APIError, got %T: %v", err, err)
		}
		want := "port: Input should be a valid integer; name: Field required"
		if apiErr.Detail != want {
			t.Fatalf("Detail = %q, want %q", apiErr.Detail, want)
		}
	})

	t.Run("HTML 502 gateway body replaced with concise error and hint", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`<!DOCTYPE html><html><body><h1>502 Bad Gateway</h1><p>cloudflare</p></body></html>`))
		}))
		defer srv.Close()

		err := New(srv.URL, "tok").get("/api/projects", nil)
		if err == nil {
			t.Fatal("expected error")
		}
		msg := err.Error()
		if contains := "<!DOCTYPE"; len(msg) > 0 && (msg == "" || stringContains(msg, contains) || stringContains(msg, "<html>")) {
			t.Fatalf("raw HTML leaked into error: %q", msg)
		}
		if !stringContains(msg, "502") || !stringContains(msg, "Hint:") {
			t.Fatalf("expected concise 502 error with hint, got: %q", msg)
		}
	})

	t.Run("SSEStreamContext shares parseAPIError 401 hint", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":"Not authenticated"}`))
		}))
		defer srv.Close()

		_, err := New(srv.URL, "expired").SSEStream("/api/services/1/logs/stream")
		if err == nil {
			t.Fatal("expected error")
		}
		if !IsUnauthorized(err) || !stringContains(err.Error(), "clank login") {
			t.Fatalf("expected 401 with login hint from SSEStream, got: %v", err)
		}
	})

	t.Run("error_type and status hints", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusPreconditionFailed)
			_, _ = w.Write([]byte(`{"detail":"Low disk space","error_type":"disk_guard_blocked"}`))
		}))
		defer srv.Close()

		err := New(srv.URL, "tok").post("/api/services/1/deploy", nil, nil)
		apiErr, ok := err.(*APIError)
		if !ok {
			t.Fatalf("expected *APIError, got %T", err)
		}
		if apiErr.ErrorType != "disk_guard_blocked" {
			t.Fatalf("ErrorType = %q, want disk_guard_blocked", apiErr.ErrorType)
		}
		if !stringContains(apiErr.Hint, "clank servers cleanup") {
			t.Fatalf("Hint = %q, expected cleanup guidance", apiErr.Hint)
		}
	})
}

func stringContains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexString(s, sub) >= 0)
}

func indexString(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
