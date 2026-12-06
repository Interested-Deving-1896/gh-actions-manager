package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/go-github/v67/github"
)

const maxWebhookBodyBytes = 1 << 20

var (
	errWebhookTooLarge = errors.New("webhook body exceeds size limit")
	errWebhookMethod   = errors.New("webhook must use POST")
	errWebhookEvent    = errors.New("unsupported GitHub event")
	errWebhookPayload  = errors.New("invalid workflow_job payload")
	errWebhookSignature = errors.New("invalid webhook signature")
)

var (
	githubNamePattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/go-github/v67/github"
)

const maxWebhookBodyBytes = 1 << 20

var (
	errWebhookTooLarge = errors.New("webhook body exceeds size limit")
	errWebhookMethod   = errors.New("webhook must use POST")
	errWebhookEvent    = errors.New("unsupported GitHub event")
	errWebhookPayload  = errors.New("invalid workflow_job payload")
	errWebhookSignature = errors.New("invalid webhook signature")
)

var (
	)
	repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/go-github/v67/github"
)

const maxWebhookBodyBytes = 1 << 20

var (
	errWebhookTooLarge = errors.New("webhook body exceeds size limit")
	errWebhookMethod   = errors.New("webhook must use POST")
	errWebhookEvent    = errors.New("unsupported GitHub event")
	errWebhookPayload  = errors.New("invalid workflow_job payload")
	errWebhookSignature = errors.New("invalid webhook signature")
)

var (
	)
	resourcePattern   = regexp.MustCompile(`^[1-9][0-9]{0,5}(?:M|G|T|MiB|GiB|TiB)?package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/go-github/v67/github"
)

const maxWebhookBodyBytes = 1 << 20

var (
	errWebhookTooLarge = errors.New("webhook body exceeds size limit")
	errWebhookMethod   = errors.New("webhook must use POST")
	errWebhookEvent    = errors.New("unsupported GitHub event")
	errWebhookPayload  = errors.New("invalid workflow_job payload")
	errWebhookSignature = errors.New("invalid webhook signature")
)

var (
	githubNamePattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/go-github/v67/github"
)

const maxWebhookBodyBytes = 1 << 20

var (
	errWebhookTooLarge = errors.New("webhook body exceeds size limit")
	errWebhookMethod   = errors.New("webhook must use POST")
	errWebhookEvent    = errors.New("unsupported GitHub event")
	errWebhookPayload  = errors.New("invalid workflow_job payload")
	errWebhookSignature = errors.New("invalid webhook signature")
)

var (
	)
	repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/go-github/v67/github"
)

const maxWebhookBodyBytes = 1 << 20

var (
	errWebhookTooLarge = errors.New("webhook body exceeds size limit")
	errWebhookMethod   = errors.New("webhook must use POST")
	errWebhookEvent    = errors.New("unsupported GitHub event")
	errWebhookPayload  = errors.New("invalid workflow_job payload")
	errWebhookSignature = errors.New("invalid webhook signature")
)

var (
	)
	)
	imagePattern      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,127}$`)
)

// Github globals.
var ghClient *github.Client

type ghWebhook struct {
	Action   string `json:"action"`
	Workflow struct {
		URL    string   `json:"html_url"`
		ID     int64    `json:"id"`
		Name   string   `json:"name"`
		Labels []string `json:"labels"`
	} `json:"workflow_job"`
	Repository struct {
		Name  string `json:"name"`
		Owner struct {
			Login string `json:"login"`
		} `json:"owner"`
	} `json:"repository"`
}

func normalizeResource(value string) string {
	switch {
	case strings.HasSuffix(value, "G"):
		return strings.TrimSuffix(value, "G") + "GiB"
	case strings.HasSuffix(value, "M"):
		return strings.TrimSuffix(value, "M") + "MiB"
	case strings.HasSuffix(value, "T"):
		return strings.TrimSuffix(value, "T") + "TiB"
	default:
		return value
	}
}

func ghConnect() error {
	ghClient = github.NewClient(nil).WithAuthToken(config.Github.Token)
	return nil
}

func ghValidateSignature(r *http.Request, body []byte) error {
	if config == nil || config.Github.Webhook.Key == "" {
		return errors.New("webhook secret is not configured")
	}
	signature := r.Header.Get("X-Hub-Signature-256")
	const prefix = "sha256="
	if !strings.HasPrefix(signature, prefix) {
		return errors.New("GitHub signature header is missing or malformed")
	}
	provided, err := hex.DecodeString(strings.TrimPrefix(signature, prefix))
	if err != nil || len(provided) != sha256.Size {
		return errors.New("GitHub signature header is malformed")
	}
	mac := hmac.New(sha256.New, []byte(config.Github.Webhook.Key))
	_, _ = mac.Write(body)
	if !hmac.Equal(provided, mac.Sum(nil)) {
		return errors.New("GitHub signature validation failed")
	}
	return nil
}

func webhookHTTPStatus(err error) int {
	switch {
	case errors.Is(err, errWebhookMethod):
		return http.StatusMethodNotAllowed
	case errors.Is(err, errWebhookEvent):
		return http.StatusBadRequest
	case errors.Is(err, errWebhookTooLarge):
		return http.StatusRequestEntityTooLarge
	case errors.Is(err, errWebhookPayload):
		return http.StatusBadRequest
	case errors.Is(err, errWebhookSignature):
		return http.StatusUnauthorized
	default:
		return http.StatusInternalServerError
	}
}

