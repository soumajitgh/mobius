package integration_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	identityhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/httpapi"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

func TestSetupOnboardingLifecycle(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	client := app.Client()

	var setupStatus identityhttp.InstanceStatus
	client.Get(t, "/api/v1/auth/setup").ExpectStatus(t, http.StatusOK).DecodeData(t, &setupStatus)
	if setupStatus.Initialized {
		t.Fatal("fresh installation reported initialized=true")
	}

	// Routes gated by middleware.Initialized reject requests until setup completes.
	client.Post(t, "/api/v1/auth/login", identityhttp.LoginInput{
		Email: "ada@example.com", Password: "correct horse battery",
	}).ExpectProblem(t, http.StatusConflict, "onboarding_required")
	client.Get(t, "/api/v1/account").ExpectProblem(t, http.StatusConflict, "onboarding_required")
	client.Post(t, "/api/v1/auth/pairing/exchange", identityhttp.PairInput{
		Code: "ABCD2345",
	}).ExpectProblem(t, http.StatusConflict, "onboarding_required")

	// Validation errors report field-level details.
	prob := client.Post(t, "/api/v1/auth/setup", identityhttp.SetupInput{
		Name:                 "A",
		Email:                "not-an-email",
		Password:             "short",
		PasswordConfirmation: "mismatch",
	}).ExpectProblem(t, http.StatusBadRequest, "invalid_input")
	for _, field := range []string{"name", "email", "password", "password_confirmation"} {
		if prob.Fields[field] == "" {
			t.Errorf("expected validation error for field %q, got fields=%v", field, prob.Fields)
		}
	}

	// Valid setup initializes the account.
	owner := harness.DefaultOwner()
	account := app.BootstrapOwner(t, owner)
	if account.Id == uuid.Nil || account.Email != owner.Email || account.Name != owner.Name || account.Role != "admin" || !account.IsActive {
		t.Fatalf("unexpected bootstrapped account: %+v", account)
	}

	client.Get(t, "/api/v1/auth/setup").ExpectStatus(t, http.StatusOK).DecodeData(t, &setupStatus)
	if !setupStatus.Initialized {
		t.Fatal("expected initialized=true after setup")
	}

	// Second setup attempt returns 409 already_initialized.
	client.Post(t, "/api/v1/auth/setup", identityhttp.SetupInput{
		Name:                 "Second User",
		Email:                "second@example.com",
		Password:             "correct horse battery",
		PasswordConfirmation: "correct horse battery",
	}).ExpectProblem(t, http.StatusConflict, "already_initialized")
}

func TestLoginRefreshRotationAndReuseDetection(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner := harness.DefaultOwner()
	bootstrapped := app.BootstrapOwner(t, owner)

	// Bad credentials are rejected with 401.
	app.Client().Post(t, "/api/v1/auth/login", identityhttp.LoginInput{
		Email:    owner.Email,
		Password: "wrong password value",
	}).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")

	// Valid login issues an access + refresh pair that authenticates /api/v1/account.
	pair1, authed1 := app.Login(t, owner.Email, owner.Password)
	if pair1.AccessToken == "" || pair1.RefreshToken == "" || pair1.ExpiresIn <= 0 {
		t.Fatalf("invalid token pair: %+v", pair1)
	}
	var account identityhttp.Account
	authed1.Get(t, "/api/v1/account").ExpectStatus(t, http.StatusOK).DecodeData(t, &account)
	if account.Id != bootstrapped.Id {
		t.Fatalf("account.id = %s, want %s", account.Id, bootstrapped.Id)
	}

	// Blank refresh_token fails validation.
	prob := app.Client().Post(t, "/api/v1/auth/refresh", identityhttp.RefreshInput{
		RefreshToken: "   ",
	}).ExpectProblem(t, http.StatusBadRequest, "invalid_input")
	if prob.Fields["refresh_token"] != "required" {
		t.Fatalf("fields = %v, want refresh_token=required", prob.Fields)
	}

	// Refresh rotates the pair cleanly.
	var pair2 identityhttp.TokenPair
	app.Client().Post(t, "/api/v1/auth/refresh", identityhttp.RefreshInput{
		RefreshToken: pair1.RefreshToken,
	}).ExpectStatus(t, http.StatusOK).DecodeData(t, &pair2)
	if pair2.RefreshToken == pair1.RefreshToken || pair2.AccessToken == "" {
		t.Fatalf("expected rotated tokens, got pair2=%+v", pair2)
	}
	authed2 := app.Client().WithBearer(pair2.AccessToken)
	authed2.Get(t, "/api/v1/account").ExpectStatus(t, http.StatusOK)

	// Reusing the already-rotated refresh token fails and revokes the entire session.
	app.Client().Post(t, "/api/v1/auth/refresh", identityhttp.RefreshInput{
		RefreshToken: pair1.RefreshToken,
	}).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")

	authed2.Get(t, "/api/v1/account").ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
	app.Client().Post(t, "/api/v1/auth/refresh", identityhttp.RefreshInput{
		RefreshToken: pair2.RefreshToken,
	}).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
}

