package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func signedRequest(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("X-GitHub-Event", "workflow_job")
	mac := hmac.New(sha256.New, []byte(config.Github.Webhook.Key))
	_, _ = mac.Write([]byte(body))
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	return req
}

func TestWebhookRejectsWrongMethodAndEvent(t *testing.T) {
	config = &Config{}
	config.Github.Webhook.Key = "test-secret"
	for _, tc := range []struct {
		name string
		method string
		event string
		want int
	}{
		{name: "method", method: http.MethodGet, event: "workflow_job", want: http.StatusMethodNotAllowed},
		{name: "event", method: http.MethodPost, event: "push", want: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/", strings.NewReader("{}"))
			req.Header.Set("X-GitHub-Event", tc.event)
			rr := httptest.NewRecorder()
			ghHandle(rr, req)
			if rr.Code != tc.want { t.Fatalf("status = %d, want %d", rr.Code, tc.want) }
		})
	}
}

func TestWebhookRejectsOversizedBody(t *testing.T) {
	config = &Config{}
	config.Github.Webhook.Key = "test-secret"
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("x", maxWebhookBodyBytes+1)))
	req.Header.Set("X-GitHub-Event", "workflow_job")
	if err := ghHandleRequest(req.Context(), req); err != errWebhookTooLarge {
		t.Fatalf("error = %v, want %v", err, errWebhookTooLarge)
	}
}

func TestWebhookRejectsMalformedSignature(t *testing.T) {
	config = &Config{}
	config.Github.Webhook.Key = "test-secret"
	req := signedRequest("null")
	req.Header.Set("X-Hub-Signature-256", "sha256=not-hex")
	if err := ghHandleRequest(req.Context(), req); !errorsIs(err, errWebhookSignature) {
		t.Fatalf("error = %v, want signature rejection", err)
	}
}

func TestWebhookRejectsJSONNull(t *testing.T) {
	config = &Config{}
	config.Github.Webhook.Key = "test-secret"
	req := signedRequest("null")
	err := ghHandleRequest(req.Context(), req)
	if err == nil || !strings.Contains(err.Error(), "JSON null") {
		t.Fatalf("error = %v, want JSON null rejection", err)
	}
}

func TestWebhookIgnoresNonQueuedAction(t *testing.T) {
	config = &Config{}
	config.Github.Webhook.Key = "test-secret"
	req := signedRequest("{\"action\":\"completed\"}")
	if err := ghHandleRequest(req.Context(), req); err != nil {
		t.Fatalf("non-queued event returned error: %v", err)
	}
}

func TestWebhookIgnoresHostedRunner(t *testing.T) {
	config = &Config{}
	config.Github.Webhook.Key = "test-secret"
	body := "{\"action\":\"queued\",\"workflow_job\":{\"id\":42,\"labels\":[\"ubuntu-latest\"]},\"repository\":{\"name\":\"repo\",\"owner\":{\"login\":\"owner\"}}}"
	req := signedRequest(body)
	if err := ghHandleRequest(req.Context(), req); err != nil {
		t.Fatalf("hosted runner event returned error: %v", err)
	}
}

func TestShellQuote(t *testing.T) {
	got := shellQuote("token'with'quotes")
	want := "'token'\"'\"'with'\"'\"'quotes'"
	if got != want { t.Fatalf("shellQuote() = %q, want %q", got, want) }
}

func TestIncusUserDataQuotesDynamicValuesAndUsesMultilineYAML(t *testing.T) {
	config = &Config{}
	config.Github.Agent.Version = "2.307.1"
	got := incusUserData("amd64", []string{"self-hosted", "label'with'quote"}, "owner/repo", "tok'en")
	if !strings.HasPrefix(got, "#cloud-config\n") {
		t.Fatalf("cloud-init data is not valid multiline YAML: %q", got[:min(len(got), 40)])
	}
	if strings.Contains(got, "\\npackage_update") {
		t.Fatal("cloud-init data contains literal backslash-n instead of line breaks")
	}
	if !strings.Contains(got, "'tok'\"'\"'en'") || !strings.Contains(got, "'label'\"'\"'with'\"'\"'quote'") {
		t.Fatalf("dynamic shell arguments were not safely quoted: %s", got)
	}
}

func TestNormalizeResource(t *testing.T) {
	for input, want := range map[string]string{
		"4G": "4GiB", "512M": "512MiB", "1T": "1TiB", "4GiB": "4GiB",
	} {
		if got := normalizeResource(input); got != want {
			t.Errorf("normalizeResource(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestLoadConfigRejectsMisspelledArchitecture(t *testing.T) {
	data := []byte("defaults:\n  archtecture: amd64\n")
	if _, err := loadConfig(data); err == nil { t.Fatal("expected unknown YAML key to be rejected") }
}

func TestLoadConfigRejectsMultipleDocuments(t *testing.T) {
	data := []byte("defaults: {}\n---\ndefaults: {}\n")
	if _, err := loadConfig(data); err == nil { t.Fatal("expected multiple YAML documents to be rejected") }
}

func TestLoadConfigAcceptsCompleteConfiguration(t *testing.T) {
	data := []byte(strings.Join([]string{
		"defaults:", "  architecture: amd64", "  cpu: 4", "  memory: 4GiB", "  disk: 50GiB",
		"  image: ubuntu/24.04", "daemon:", "  listen: 127.0.0.1:8080", "incus:", "  client:",
		"    certificate: client-cert", "    key: client-key", "  project: runners", "  server:",
		"    url: https://incus.example", "    certificate: server-cert", "github:", "  agent:",
		"    version: 2.307.1", "  token: api-token", "  webhook:", "    key: webhook-secret",
	}, "\n"))
	if _, err := loadConfig(data); err != nil { t.Fatalf("loadConfig() returned error: %v", err) }
}

func TestSignatureUsesHMACSHA256(t *testing.T) {
	config = &Config{}
	config.Github.Webhook.Key = "secret"
	body := []byte("payload")
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
	mac := hmac.New(sha256.New, []byte(config.Github.Webhook.Key))
	_, _ = mac.Write(body)
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	if err := ghValidateSignature(req, body); err != nil { t.Fatalf("valid signature rejected: %v", err) }
}

func errorsIs(err, target error) bool {
	return err != nil && (err == target || strings.Contains(err.Error(), target.Error()))
}