func ghHandle(w http.ResponseWriter, r *http.Request) {
	err := ghHandleRequest(r.Context(), r)
	if err != nil {
		status := webhookHTTPStatus(err)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if status == http.StatusMethodNotAllowed {
			w.Header().Set("Allow", http.MethodPost)
		}
		http.Error(w, http.StatusText(status), status)
		slog.Warn("Rejected GitHub webhook", "status", status, "err", err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func ghHandleRequest(ctx context.Context, r *http.Request) error {
	if r.Method != http.MethodPost {
		return fmt.Errorf("%w: %s", errWebhookMethod, r.Method)
	}
	if r.Header.Get("X-GitHub-Event") != "workflow_job" {
		return fmt.Errorf("%w: expected workflow_job", errWebhookEvent)
	}
	if r.Body == nil {
		return fmt.Errorf("%w: missing body", errWebhookPayload)
	}
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBodyBytes+1))
	if err != nil {
		return fmt.Errorf("failed to read webhook body: %w", err)
	}
	if len(body) > maxWebhookBodyBytes {
		return errWebhookTooLarge
	}
	if err := ghValidateSignature(r, body); err != nil {
		return fmt.Errorf("%w: %v", errWebhookSignature, err)
	}

	var req *ghWebhook
	if err := json.Unmarshal(body, &req); err != nil {
		return fmt.Errorf("%w: malformed JSON: %v", errWebhookPayload, err)
	}
	if req == nil {
		return fmt.Errorf("%w: JSON null is not an object", errWebhookPayload)
	}
	// Other workflow_job actions are valid deliveries but are not provisioning requests.
	if req.Action != "queued" {
		slog.Debug("Ignoring non-queued workflow job event", "action", req.Action)
		return nil
	}
	if req.Workflow.ID <= 0 ||
		!githubNamePattern.MatchString(req.Repository.Owner.Login) ||
		!repositoryPattern.MatchString(req.Repository.Name) ||
		len(req.Workflow.Labels) == 0 {
		return fmt.Errorf("%w: missing or invalid job/repository/labels", errWebhookPayload)
	}
	for _, label := range req.Workflow.Labels {
		if strings.TrimSpace(label) != label || label == "" || strings.ContainsAny(label, "\r\n\x00") {
			return fmt.Errorf("%w: invalid runner label", errWebhookPayload)
		}
	}

	// Only self-hosted jobs are eligible for this worker provider.
	if !slices.Contains(req.Workflow.Labels, "self-hosted") {
		return nil
	}
	if ghClient == nil {
		return errors.New("GitHub client is not initialized")
	}

	slog.Info("New self-hosted runner request", "job_id", req.Workflow.ID, "repository", req.Repository.Owner.Login+"/"+req.Repository.Name, "labels", req.Workflow.Labels)

	instCPU := config.Defaults.CPU
	instMemory := config.Defaults.Memory
	instDisk := config.Defaults.Disk
	instArch := config.Defaults.Architecture
	instOS := config.Defaults.Image

	for _, label := range req.Workflow.Labels {
		fields := strings.SplitN(label, "-", 2)
		if len(fields) != 2 {
			continue
		}
		switch fields[0] {
		case "cpu":
			value, parseErr := strconv.Atoi(fields[1])
			if parseErr != nil || value < 1 || value > 64 {
				return fmt.Errorf("%w: cpu label must be between 1 and 64", errWebhookPayload)
			}
			instCPU = value
		case "mem":
			if !resourcePattern.MatchString(fields[1]) {
				return fmt.Errorf("%w: invalid memory label", errWebhookPayload)
			}
			instMemory = normalizeResource(fields[1])
		case "disk":
			if !resourcePattern.MatchString(fields[1]) {
				return fmt.Errorf("%w: invalid disk label", errWebhookPayload)
			}
			instDisk = strings.Replace(fields[1], "G", "GiB", 1)
		case "arch":
			if fields[1] != "amd64" && fields[1] != "arm64" {
				return fmt.Errorf("%w: unsupported architecture", errWebhookPayload)
			}
			instArch = fields[1]
		case "image":
			if !imagePattern.MatchString(fields[1]) || strings.Contains(fields[1], "..") || strings.HasPrefix(fields[1], "/") {
				return fmt.Errorf("%w: invalid image alias", errWebhookPayload)
			}
			instOS = strings.ReplaceAll(fields[1], "-", "/")
		}
	}

	token, _, err := ghClient.Actions.CreateRegistrationToken(ctx, req.Repository.Owner.Login, req.Repository.Name)
	if err != nil {
		return fmt.Errorf("couldn't register worker: %w", err)
	}
	if token == nil || token.Token == nil || *token.Token == "" {
		return errors.New("GitHub returned an empty runner registration token")
	}

	slog.Info("Provisioning ephemeral runner", "job_id", req.Workflow.ID, "repository", req.Repository.Owner.Login+"/"+req.Repository.Name, "os", instOS, "architecture", instArch, "cpu", instCPU, "memory", instMemory, "disk", instDisk)

	// The job ID, rather than workflow ID, binds the ephemeral runner to one queued job.
	instanceName := fmt.Sprintf("gh-%s-%s-%d", req.Repository.Owner.Login, req.Repository.Name, req.Workflow.ID)
	for attempt := 0; attempt < 5; attempt++ {
		err = incusSpawnInstance(instanceName, req.Workflow.Labels, instOS, instArch, instCPU, instMemory, instDisk, req.Repository.Owner.Login+"/"+req.Repository.Name, *token.Token)
		if err == nil {
			return nil
		}
		if attempt < 4 {
			select {
			case <-ctx.Done():
				return fmt.Errorf("runner provisioning cancelled: %w", ctx.Err())
			case <-time.After(5 * time.Second):
			}
		}
	}
	return fmt.Errorf("failed to spawn instance: %w", err)
}