func TestLogoutRevokesSessionAndRefresh(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, pair, authed := app.BootstrapAndLogin(t)

	authed.Post(t, "/api/v1/auth/logout", nil).ExpectStatus(t, http.StatusNoContent)

	authed.Get(t, "/api/v1/account").ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
	app.Client().Post(t, "/api/v1/auth/refresh", identityhttp.RefreshInput{
		RefreshToken: pair.RefreshToken,
	}).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
}

func TestDevicePairingAndSessionManagement(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner := harness.DefaultOwner()
	app.BootstrapOwner(t, owner)

	// Sign in as a web browser session.
	_, webClient := app.Login(t, owner.Email, owner.Password, map[string]string{
		"X-Client-Platform": "web",
		"User-Agent":        "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Chrome/130.0.0.0",
	})

	// Issue pairing code; calling again without rotate returns the same active code.
	var issued1 identityhttp.PairingCodeResponse
	webClient.Post(t, "/api/v1/auth/pairing/code", nil).ExpectStatus(t, http.StatusOK).DecodeData(t, &issued1)
	if issued1.Code == "" || !strings.HasPrefix(issued1.PairUri, "mobius://pair?") {
		t.Fatalf("unexpected pairing response: %+v", issued1)
	}

	var issuedAgain identityhttp.PairingCodeResponse
	webClient.Post(t, "/api/v1/auth/pairing/code", map[string]any{}).ExpectStatus(t, http.StatusOK).DecodeData(t, &issuedAgain)
	if issuedAgain.Code != issued1.Code {
		t.Fatalf("non-rotating pairing code changed from %q to %q", issued1.Code, issuedAgain.Code)
	}

	// Rotate invalidates the prior code and returns a fresh code.
	rotate := true
	var issued2 identityhttp.PairingCodeResponse
	webClient.Post(t, "/api/v1/auth/pairing/code", identityhttp.PairingCodeInput{
		Rotate: &rotate,
	}).ExpectStatus(t, http.StatusOK).DecodeData(t, &issued2)
	if issued2.Code == "" || issued2.Code == issued1.Code {
		t.Fatalf("expected rotated code different from %q, got %q", issued1.Code, issued2.Code)
	}

	app.Client().Post(t, "/api/v1/auth/pairing/exchange", identityhttp.PairInput{
		Code: issued1.Code,
	}).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")

	// Mobile client redeems the rotated code; code is single-use.
	var mobilePair identityhttp.TokenPair
	app.Client().WithHeader("User-Agent", "Mobius/1.0 (iPhone)").
		Post(t, "/api/v1/auth/pairing/exchange", identityhttp.PairInput{
			Code: issued2.Code,
		}).ExpectStatus(t, http.StatusOK).DecodeData(t, &mobilePair)
	if mobilePair.AccessToken == "" || mobilePair.RefreshToken == "" {
		t.Fatalf("expected mobile token pair, got %+v", mobilePair)
	}

	app.Client().Post(t, "/api/v1/auth/pairing/exchange", identityhttp.PairInput{
		Code: issued2.Code,
	}).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")

	mobileClient := app.Client().WithBearer(mobilePair.AccessToken)

	// Mobile reports its device model; invalid control characters are rejected.
	mobileClient.Patch(t, "/api/v1/auth/sessions/current", identityhttp.UpdateCurrentAuthSessionInput{
		Model: "bad\x00model",
	}).ExpectProblem(t, http.StatusBadRequest, "invalid_input")

	mobileClient.Patch(t, "/api/v1/auth/sessions/current", identityhttp.UpdateCurrentAuthSessionInput{
		Model: "Pixel 9 Pro",
	}).ExpectStatus(t, http.StatusNoContent)

	// List all connected devices and verify filter queries.
	var allDevices identityhttp.DeviceList
	webClient.Get(t, "/api/v1/auth/sessions").ExpectStatus(t, http.StatusOK).DecodeData(t, &allDevices)
	if len(allDevices.Devices) != 2 {
		t.Fatalf("len(devices) = %d, want 2; got %+v", len(allDevices.Devices), allDevices.Devices)
	}

	var mobileDevices identityhttp.DeviceList
	webClient.Get(t, "/api/v1/auth/sessions?filter=mobile").ExpectStatus(t, http.StatusOK).DecodeData(t, &mobileDevices)
	if len(mobileDevices.Devices) != 1 {
		t.Fatalf("len(mobile devices) = %d, want 1", len(mobileDevices.Devices))
	}
	mobileDev := mobileDevices.Devices[0]
	if mobileDev.Name != "Pixel 9 Pro" || mobileDev.CustomName || mobileDev.Current {
		t.Fatalf("unexpected mobile device view: %+v", mobileDev)
	}

	webClient.Get(t, "/api/v1/auth/sessions?filter=invalid").ExpectProblem(t, http.StatusBadRequest, "invalid_input")

	// Rename the mobile device and then clear the custom label back to the model name.
	var renamed identityhttp.Device
	webClient.Patch(t, "/api/v1/auth/sessions/"+mobileDev.Id.String(), identityhttp.RenameDeviceInput{
		Name: "Soumajit Phone",
	}).ExpectStatus(t, http.StatusOK).DecodeData(t, &renamed)
	if renamed.Name != "Soumajit Phone" || !renamed.CustomName {
		t.Fatalf("unexpected renamed device: %+v", renamed)
	}

	var cleared identityhttp.Device
	webClient.Patch(t, "/api/v1/auth/sessions/"+mobileDev.Id.String(), identityhttp.RenameDeviceInput{
		Name: "",
	}).ExpectStatus(t, http.StatusOK).DecodeData(t, &cleared)
	if cleared.Name != "Pixel 9 Pro" || cleared.CustomName {
		t.Fatalf("expected cleared name to fall back to Pixel 9 Pro, got %+v", cleared)
	}

	// Revoking an unknown device returns 404.
	webClient.Delete(t, "/api/v1/auth/sessions/"+uuid.NewString()).ExpectProblem(t, http.StatusNotFound, "not_found")

	// Unpairing the mobile device revokes its access and refresh tokens immediately.
	webClient.Delete(t, "/api/v1/auth/sessions/"+mobileDev.Id.String()).ExpectStatus(t, http.StatusNoContent)

	mobileClient.Get(t, "/api/v1/account").ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
	app.Client().Post(t, "/api/v1/auth/refresh", identityhttp.RefreshInput{
		RefreshToken: mobilePair.RefreshToken,
	}).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
}

