package dashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hivecommons/hive/crux/claude"
	"github.com/hivecommons/hive/pkg/config"
)

func readOnboarding(t *testing.T, s *Server) OnboardingStatus {
	t.Helper()
	rec := getOnboardingStatus(s, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("onboarding status = %d, body %s", rec.Code, rec.Body.String())
	}
	var got OnboardingStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v; body %s", err, rec.Body.String())
	}
	return got
}

// A Claude sign-in finishes the setup page's sign-in step at once: no status
// snapshot is published between the exchange and the second read
// (hivecommons/hive#29662).
func TestClaudeSignIn_FinishesSetupStepBeforeNextSnapshot(t *testing.T) {
	s := newFullServer(t)
	stubClaudeSeams(t)
	refreshed := make(chan struct{}, 1)
	s.deps.RefreshFunc = func() {
		select {
		case refreshed <- struct{}{}:
		default:
		}
	}
	s.UpdateStatus(&StatusPayload{Agents: []FrontendAgent{{Name: "brainstorm", CLI: "claude", Model: "claude-opus-4-6", State: "paused"}}})
	if got := readOnboarding(t, s); got.Done || onboardingStep(t, &got, OnboardingStepLogins).Done {
		t.Fatalf("nobody signed in yet, got %+v", got)
	}
	s.statusMu.RLock()
	seqBefore := s.statusSeq
	s.statusMu.RUnlock()

	s.claudeOAuthFlow.codeVerifier = "verifier"
	s.claudeOAuthFlow.expiresAt = time.Now().Add(10 * time.Minute)
	claudeExchange = func(_, _, _ string) (*claude.OAuthTokens, error) {
		return &claude.OAuthTokens{AccessToken: "fake-access", RefreshToken: "fake-refresh", ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}, nil
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/claude-auth/exchange", strings.NewReader(`{"code":"good-code"}`))
	markOwnerRequest(req)
	s.handleClaudeAuthExchange(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("exchange = %d, body %s", rec.Code, rec.Body.String())
	}
	var exchanged struct {
		MinStatusSeq uint64 `json:"minStatusSeq"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &exchanged); err != nil {
		t.Fatalf("decode exchange: %v", err)
	}
	if exchanged.MinStatusSeq <= seqBefore {
		t.Errorf("minStatusSeq = %d, want above the pre-sign-in snapshot %d", exchanged.MinStatusSeq, seqBefore)
	}

	got := readOnboarding(t, s)
	if !onboardingStep(t, &got, OnboardingStepLogins).Done || !got.Done {
		t.Errorf("sign-in step not done right after the sign-in: %+v", got)
	}
	select {
	case <-refreshed:
	case <-time.After(5 * time.Second):
		t.Error("the sign-in did not ask for a fresh status snapshot")
	}
}

// Reading the sign-ins live must not let a credential the provisioning pack
// staged count as the owner's.
func TestOnboardingStatus_LiveReadIgnoresProvisionedCredential(t *testing.T) {
	s := newFullServer(t)
	stubClaudeSeams(t)
	t.Setenv(EnvProvisionedAt, "2026-12-11T08:00:00Z")
	t.Setenv(EnvReclaimDeadline, "")
	s.UpdateStatus(&StatusPayload{Agents: []FrontendAgent{{
		Name: "scanner", CLI: "claude", Model: "claude-opus-4-6", State: "running",
		AuthKnown: true, AuthAvailable: true,
		BackendOwner: config.FieldOwnerPack, ModelOwner: config.FieldOwnerPack,
	}}})
	if got := readOnboarding(t, s); onboardingStep(t, &got, OnboardingStepLogins).Done {
		t.Fatalf("a provisioned credential finished the owner's sign-in step: %+v", got)
	}
	if err := os.WriteFile(claudeTokenFilePath, []byte("owner-token"), 0o600); err != nil {
		t.Fatalf("write owner sign-in: %v", err)
	}
	if got := readOnboarding(t, s); !onboardingStep(t, &got, OnboardingStepLogins).Done {
		t.Errorf("the owner's sign-in was not noticed: %+v", got)
	}
}
