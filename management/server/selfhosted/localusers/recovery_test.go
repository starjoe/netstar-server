package localusers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/netbirdio/dex/storage"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/netbirdio/netbird/idp/dex"
	"github.com/netbirdio/netbird/management/server/activity"
	"github.com/netbirdio/netbird/management/server/idp"
	"github.com/netbirdio/netbird/management/server/types"
)

const recoveryPassword = "Updated-Recovery-9!"

func enableRecovery(t *testing.T, target string) *emailRecovery {
	t.Helper()
	t.Setenv(idp.LocalRecoveryEnv, "true")
	t.Setenv("NB_SELFHOST_SMTP_ADDR", "mail.example.test:465")
	t.Setenv("NB_SELFHOST_SMTP_FROM", "sender@example.test")
	t.Setenv("NB_SELFHOST_SMTP_USERNAME", "sender")
	t.Setenv("NB_SELFHOST_SMTP_PASSWORD", "test-only")
	approved, err := json.Marshal(map[string]string{target: testEmail})
	require.NoError(t, err)
	t.Setenv("NB_SELFHOST_RECOVERY_USERS", string(approved))
	recovery, err := newEmailRecovery()
	require.NoError(t, err)
	require.NotNil(t, recovery)
	return recovery
}

func TestRecoveryConfiguration(t *testing.T) {
	t.Setenv(idp.LocalRecoveryEnv, "")
	service, _, target := localOwner(t)
	require.Nil(t, service.recovery)
	writer := httptest.NewRecorder()
	service.LoginHandler(http.NotFoundHandler(), &auditEvents{}).ServeHTTP(writer, httptest.NewRequest(http.MethodGet, "/oauth2/local/recovery", nil))
	require.Equal(t, http.StatusNotFound, writer.Code)
	enableRecovery(t, target)
	for key, value := range map[string]string{
		idp.LocalRecoveryEnv:         "yes",
		"NB_SELFHOST_SMTP_ADDR":      "mail.example.test",
		"NB_SELFHOST_SMTP_FROM":      "sender@example.test\r\nBcc: unrelated@example.test",
		"NB_SELFHOST_SMTP_USERNAME":  "",
		"NB_SELFHOST_SMTP_PASSWORD":  "",
		"NB_SELFHOST_RECOVERY_USERS": `{"external":"person@example.test"}`,
	} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, value)
			_, err := newEmailRecovery()
			require.Error(t, err)
		})
	}
}

func TestRecoveryPreservesPasswordUntilVerified(t *testing.T) {
	service, _, target := localOwner(t)
	ctx := t.Context()
	service.recovery = enableRecovery(t, target)
	var events auditEvents
	var code string
	service.recovery.deliver = func(_ context.Context, email, value string) error {
		require.Equal(t, testEmail, email)
		require.Empty(t, code)
		code = value
		return nil
	}
	require.NoError(t, service.store.CreateUserIdentity(ctx, storage.UserIdentity{
		UserID: "person", ConnectorID: dex.LocalConnectorID,
		MFASecrets: map[string]*storage.MFASecret{idp.DefaultTOTPAuthenticatorID: {Confirmed: true}},
	}))
	service.sendRecovery(ctx, "unknown@example.test", &events)
	service.sendRecovery(ctx, "owner@example.test", &events)
	require.Empty(t, events)
	service.sendRecovery(ctx, testEmail, &events)
	service.sendRecovery(ctx, testEmail, &events)
	require.NotEmpty(t, code)
	require.Len(t, events, 1)
	require.Equal(t, activity.LocalRecoverySent, events[0].Activity)
	require.Nil(t, events[0].Meta)
	record, err := service.store.GetPassword(ctx, testEmail)
	require.NoError(t, err)
	require.NoError(t, bcrypt.CompareHashAndPassword(record.Hash, []byte("Previous1!")))
	token := &jwt.Token{Claims: jwt.MapClaims{"iat": float64(1)}}
	require.NoError(t, service.CheckToken(ctx, target, token))
	require.Error(t, service.recoverPassword(ctx, testEmail, "wrong", recoveryPassword, &events))
	outcomes := make(chan error, 2)
	for range 2 {
		go func() {
			outcomes <- service.recoverPassword(ctx, testEmail, code, recoveryPassword, &events)
		}()
	}
	first, second := <-outcomes, <-outcomes
	require.NotEqual(t, first == nil, second == nil)
	require.Error(t, service.recoverPassword(ctx, testEmail, code, recoveryPassword, &events))
	require.Error(t, service.CheckToken(ctx, target, token))
	record, err = service.store.GetPassword(ctx, testEmail)
	require.NoError(t, err)
	require.NoError(t, bcrypt.CompareHashAndPassword(record.Hash, []byte(recoveryPassword)))
	identity, err := service.store.GetUserIdentity(ctx, "person", dex.LocalConnectorID)
	require.NoError(t, err)
	require.NotNil(t, identity.MFASecrets[idp.DefaultTOTPAuthenticatorID])
	require.True(t, identity.MFASecrets[idp.DefaultTOTPAuthenticatorID].Confirmed)
	require.Len(t, events, 2)
	require.Equal(t, activity.LocalPasswordRecovered, events[1].Activity)
	require.Nil(t, events[1].Meta)
}