func TestPasswordRecoveryAndPasswordChange(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner := harness.DefaultOwner()
	app.BootstrapOwner(t, owner)
	_, authed := app.Login(t, owner.Email, owner.Password)

	// Recovery verification rejects wrong secret and accepts base64-encoded server secret over loopback.
	app.Client().Post(t, "/api/v1/auth/recovery/verify", identityhttp.RecoveryVerifyInput{
		SecretToken: "not-the-right-secret",
	}).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")

	var ticket identityhttp.RecoveryTicket
	app.Client().Post(t, "/api/v1/auth/recovery/verify", identityhttp.RecoveryVerifyInput{
		SecretToken: app.Secret,
	}).ExpectStatus(t, http.StatusOK).DecodeData(t, &ticket)
	if ticket.RecoveryToken == "" || ticket.ExpiresIn <= 0 {
		t.Fatalf("invalid recovery ticket: %+v", ticket)
	}

	// Mismatched confirmation returns 400 invalid_input without consuming the ticket.
	newPassword := "brand new strong password"
	prob := app.Client().Post(t, "/api/v1/auth/recovery/reset", identityhttp.RecoveryResetInput{
		RecoveryToken:        ticket.RecoveryToken,
		Password:             newPassword,
		PasswordConfirmation: "different password",
	}).ExpectProblem(t, http.StatusBadRequest, "invalid_input")
	if prob.Fields["password_confirmation"] == "" {
		t.Fatalf("expected password_confirmation field error, got %v", prob.Fields)
	}

	// Valid reset succeeds, revokes prior sessions, and consumes the single-use ticket.
	app.Client().Post(t, "/api/v1/auth/recovery/reset", identityhttp.RecoveryResetInput{
		RecoveryToken:        ticket.RecoveryToken,
		Password:             newPassword,
		PasswordConfirmation: newPassword,
	}).ExpectStatus(t, http.StatusNoContent)

	authed.Get(t, "/api/v1/account").ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")

	app.Client().Post(t, "/api/v1/auth/recovery/reset", identityhttp.RecoveryResetInput{
		RecoveryToken:        ticket.RecoveryToken,
		Password:             "another password value",
		PasswordConfirmation: "another password value",
	}).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")

	// Old password fails; new password logs in.
	app.Client().Post(t, "/api/v1/auth/login", identityhttp.LoginInput{
		Email: owner.Email, Password: owner.Password,
	}).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")

	_, authed2 := app.Login(t, owner.Email, newPassword)

	// Authenticated password change updates password and revokes active sessions.
	finalPassword := "final rotated password"
	authed2.Put(t, "/api/v1/auth/password", identityhttp.ChangePasswordInput{
		Password: finalPassword,
	}).ExpectStatus(t, http.StatusNoContent)

	authed2.Get(t, "/api/v1/account").ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
	_, authed3 := app.Login(t, owner.Email, finalPassword)
	authed3.Get(t, "/api/v1/account").ExpectStatus(t, http.StatusOK)
}