func TestRecoveryRejectsStaleProof(t *testing.T) {
	for _, scenario := range []string{"expired", "attempts", "blocked", "privileged", "reset", "password", "address", "send failure"} {
		t.Run(scenario, func(t *testing.T) {
			service, owner, target := localOwner(t)
			ctx := t.Context()
			service.recovery = enableRecovery(t, target)
			var events auditEvents
			var plain string
			service.recovery.deliver = func(_ context.Context, _, value string) error {
				plain = value
				if scenario == "send failure" {
					return errors.New("unavailable")
				}
				return nil
			}
			service.sendRecovery(ctx, testEmail, &events)
			require.NotEmpty(t, plain)
			switch scenario {
			case "expired":
				code := service.recovery.codes[testEmail]
				code.expires = time.Now().Add(-time.Second)
				service.recovery.codes[testEmail] = code
			case "attempts":
				for range 5 {
					require.Error(t, service.recoverPassword(ctx, testEmail, "wrong", recoveryPassword, &events))
				}
			case "blocked":
				require.NoError(t, service.db.Model(&types.User{}).Where("id = ?", target).Update("blocked", true).Error)
			case "privileged":
				require.NoError(t, service.db.Model(&types.User{}).Where("id = ?", target).Update("role", types.UserRoleAdmin).Error)
			case "reset":
				_, err := service.issue(ctx, owner, target)
				require.NoError(t, err)
			case "password":
				hash, err := bcrypt.GenerateFromPassword([]byte("Another-8!"), bcrypt.MinCost)
				require.NoError(t, err)
				require.NoError(t, service.store.UpdatePassword(ctx, testEmail, func(record storage.Password) (storage.Password, error) {
					record.Hash = hash
					return record, nil
				}))
			case "address":
				require.NoError(t, service.applyAction(ctx, owner, target, activity.LocalProfileUpdated, memberAction{
					ExpectedEmail: testEmail, ExpectedName: "Local Member", Email: "new@example.test", Name: "New", Password: ownerConfirmation,
				}))
			case "send failure":
				require.Empty(t, events)
			}
			require.Error(t, service.recoverPassword(ctx, testEmail, plain, recoveryPassword, &events))
			for _, event := range events {
				require.NotEqual(t, activity.LocalPasswordRecovered, event.Activity)
			}
		})
	}
}

func TestRecoveryCommitFailureRestoresOriginalPassword(t *testing.T) {
	service, _, target := localOwner(t)
	ctx := t.Context()
	failSessionCommit(t, service)
	service.recovery = enableRecovery(t, target)
	var events auditEvents
	var code string
	service.recovery.deliver = func(_ context.Context, _, value string) error {
		code = value
		return nil
	}
	service.sendRecovery(ctx, testEmail, &events)
	require.NotEmpty(t, code)
	require.ErrorContains(t, service.recoverPassword(ctx, testEmail, code, recoveryPassword, &events), "FOREIGN KEY")
	require.Len(t, events, 1)
	record, err := service.store.GetPassword(ctx, testEmail)
	require.NoError(t, err)
	require.NoError(t, bcrypt.CompareHashAndPassword(record.Hash, []byte("Previous1!")))
	require.Error(t, service.recoverPassword(ctx, testEmail, code, recoveryPassword, &events))
}

func TestRecoveryCannotSendForIneligibleAccount(t *testing.T) {
	service, owner, target := localOwner(t)
	service.recovery = enableRecovery(t, target)
	var events auditEvents
	service.recovery.deliver = func(context.Context, string, string) error {
		t.Fatal("unexpected mail delivery")
		return nil
	}
	service.recovery.recipients["owner@example.test"] = owner.UserId
	service.sendRecovery(t.Context(), "owner@example.test", &events)
	service.recovery.recipients[testEmail] = owner.UserId
	service.sendRecovery(t.Context(), testEmail, &events)
	delete(service.recovery.retry, testEmail)
	service.recovery.recipients[testEmail] = target
	_, err := service.issue(t.Context(), owner, target)
	require.NoError(t, err)
	service.sendRecovery(t.Context(), testEmail, &events)
	require.Empty(t, service.recovery.codes)
	require.Empty(t, events)
}

func TestRecoveryPage(t *testing.T) {
	service, _, target := localOwner(t)
	service.recovery = enableRecovery(t, target)
	delivered := make(chan string, 1)
	service.recovery.deliver = func(_ context.Context, _, value string) error {
		delivered <- value
		return nil
	}
	var events auditEvents
	handler := service.LoginHandler(http.NotFoundHandler(), &events)
	post := func(email, action, code, password, origin string) *httptest.ResponseRecorder {
		form := url.Values{"email": {email}, "action": {action}, "code": {code}, "new_password": {password}, "confirm_password": {password}}
		request := httptest.NewRequest(http.MethodPost, "/oauth2/local/recovery", strings.NewReader(form.Encode()))
		request.Header.Set("Accept-Language", "zh-CN")
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	require.Equal(t, http.StatusForbidden, post(testEmail, "send", "", "", "https://other.example.test").Code)
	known := post(testEmail, "send", "", "", "")
	unknown := post("unlisted@example.test", "send", "", "", "")
	require.Equal(t, http.StatusOK, known.Code)
	require.Equal(t, known.Body.String(), unknown.Body.String())
	require.Contains(t, known.Header().Get("Cache-Control"), "no-store")
	require.NotContains(t, known.Body.String(), testEmail)
	require.Contains(t, known.Body.String(), "10 分钟")
	for range cap(service.recovery.sending) {
		select {
		case service.recovery.sending <- struct{}{}:
		case <-time.After(3 * time.Second):
			t.Fatal("recovery sender did not finish")
		}
	}
	require.Len(t, delivered, 1)
	code := <-delivered
	weak := post(testEmail, "verify", code, "short", "")
	require.Contains(t, weak.Body.String(), `role="alert"`)
	result := post(testEmail, "verify", code, recoveryPassword, "")
	require.Contains(t, result.Body.String(), "密码已更新")
	require.NotContains(t, result.Body.String(), code)
	require.NotContains(t, result.Body.String(), recoveryPassword)
}