func TestDevAutolinkEndpointVisibility(t *testing.T) {
	t.Parallel()

	// Disabled by default in dev mode.
	defaultApp := harness.New(t)
	defaultApp.BootstrapOwner(t, harness.DefaultOwner())
	defaultApp.Client().Post(t, "/api/v1/auth/dev-autolink", nil).ExpectProblem(t, http.StatusNotFound, "not_found")

	// Enabled in dev mode when DevAutolink is true.
	devApp := harness.New(t, harness.WithDevAutolink())
	devApp.BootstrapOwner(t, harness.DefaultOwner())
	var pair identityhttp.TokenPair
	devApp.Client().Post(t, "/api/v1/auth/dev-autolink", nil).ExpectStatus(t, http.StatusOK).DecodeData(t, &pair)
	if pair.AccessToken == "" || pair.RefreshToken == "" {
		t.Fatalf("expected dev-autolink token pair, got %+v", pair)
	}
	devApp.Client().WithBearer(pair.AccessToken).Get(t, "/api/v1/account").ExpectStatus(t, http.StatusOK)

	// Never mounted in production even if DevAutolink is set.
	prodApp := harness.New(t, harness.WithProduction(), harness.WithDevAutolink(), harness.WithTrustedProxy("127.0.0.0/8"))
	proxied := prodApp.Client().WithHeader("X-Forwarded-Proto", "https")
	proxied.Post(t, "/api/v1/auth/dev-autolink", nil).ExpectProblem(t, http.StatusNotFound, "not_found")
}
